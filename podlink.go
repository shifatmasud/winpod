package main

// PodLink — WinPod realtime adapter (docs/PODLINK.md). Same shared pod
// protocol BrowserPod ships (browser_observe/browser_run/
// browser_screencast/browser_interrupt) and DroidPod's state/control/
// presence planes, over WinPod's existing seams: the UIA tree walk, the
// screen lease, the agent overlay and the JPEG screenshot capture.
// Legacy pc_* tools are unchanged; PodLink tools are additive.
//
// Four planes, never mixed:
//   - State: pc_observe — UIA semantic tree snapshot once, then
//     added/removed/changed diffs with monotonic seq; stale since_seq,
//     window change or oversized diff = resync snapshot, never a guess.
//   - Control: pc_run — one local script of semantic intents under the
//     lease. Waits are condition-based on fresh snapshots, never settle
//     sleeps. Divergence stops the script with context; consequential
//     input is never blind-retried.
//   - Video: pc_screencast — latest-JPEG frames over the existing MCP
//     RPC (no WebRTC track yet). Bounded queue (2), drop-old, and an
//     ack discipline: capture backs off while a frame is unacked, then
//     drops it after the ack timeout instead of queueing stale frames.
//   - Presence: pc_interrupt + lease/cursor in observe/run/status.
//     Interrupt, owner Pause and revoke halt a running script before
//     its next input, stop screencast and clear the cursor.

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	podlinkMaxDiffNodes  = 120
	podlinkMaxSteps      = 100
	podlinkAckTimeout    = time.Second
	podlinkFrameQueueCap = 2
	// podlinkWaitSafetyRecheck bounds how long an event-driven wait
	// trusts the event stream before re-walking once anyway: UIA
	// events are the wakeup, this is only missed-event insurance
	// (a provider that never raises), not settle polling.
	podlinkWaitSafetyRecheck = 2 * time.Second
	// podlinkWaitFallbackPoll is the recheck cadence when no UIA
	// event source exists (non-Windows build, registration failure).
	// It is reported as wait:"fallback_poll" so the degraded mode
	// is never silent.
	podlinkWaitFallbackPoll = 250 * time.Millisecond
	// podlinkDiffMaxAge bounds diff freshness: a diff against a base
	// snapshot older than this is a resync snapshot instead
	// (reason stale_snapshot), because the receiver's picture of
	// "what changed" over a long gap misleads more than it saves.
	podlinkDiffMaxAge = 30 * time.Second
	// podlinkPrepMaxAge bounds speculative snapshot reuse: a
	// pre-walked tree older than this is never served as current.
	podlinkPrepMaxAge = time.Second
)

// ---- State plane --------------------------------------------------------

type podNode struct {
	Key          string  `json:"key"`
	Ref          string  `json:"ref"`
	Name         string  `json:"name,omitempty"`
	AutomationID string  `json:"automation_id,omitempty"`
	ControlType  string  `json:"control_type"`
	ClassName    string  `json:"class_name,omitempty"`
	Bounds       *[4]int `json:"bounds,omitempty"`
	X            *int    `json:"x,omitempty"`
	Y            *int    `json:"y,omitempty"`
	Enabled      bool    `json:"enabled"`
	Focused      bool    `json:"focused,omitempty"`
	Offscreen    bool    `json:"offscreen,omitempty"`
	Password     bool    `json:"password,omitempty"`
}

type podSnapshot struct {
	Target    string    `json:"target"`
	Window    string    `json:"-"` // identity for window-change resync
	HWND      uintptr   `json:"-"` // live window, for invoke/event seams
	Title     string    `json:"title"`
	Process   string    `json:"process"`
	Text      string    `json:"text"`
	Nodes     []podNode `json:"elements"`
	Truncated bool      `json:"truncated,omitempty"`
}

// flattenPodSnapshot turns a shaped UIA tree into the flat semantic node
// list diffs run on. Identity is semantic (automation id when present,
// else type+class+name+occurrence), never the snapshot path: paths
// renumber when siblings come and go, keys must not. Password names are
// already blanked by shapeUINode; they are blanked again here so no
// caller can leak one through a hand-built tree.
func flattenPodSnapshot(target, title, process string, raw *uiRawNode) *podSnapshot {
	snap := &podSnapshot{Target: target, Title: title, Process: process, Nodes: []podNode{}}
	if raw == nil {
		return snap
	}
	root := shapeUINode(raw, "0")
	seen := map[string]int{}
	var walk func(n uiNode)
	walk = func(n uiNode) {
		name := n.Name
		if n.Password {
			name = ""
		}
		base := "uia|" + n.ControlType + "|" + n.ClassName + "|" + name
		if n.AutomationID != "" {
			base = "uia|id|" + n.AutomationID + "|" + n.ControlType
		}
		occ := seen[base]
		seen[base] = occ + 1
		node := podNode{
			Key: fmt.Sprintf("%s|%d", base, occ), Ref: n.Path, Name: name,
			AutomationID: n.AutomationID, ControlType: n.ControlType,
			ClassName: n.ClassName, Bounds: n.Bounds, Enabled: n.Enabled,
			Focused: n.Focused, Offscreen: n.Offscreen, Password: n.Password,
		}
		if n.Bounds != nil {
			x := (n.Bounds[0] + n.Bounds[2]) / 2
			y := (n.Bounds[1] + n.Bounds[3]) / 2
			node.X, node.Y = &x, &y
		}
		snap.Nodes = append(snap.Nodes, node)
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(root)
	var texts []string
	for _, n := range snap.Nodes {
		if n.Name != "" && !n.Password {
			texts = append(texts, n.Name)
		}
	}
	snap.Text = truncateRunes(strings.Join(texts, "\n"), 4000)
	return snap
}

func truncateRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max])
}

type podChange struct {
	Key    string         `json:"key"`
	NewKey string         `json:"new_key,omitempty"`
	Ref    string         `json:"ref"`
	Fields map[string]any `json:"fields"`
}

type podRemoved struct {
	Key  string `json:"key"`
	Ref  string `json:"ref"`
	Name string `json:"name,omitempty"`
}

type podStateMessage struct {
	Type      string       `json:"type"` // snapshot | diff
	Seq       int64        `json:"seq"`
	BaseSeq   int64        `json:"base_seq,omitempty"`
	Resync    bool         `json:"resync,omitempty"`
	Reason    string       `json:"reason,omitempty"`
	Target    string       `json:"target,omitempty"`
	Title     string       `json:"title,omitempty"`
	Process   string       `json:"process,omitempty"`
	Text      string       `json:"text,omitempty"`
	Elements  []podNode    `json:"elements,omitempty"`
	Added     []podNode    `json:"added,omitempty"`
	Removed   []podRemoved `json:"removed,omitempty"`
	Changed   []podChange  `json:"changed,omitempty"`
	NodeCount int          `json:"node_count"`
	Truncated bool         `json:"truncated,omitempty"`
	// Freshness: when this tree was captured, and for a diff, when
	// its base was captured + the base age at diff time.
	CapturedAtMs     int64 `json:"captured_at_ms,omitempty"`
	BaseCapturedAtMs int64 `json:"base_captured_at_ms,omitempty"`
	BaseAgeMs        int64 `json:"base_age_ms,omitempty"`
}

// changedPodFields returns only the fields that differ, compared
// typed (no fmt.Sprint per field: this runs over every node per diff).
func changedPodFields(old, n podNode) map[string]any {
	fields := map[string]any{}
	if old.Ref != n.Ref {
		fields["ref"] = n.Ref
	}
	if old.Name != n.Name {
		fields["name"] = n.Name
	}
	if old.AutomationID != n.AutomationID {
		fields["automation_id"] = n.AutomationID
	}
	if old.ControlType != n.ControlType {
		fields["control_type"] = n.ControlType
	}
	if old.ClassName != n.ClassName {
		fields["class_name"] = n.ClassName
	}
	if old.Enabled != n.Enabled {
		fields["enabled"] = n.Enabled
	}
	if old.Focused != n.Focused {
		fields["focused"] = n.Focused
	}
	if old.Offscreen != n.Offscreen {
		fields["offscreen"] = n.Offscreen
	}
	if (old.Bounds == nil) != (n.Bounds == nil) ||
		(old.Bounds != nil && n.Bounds != nil && *old.Bounds != *n.Bounds) {
		if n.Bounds != nil {
			fields["bounds"] = *n.Bounds
		}
	}
	if (old.X == nil) != (n.X == nil) || (old.X != nil && n.X != nil && *old.X != *n.X) {
		if n.X != nil {
			fields["x"] = *n.X
		}
	}
	if (old.Y == nil) != (n.Y == nil) || (old.Y != nil && n.Y != nil && *old.Y != *n.Y) {
		if n.Y != nil {
			fields["y"] = *n.Y
		}
	}
	return fields
}

func diffPodSnapshots(prev, next *podSnapshot) (added []podNode, removed []podRemoved, changed []podChange) {
	before := map[string]podNode{}
	for _, n := range prev.Nodes {
		before[n.Key] = n
	}
	after := map[string]podNode{}
	for _, n := range next.Nodes {
		after[n.Key] = n
	}
	type removedNode struct {
		podRemoved
		node podNode
	}
	var removedFull []removedNode
	for _, n := range next.Nodes {
		old, ok := before[n.Key]
		if !ok {
			added = append(added, n)
			continue
		}
		fields := changedPodFields(old, n)
		// Ref renumber alone is not a semantic change.
		if len(fields) == 1 {
			if _, onlyRef := fields["ref"]; onlyRef {
				continue
			}
		}
		if len(fields) > 0 {
			changed = append(changed, podChange{Key: n.Key, Ref: n.Ref, Fields: fields})
		}
	}
	for _, n := range prev.Nodes {
		if _, ok := after[n.Key]; !ok {
			removedFull = append(removedFull, removedNode{
				podRemoved{Key: n.Key, Ref: n.Ref, Name: n.Name}, n})
		}
	}
	// Rename pass: a label change mints a new semantic key, but the same
	// ref+type+class means the same node changed, not remove+add.
	for i := len(added) - 1; i >= 0; i-- {
		n := added[i]
		j := -1
		for k, r := range removedFull {
			if r.node.Ref == n.Ref && r.node.ControlType == n.ControlType &&
				r.node.ClassName == n.ClassName && r.node.AutomationID == n.AutomationID {
				j = k
				break
			}
		}
		if j < 0 {
			continue
		}
		old := removedFull[j].node
		removedFull = append(removedFull[:j], removedFull[j+1:]...)
		added = append(added[:i], added[i+1:]...)
		fields := changedPodFields(old, n)
		changed = append(changed, podChange{Key: old.Key, NewKey: n.Key, Ref: n.Ref, Fields: fields})
	}
	for _, r := range removedFull {
		removed = append(removed, r.podRemoved)
	}
	sort.Slice(added, func(i, j int) bool { return added[i].Ref < added[j].Ref })
	sort.Slice(removed, func(i, j int) bool { return removed[i].Ref < removed[j].Ref })
	sort.Slice(changed, func(i, j int) bool { return changed[i].Ref < changed[j].Ref })
	return added, removed, changed
}

// podStatePlane is the sender: monotonic seq, diff vs last sent.
// Oversized diffs and window changes degrade to a resync snapshot.
type podStatePlane struct {
	mu      sync.Mutex
	seq     int64
	last    *podSnapshot
	lastAt  time.Time // when last was captured (diff freshness)
	diffs   int64
	resyncs int64
	maxDiff int
	maxAge  time.Duration
}

func (p *podStatePlane) diffMaxAge() time.Duration {
	if p.maxAge > 0 {
		return p.maxAge
	}
	return podlinkDiffMaxAge
}

func newPodStatePlane() *podStatePlane { return &podStatePlane{maxDiff: podlinkMaxDiffNodes} }

func (p *podStatePlane) snapshotMsg(next *podSnapshot, resync bool, reason string) podStateMessage {
	p.seq++
	p.last = next
	p.lastAt = time.Now()
	if resync {
		p.resyncs++
	}
	els := next.Nodes
	if els == nil {
		els = []podNode{}
	}
	return podStateMessage{
		Type: "snapshot", Seq: p.seq, Resync: resync, Reason: reason,
		Target: next.Target, Title: next.Title, Process: next.Process,
		Text: next.Text, Elements: els, NodeCount: len(els), Truncated: next.Truncated,
		CapturedAtMs: p.lastAt.UnixMilli(),
	}
}

// observe emits a diff only when the caller proves it holds the current
// seq; anything else is a resync snapshot, never a diff into the void.
func (p *podStatePlane) observe(next *podSnapshot, sinceSeq *int64) podStateMessage {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.last == nil || sinceSeq == nil || *sinceSeq != p.seq {
		return p.snapshotMsg(next, sinceSeq != nil && p.last != nil, "stale_seq")
	}
	if next.Window != "" && p.last.Window != "" && next.Window != p.last.Window {
		return p.snapshotMsg(next, true, "window_changed")
	}
	if !p.lastAt.IsZero() && time.Since(p.lastAt) > p.diffMaxAge() {
		return p.snapshotMsg(next, true, "stale_snapshot")
	}
	added, removed, changed := diffPodSnapshots(p.last, next)
	if len(added)+len(removed)+len(changed) > p.maxDiff {
		return p.snapshotMsg(next, true, "diff_overflow")
	}
	baseAt := p.lastAt
	p.seq++
	p.diffs++
	now := time.Now()
	msg := podStateMessage{
		Type: "diff", Seq: p.seq, BaseSeq: p.seq - 1,
		Target: next.Target, Title: next.Title, Process: next.Process,
		Added: added, Removed: removed, Changed: changed,
		NodeCount: len(next.Nodes), Truncated: next.Truncated,
		CapturedAtMs: now.UnixMilli(), BaseCapturedAtMs: baseAt.UnixMilli(),
		BaseAgeMs: now.Sub(baseAt).Milliseconds(),
	}
	if next.Text != p.last.Text {
		msg.Text = next.Text
	}
	p.last = next
	p.lastAt = now
	return msg
}

// emptyResync clears retained screen text when the screen becomes
// protected (locked / sensitive / console): earlier nodes must not
// linger in a receiver that only ever sees diffs.
func (p *podStatePlane) emptyResync(reason string) podStateMessage {
	p.mu.Lock()
	defer p.mu.Unlock()
	// Sentinel window identity: the next real snapshot always resyncs
	// instead of diffing back from the cleared state.
	empty := &podSnapshot{Nodes: []podNode{}, Window: "\x00protected"}
	return p.snapshotMsg(empty, true, reason)
}

func (p *podStatePlane) stats() (seq int64, nodes int, diffs, resyncs int64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.last != nil {
		nodes = len(p.last.Nodes)
	}
	return p.seq, nodes, p.diffs, p.resyncs
}

// freshness is the pc_status tree-freshness block: how old the last
// sent snapshot is and whether a diff against it is still allowed.
func (p *podStatePlane) freshness() map[string]any {
	p.mu.Lock()
	defer p.mu.Unlock()
	m := map[string]any{"diff_max_age_ms": p.diffMaxAge().Milliseconds()}
	if !p.lastAt.IsZero() {
		age := time.Since(p.lastAt)
		m["snapshot_captured_at_ms"] = p.lastAt.UnixMilli()
		m["snapshot_age_ms"] = age.Milliseconds()
		m["diff_fresh"] = age <= p.diffMaxAge()
	}
	return m
}

// podStateReceiver applies snapshot/diff in seq order; any gap asks for
// resync with state untouched. It is the reference receiver the diff
// format is tested against (BrowserPod's StateReceiver, same contract).
type podStateReceiver struct {
	seq   int64
	state *podSnapshot
}

func (r *podStateReceiver) apply(msg podStateMessage) (ok, resync bool) {
	if msg.Type == "snapshot" {
		r.seq = msg.Seq
		r.state = &podSnapshot{Target: msg.Target, Title: msg.Title,
			Process: msg.Process, Text: msg.Text, Nodes: msg.Elements}
		return true, false
	}
	if msg.Type != "diff" || r.state == nil || msg.Seq != r.seq+1 || msg.BaseSeq != r.seq {
		return false, true
	}
	byKey := map[string]*podNode{}
	order := []string{}
	for i := range r.state.Nodes {
		n := r.state.Nodes[i]
		byKey[n.Key] = &n
		order = append(order, n.Key)
	}
	for _, rem := range msg.Removed {
		delete(byKey, rem.Key)
	}
	for _, n := range msg.Added {
		node := n
		if _, exists := byKey[n.Key]; !exists {
			order = append(order, n.Key)
		}
		byKey[n.Key] = &node
	}
	for _, c := range msg.Changed {
		n, exists := byKey[c.Key]
		if !exists {
			continue
		}
		applyPodFields(n, c.Fields)
		if c.NewKey != "" && c.NewKey != c.Key {
			delete(byKey, c.Key)
			n.Key = c.NewKey
			byKey[c.NewKey] = n
			for i, k := range order {
				if k == c.Key {
					order[i] = c.NewKey
				}
			}
		}
	}
	nodes := []podNode{}
	seen := map[string]bool{}
	for _, k := range order {
		if n, exists := byKey[k]; exists && !seen[k] {
			seen[k] = true
			nodes = append(nodes, *n)
		}
	}
	r.state.Nodes = nodes
	if msg.Text != "" {
		r.state.Text = msg.Text
	}
	r.seq = msg.Seq
	return true, false
}

func applyPodFields(n *podNode, fields map[string]any) {
	for k, v := range fields {
		switch k {
		case "ref":
			n.Ref, _ = v.(string)
		case "name":
			n.Name, _ = v.(string)
		case "automation_id":
			n.AutomationID, _ = v.(string)
		case "control_type":
			n.ControlType, _ = v.(string)
		case "class_name":
			n.ClassName, _ = v.(string)
		case "enabled":
			n.Enabled, _ = v.(bool)
		case "focused":
			n.Focused, _ = v.(bool)
		case "offscreen":
			n.Offscreen, _ = v.(bool)
		case "bounds":
			if b, ok := v.([4]int); ok {
				n.Bounds = &b
			}
		case "x":
			if x, ok := v.(int); ok {
				n.X = &x
			}
		case "y":
			if y, ok := v.(int); ok {
				n.Y = &y
			}
		}
	}
}

// ---- Presence plane -----------------------------------------------------

type podCursor struct {
	X      int    `json:"x"`
	Y      int    `json:"y"`
	Intent string `json:"intent,omitempty"`
	Owner  string `json:"owner,omitempty"`
	AtMs   int64  `json:"at_ms"`
}

// podlinkState is per-App realtime state. The screen lease stays the
// authority for who may drive; this mirrors cursor + halt generation.
type podlinkState struct {
	mu        sync.Mutex
	plane     *podStatePlane
	cursor    *podCursor
	haltGen   int64
	haltCh    chan struct{} // closed on halt, then replaced
	halted    bool
	haltBy    string
	cast      *podScreencast
	castOwner string
	// Speculative prep: one pre-walked snapshot, read-only, served
	// only while fresh (podlinkPrepMaxAge) to the next pc_run.
	prepSnap     *podSnapshot
	prepAt       time.Time
	prepKey      string
	prepInFlight bool
	prepUsed     int64
	prepDropped  int64
}

func newPodlinkState() *podlinkState {
	return &podlinkState{plane: newPodStatePlane(), haltCh: make(chan struct{})}
}

func (a *App) podlink() *podlinkState {
	a.podlinkMu.Lock()
	defer a.podlinkMu.Unlock()
	if a.podlinkState == nil {
		a.podlinkState = newPodlinkState()
	}
	return a.podlinkState
}

func (s *podlinkState) setCursor(caller rpcCaller, x, y int, intent string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cursor = &podCursor{X: x, Y: y, Intent: truncateRunes(intent, 120),
		Owner: caller.displayName(), AtMs: time.Now().UnixMilli()}
}

func (s *podlinkState) cursorSnapshot() *podCursor {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cursor == nil {
		return nil
	}
	c := *s.cursor
	return &c
}

// halt is the owner kill switch for realtime work: a running script
// stops before its next input, waits wake immediately, screencast
// stops and the cursor disappears. Returns the new generation.
func (s *podlinkState) halt(by string) int64 {
	s.mu.Lock()
	s.haltGen++
	s.halted = true
	s.haltBy = by
	s.cursor = nil
	s.prepSnap = nil
	close(s.haltCh)
	s.haltCh = make(chan struct{})
	gen := s.haltGen
	cast := s.cast
	s.cast = nil
	s.castOwner = ""
	s.mu.Unlock()
	if cast != nil {
		cast.stop()
	}
	agentOverlayHide()
	return gen
}

func (s *podlinkState) generation() (int64, chan struct{}, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.haltGen, s.haltCh, s.halted
}

func (s *podlinkState) clearHalted() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.halted = false
	s.haltBy = ""
}

// ---- Video plane --------------------------------------------------------

type podFrame struct {
	Seq        int64          `json:"seq"`
	AtMs       int64          `json:"at_ms"`
	Data       map[string]any `json:"-"`
	acked      bool
	capturedAt time.Time
}

type podCastSummary struct {
	Running     bool   `json:"running"`
	Seq         int64  `json:"seq"`
	Queued      int    `json:"queued"`
	Frames      int64  `json:"frames"`
	Dropped     int64  `json:"dropped"`
	AckedSeq    int64  `json:"acked_seq"`
	AckTimeouts int64  `json:"ack_timeouts"`
	Skipped     int64  `json:"skipped_backpressure"`
	LastError   string `json:"last_error,omitempty"`
}

// podScreencast captures latest-JPEG frames with ack/drop-old
// discipline: while the newest frame is unacked, capture backs off
// (skipped, counted); after the ack timeout the stale frame is dropped
// and capture resumes. The queue never holds more than cap frames and
// frame() only ever returns the newest — stale frames are dropped,
// never queued behind RPC. A static screen still costs captures at the
// requested fps (GDI has no repaint push like CDP); fps is capped and
// the default is low, and stop/pause/revoke end it immediately.
type podScreencast struct {
	mu          sync.Mutex
	cond        chan struct{} // broadcast: closed+replaced on new frame/stop
	capture     func() (map[string]any, error)
	interval    time.Duration
	ackTimeout  time.Duration
	queue       []*podFrame
	seq         int64
	ackedSeq    int64
	frames      int64
	dropped     int64
	ackTimeouts int64
	skipped     int64
	lastError   string
	running     bool
	capturing   bool
	lastCapture time.Time
	stopCh      chan struct{}
	doneCh      chan struct{}
}

func newPodScreencast(capture func() (map[string]any, error), interval, ackTimeout time.Duration) *podScreencast {
	if interval < time.Millisecond {
		interval = time.Millisecond
	}
	return &podScreencast{capture: capture, interval: interval,
		ackTimeout: ackTimeout, cond: make(chan struct{})}
}

func (s *podScreencast) broadcastLocked() {
	close(s.cond)
	s.cond = make(chan struct{})
}

func (s *podScreencast) start() {
	s.mu.Lock()
	if s.running {
		s.mu.Unlock()
		return
	}
	s.running = true
	s.stopCh = make(chan struct{})
	s.doneCh = make(chan struct{})
	stopCh, doneCh := s.stopCh, s.doneCh
	s.mu.Unlock()
	go func() {
		defer close(doneCh)
		ticker := time.NewTicker(s.interval)
		defer ticker.Stop()
		s.captureOnce()
		for {
			select {
			case <-stopCh:
				return
			case <-ticker.C:
				s.captureOnce()
			}
		}
	}()
}

func (s *podScreencast) stop() {
	s.mu.Lock()
	if !s.running {
		s.mu.Unlock()
		return
	}
	s.running = false
	close(s.stopCh)
	doneCh := s.doneCh
	s.broadcastLocked()
	s.mu.Unlock()
	<-doneCh
}

func (s *podScreencast) captureOnce() {
	s.mu.Lock()
	if s.capturing {
		s.mu.Unlock()
		return
	}
	if len(s.queue) > 0 {
		newest := s.queue[len(s.queue)-1]
		if !newest.acked && newest.Seq > s.ackedSeq {
			if time.Since(newest.capturedAt) < s.ackTimeout {
				s.skipped++
				s.mu.Unlock()
				return
			}
			s.ackTimeouts++
		}
	}
	s.capturing = true
	s.lastCapture = time.Now()
	s.mu.Unlock()

	data, err := s.capture()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.capturing = false
	if err != nil {
		s.lastError = err.Error()
		s.broadcastLocked()
		return
	}
	s.lastError = ""
	s.seq++
	s.frames++
	frame := &podFrame{Seq: s.seq, AtMs: time.Now().UnixMilli(),
		Data: data, capturedAt: time.Now()}
	s.queue = append(s.queue, frame)
	for len(s.queue) > podlinkFrameQueueCap {
		s.queue = s.queue[1:]
		s.dropped++
	}
	s.broadcastLocked()
}

func (s *podScreencast) ack(seq int64) {
	s.mu.Lock()
	advanced := seq > s.ackedSeq
	if advanced {
		s.ackedSeq = seq
	}
	for _, f := range s.queue {
		if f.Seq <= seq {
			f.acked = true
		}
	}
	// Ack-pipelined capture: a consumer returning after a slow pull
	// acks the stale frame and the next capture starts now, instead of
	// waiting for the next ticker phase (avg interval/2 of dead time,
	// 100ms at the default 5fps). Bounded: at most 2x the requested
	// fps, only while running, only on an ack that advances.
	pipeline := advanced && s.running && !s.capturing &&
		time.Since(s.lastCapture) >= s.interval/2
	s.mu.Unlock()
	if pipeline {
		go s.captureOnce()
	}
}

func (s *podScreencast) latest() *podFrame {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.queue) == 0 {
		return nil
	}
	f := *s.queue[len(s.queue)-1]
	return &f
}

// waitFrame waits (condition, not poll) for a frame newer than sinceSeq.
func (s *podScreencast) waitFrame(ctx context.Context, sinceSeq int64, timeout time.Duration) *podFrame {
	deadline := time.Now().Add(timeout)
	for {
		s.mu.Lock()
		if len(s.queue) > 0 && s.queue[len(s.queue)-1].Seq > sinceSeq {
			f := *s.queue[len(s.queue)-1]
			s.mu.Unlock()
			return &f
		}
		if !s.running && s.seq > 0 {
			s.mu.Unlock()
			return s.latest()
		}
		ch := s.cond
		s.mu.Unlock()
		remain := time.Until(deadline)
		if remain <= 0 {
			return s.latest()
		}
		timer := time.NewTimer(remain)
		select {
		case <-ch:
			timer.Stop()
		case <-timer.C:
			return s.latest()
		case <-ctx.Done():
			timer.Stop()
			return s.latest()
		}
	}
}

func (s *podScreencast) summary() podCastSummary {
	s.mu.Lock()
	defer s.mu.Unlock()
	return podCastSummary{
		Running: s.running, Seq: s.seq, Queued: len(s.queue),
		Frames: s.frames, Dropped: s.dropped, AckedSeq: s.ackedSeq,
		AckTimeouts: s.ackTimeouts, Skipped: s.skipped, LastError: s.lastError,
	}
}

// ---- Snapshot capture ---------------------------------------------------

func (a *App) uiTreeOps() uiTreeOps {
	if a.uiOps != nil {
		return a.uiOps
	}
	return liveUITreeOps{}
}

// podProtected reports whether the screen must publish nothing right
// now: locked, sensitive app in front (guard on), or the WinPod
// console in front. Mirrors the screenshot/input guards.
func (a *App) podProtected() (bool, string) {
	info := a.desktop.status()
	if info.Locked {
		return true, "device_locked"
	}
	if checkSensitiveGuard(info, a.ownerSettings().GuardSensitiveApps) != nil {
		return true, "protected_ui"
	}
	if a.protectConsole {
		console := a.desktop.consoleWindowState()
		if console.UnresolvedHost {
			return true, "protected_ui"
		}
		if info.Foreground != nil && !info.Foreground.Minimized &&
			((console.Owner != 0 && info.Foreground.HWND == console.Owner) ||
				strings.HasPrefix(info.Foreground.Title, consoleTitlePrefix)) {
			return true, "protected_ui"
		}
	}
	return false, ""
}

func (a *App) capturePodSnapshot(ctx context.Context, args map[string]any) (*podSnapshot, error) {
	if protected, reason := a.podProtected(); protected {
		return nil, notSent(reason, "the screen is protected right now (%s); nothing was read", reason)
	}
	depth, nodeLimit, err := uiTreeBounds(args)
	if err != nil {
		return nil, err
	}
	ops := a.uiTreeOps()
	hwnd, targetDesc, err := uiTreeTarget(args, ops)
	if err != nil {
		return nil, err
	}
	raw, _, truncated, err := walkUITreeBounded(ctx, ops, hwnd, depth, nodeLimit)
	if err != nil {
		return nil, err
	}
	if raw == nil {
		return nil, notSent("window_not_found", "the target window exposes no UI Automation tree")
	}
	title, process, windowID := "", "", fmt.Sprintf("hwnd:%x", hwnd)
	for _, w := range a.desktop.listWindows() {
		if w.HWND == hwnd || (w.Handle != "" && strings.EqualFold(w.Handle, fmt.Sprintf("0x%x", hwnd))) {
			title, process = w.Title, w.Process
			windowID = fmt.Sprintf("hwnd:%x|pid:%d", hwnd, w.PID)
			break
		}
	}
	if title == "" {
		if fg := a.desktop.status().Foreground; fg != nil {
			title, process = fg.Title, fg.Process
		}
	}
	snap := flattenPodSnapshot(targetDesc, title, process, raw)
	snap.Window = windowID
	snap.HWND = hwnd
	snap.Truncated = truncated
	return snap, nil
}

func podSinceSeq(args map[string]any) *int64 {
	v, ok := args["since_seq"]
	if !ok || v == nil {
		return nil
	}
	f, ok := v.(float64)
	if !ok {
		return nil
	}
	n := int64(f)
	return &n
}

func (a *App) podPresence(caller rpcCaller) map[string]any {
	m := map[string]any{}
	if a.lease != nil {
		if snap := a.lease.snapshot(caller.ClientID); snap != nil {
			m["screen_lease"] = snap
		}
	}
	if cur := a.podlink().cursorSnapshot(); cur != nil {
		m["cursor"] = cur
	}
	_, _, halted := a.podlink().generation()
	m["halted"] = halted
	return m
}

func (a *App) backendObserve(ctx context.Context, args map[string]any, caller rpcCaller) (json.RawMessage, error) {
	state := a.podlink()
	if protected, reason := a.podProtected(); protected {
		msg := state.plane.emptyResync(reason)
		msg.Reason = reason
		return marshalPodMessage(msg, a.podPresence(caller))
	}
	snap, err := a.capturePodSnapshot(ctx, args)
	if err != nil {
		return nil, err
	}
	msg := state.plane.observe(snap, podSinceSeq(args))
	a.scheduleSpeculativePrep(args)
	return marshalPodMessage(msg, a.podPresence(caller))
}

// podPrepKey identifies the snapshot shape a prep was walked for;
// a prep is only served to a run asking for the same shape.
func podPrepKey(args map[string]any) string {
	return fmt.Sprintf("%s|%v|%d|%d", argString(args, "handle"), args["pid"],
		argInt(args, "max_depth", defaultUITreeDepth),
		argInt(args, "max_nodes", defaultUITreeNodes))
}

// scheduleSpeculativePrep pre-walks the tree once, shortly after an
// observe/run, so the next pc_run can start from a warm snapshot
// instead of paying the walk on its first step. Reversible only:
// read-only capture, no input, no cursor, no focus change. Bounded
// hard: lease must be active, owner not paused, screen not
// protected, one in flight, result served only inside
// podlinkPrepMaxAge and dropped on halt/input.
func (a *App) scheduleSpeculativePrep(args map[string]any) {
	if a.isPaused() || !a.lease.active() {
		return
	}
	state := a.podlink()
	state.mu.Lock()
	if state.prepInFlight {
		state.mu.Unlock()
		return
	}
	state.prepInFlight = true
	state.mu.Unlock()
	key := podPrepKey(args)
	// Copy the shape args; the caller's map may be reused.
	prepArgs := map[string]any{}
	for _, k := range []string{"handle", "pid", "max_depth", "max_nodes"} {
		if v, ok := args[k]; ok {
			prepArgs[k] = v
		}
	}
	go func() {
		defer func() {
			state.mu.Lock()
			state.prepInFlight = false
			state.mu.Unlock()
		}()
		time.Sleep(150 * time.Millisecond)
		if a.isPaused() || !a.lease.active() {
			return
		}
		if protected, _ := a.podProtected(); protected {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		snap, err := a.capturePodSnapshot(ctx, prepArgs)
		if err != nil {
			return
		}
		state.mu.Lock()
		state.prepSnap, state.prepAt, state.prepKey = snap, time.Now(), key
		state.mu.Unlock()
	}()
}

// takeSpeculativePrep returns the prepared snapshot when it is
// fresh and shape-matching; stale prep is dropped and counted,
// never served as current.
func (a *App) takeSpeculativePrep(args map[string]any) (*podSnapshot, time.Duration) {
	state := a.podlink()
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.prepSnap == nil {
		return nil, 0
	}
	age := time.Since(state.prepAt)
	if age > podlinkPrepMaxAge || state.prepKey != podPrepKey(args) {
		state.prepSnap = nil
		state.prepDropped++
		return nil, 0
	}
	snap := state.prepSnap
	state.prepSnap = nil
	state.prepUsed++
	return snap, age
}

func (a *App) dropSpeculativePrep() {
	state := a.podlink()
	state.mu.Lock()
	state.prepSnap = nil
	state.mu.Unlock()
}

func marshalPodMessage(msg podStateMessage, presence map[string]any) (json.RawMessage, error) {
	raw, err := json.Marshal(msg)
	if err != nil {
		return nil, err
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, err
	}
	m["podlink"] = 1
	m["plane"] = "state"
	for k, v := range presence {
		m[k] = v
	}
	return marshalMap(m)
}

// ---- Control plane ------------------------------------------------------

func resolvePodTarget(snap *podSnapshot, target map[string]any) (*podNode, error) {
	if target == nil {
		return nil, notSent("invalid_argument", "target_required: pass {name}, {automation_id}, {control_type}, {ref} or {x,y}")
	}
	if x, xok := target["x"].(float64); xok {
		if y, yok := target["y"].(float64); yok && target["name"] == nil && target["ref"] == nil {
			xi, yi := int(x), int(y)
			return &podNode{Ref: "", X: &xi, Y: &yi, Enabled: true}, nil
		}
	}
	ref := argString(target, "ref")
	name := strings.ToLower(argString(target, "name"))
	automationID := argString(target, "automation_id")
	controlType := strings.ToLower(argString(target, "control_type"))
	className := strings.ToLower(argString(target, "class_name"))
	var matches []podNode
	for _, n := range snap.Nodes {
		if ref != "" && n.Ref != ref {
			continue
		}
		if name != "" && !strings.Contains(strings.ToLower(n.Name), name) {
			continue
		}
		if automationID != "" && !strings.EqualFold(n.AutomationID, automationID) {
			continue
		}
		if controlType != "" && n.ControlType != controlType {
			continue
		}
		if className != "" && !strings.Contains(strings.ToLower(n.ClassName), className) {
			continue
		}
		matches = append(matches, n)
	}
	desc := fmt.Sprintf("%v", target)
	if len(matches) == 0 {
		return nil, notSent("target_not_found", "target_not_found: no control matches %s", desc)
	}
	if len(matches) > 1 {
		return nil, notSent("target_ambiguous", "target_ambiguous: %d controls match %s; narrow with automation_id or ref", len(matches), desc)
	}
	return &matches[0], nil
}

// podNodeOccurrence reads the occurrence suffix flattenPodSnapshot
// minted into the semantic key ("...|<occurrence>").
func podNodeOccurrence(key string) int {
	i := strings.LastIndex(key, "|")
	if i < 0 {
		return 0
	}
	n, err := strconv.Atoi(key[i+1:])
	if err != nil || n < 0 {
		return 0
	}
	return n
}

func podConditionMet(snap *podSnapshot, step map[string]any) bool {
	if text := argString(step, "text"); text != "" {
		if strings.Contains(strings.ToLower(snap.Text), strings.ToLower(text)) ||
			strings.Contains(strings.ToLower(snap.Title), strings.ToLower(text)) {
			return true
		}
		return false
	}
	if wt := argString(step, "window_title"); wt != "" {
		return strings.Contains(strings.ToLower(snap.Title), strings.ToLower(wt))
	}
	if target, ok := step["target"].(map[string]any); ok {
		_, err := resolvePodTarget(snap, target)
		return err == nil
	}
	return true
}

var podInputIntents = map[string]bool{
	"tap": true, "click": true, "type": true, "key": true,
	"scroll": true, "open_app": true, "open_url": true, "navigate": true,
}

// checkPodDriver is the per-input gate: pause, halt generation and
// lease ownership are re-checked before every input step, so revoke /
// pause / interrupt land before the next consequential action.
func (a *App) checkPodDriver(caller rpcCaller, gen int64) error {
	if a.isPaused() {
		return notSent("paused", pausedMessage)
	}
	curGen, _, _ := a.podlink().generation()
	if curGen != gen {
		return notSent("lease_lost", "lease_lost: the owner interrupted or revoked control; the script stopped before its next input")
	}
	if caller.ClientID != "" && a.lease != nil {
		snap := a.lease.snapshot(caller.ClientID)
		if snap == nil || snap.Mine == nil || !*snap.Mine {
			return notSent("lease_lost", "lease_lost: no active screen lease for this client (revoked or expired)")
		}
	}
	return nil
}

// podRunCache is speculative snapshot reuse inside one pc_run: a tree
// walked for a wait/read stays valid for the next step's target
// resolution and for the final observe until an input lands (input
// dirties it) or it ages past podlinkSnapReuse. Event waits wake
// far apart, so a wait always re-walks; only back-to-back steps
// reuse. Each reuse saves one full UIA tree walk.
const podlinkSnapReuse = 40 * time.Millisecond

type podRunCache struct {
	snap    *podSnapshot
	at      time.Time
	dirty   bool
	prepAge time.Duration // set when seeded from speculative prep
}

func (c *podRunCache) get(ctx context.Context, a *App, args map[string]any) (*podSnapshot, error) {
	if c != nil && !c.dirty && c.snap != nil && time.Since(c.at) <= podlinkSnapReuse {
		return c.snap, nil
	}
	if c != nil && c.snap == nil {
		if snap, age := a.takeSpeculativePrep(args); snap != nil {
			c.snap, c.at, c.dirty, c.prepAge = snap, time.Now(), false, age
			return snap, nil
		}
	}
	snap, err := a.capturePodSnapshot(ctx, args)
	if err == nil && c != nil {
		c.snap, c.at, c.dirty = snap, time.Now(), false
	}
	return snap, err
}

func (c *podRunCache) invalidate() {
	if c != nil {
		c.dirty = true
	}
}

func (a *App) backendRun(ctx context.Context, args map[string]any, caller rpcCaller) (json.RawMessage, string, error) {
	rawSteps, _ := args["steps"].([]any)
	if len(rawSteps) == 0 {
		return nil, "run 0 steps", notSent("invalid_argument", "steps_required: pc_run needs a non-empty steps array")
	}
	if len(rawSteps) > podlinkMaxSteps {
		return nil, "run", notSent("invalid_argument", "steps_too_many: max %d steps per pc_run", podlinkMaxSteps)
	}
	steps := make([]map[string]any, len(rawSteps))
	needsInput := false
	for i, raw := range rawSteps {
		step, ok := raw.(map[string]any)
		if !ok {
			return nil, "run", notSent("invalid_argument", "step %d must be an object with an intent", i)
		}
		steps[i] = step
		if podInputIntents[argString(step, "intent")] {
			needsInput = true
		}
	}
	// pc_run's capability is pc:ui (it reads the tree); input steps
	// additionally need pc:input, checked before anything is sent.
	if needsInput && caller.ClientID != "" && caller.Scope != "" &&
		!capabilityAllowed(caller.Scope, scopeInput) {
		return nil, "run", &backendError{outcomeNotSent, "insufficient_scope",
			"this connection was not approved for the pc:input scope, so pc_run cannot send input steps", nil}
	}
	state := a.podlink()
	state.clearHalted()
	gen, _, _ := state.generation()
	started := time.Now()
	cache := &podRunCache{dirty: true}
	results := []map[string]any{}
	delivered := false
	var failErr error
	failedStep := -1

	for i, step := range steps {
		intent := argString(step, "intent")
		var err error
		var result map[string]any
		if podInputIntents[intent] {
			err = a.checkPodDriver(caller, gen)
		}
		if err == nil {
			result, err = a.runPodStep(ctx, args, step, caller, gen, cache)
		}
		if err != nil {
			failErr, failedStep = err, i
			break
		}
		if podInputIntents[intent] {
			delivered = true
		}
		results = append(results, result)
	}

	out := map[string]any{
		"podlink": 1, "plane": "control", "ok": failErr == nil,
		"results": results, "took_ms": time.Since(started).Milliseconds(),
	}
	if failErr != nil {
		out["failed_step"] = failedStep
		out["intent"] = argString(steps[failedStep], "intent")
		out["error"] = failErr.Error()
		if be, ok := failErr.(*backendError); ok {
			out["error_code"] = be.Code
			out["outcome"] = be.Outcome
			if delivered && be.Outcome == outcomeNotSent {
				// Earlier inputs landed; the script as a whole is not
				// safely replayable even though this step sent nothing.
				out["outcome"] = outcomeUnknown
			}
		} else {
			out["error_code"] = "backend_error"
			out["outcome"] = outcomeUnknown
		}
	} else {
		out["outcome"] = outcomeSent
		if !delivered {
			out["outcome"] = outcomeNotSent
		}
	}
	// Final observe diff: the result carries what changed, so one model
	// turn covers the whole flow. A protected screen clears retained
	// text instead of leaking it.
	if protected, reason := a.podProtected(); protected {
		msg := state.plane.emptyResync(reason)
		msg.Reason = reason
		out["observe"] = msg
	} else if snap, err := cache.get(ctx, a, args); err == nil {
		out["observe"] = state.plane.observe(snap, podSinceSeq(args))
	} else {
		out["observe_error"] = err.Error()
	}
	if cache.prepAge > 0 {
		out["prepared_snapshot_age_ms"] = cache.prepAge.Milliseconds()
	}
	for k, v := range a.podPresence(caller) {
		out[k] = v
	}
	if delivered {
		// Input changed the screen: any older prep is stale truth.
		a.dropSpeculativePrep()
	}
	a.scheduleSpeculativePrep(args)
	res, err := marshalMap(out)
	return res, fmt.Sprintf("run %d steps", len(steps)), err
}

func (a *App) runPodStep(ctx context.Context, runArgs, step map[string]any, caller rpcCaller, gen int64, cache *podRunCache) (map[string]any, error) {
	intent := argString(step, "intent")
	state := a.podlink()
	switch intent {
	case "tap", "click":
		snap, err := cache.get(ctx, a, runArgs)
		if err != nil {
			return nil, err
		}
		target, _ := step["target"].(map[string]any)
		node, err := resolvePodTarget(snap, target)
		if err != nil {
			return nil, err
		}
		if !node.Enabled {
			return nil, notSent("target_disabled", "target %q is disabled", node.Name)
		}
		if node.Offscreen {
			return nil, notSent("target_offscreen", "target %q is offscreen", node.Name)
		}
		if err := a.checkPodDriver(caller, gen); err != nil {
			return nil, err
		}
		button := strings.ToLower(argString(step, "button"))
		if button == "" {
			button = "left"
		}
		// Semantic first: a plain left tap on an identified node goes
		// through its UIA control pattern (Invoke, then Toggle /
		// SelectionItem) — no cursor travel, no 30ms settle, no
		// coordinate guessing. Right/double clicks and raw {x,y}
		// targets have no pattern meaning and stay coordinate input.
		// A pattern call that fails is reported, never blind-retried
		// as a click (the action may have landed).
		if button == "left" && !argBool(step, "double_click") && node.Ref != "" {
			if invoker, ok := a.uiTreeOps().(uiInvoker); ok {
				if node.X != nil && node.Y != nil {
					if err := a.guardDesktopClick(&clickTarget{*node.X, *node.Y}); err != nil {
						return nil, err
					}
					state.setCursor(caller, *node.X, *node.Y, "tap "+node.Name)
				} else if err := a.guardDesktop(); err != nil {
					return nil, err
				}
				cache.invalidate()
				method, invoked, err := invoker.Invoke(snap.HWND, uiInvokeTarget{
					Name: node.Name, AutomationID: node.AutomationID,
					ControlType: node.ControlType, ClassName: node.ClassName,
					Occurrence: podNodeOccurrence(node.Key),
				})
				if err != nil {
					return nil, err
				}
				if invoked {
					result := map[string]any{"intent": intent, "ref": node.Ref,
						"name": node.Name, "via": method}
					if node.X != nil && node.Y != nil {
						result["x"], result["y"] = *node.X, *node.Y
					}
					return result, nil
				}
			}
		}
		if node.X == nil || node.Y == nil {
			return nil, notSent("target_no_bounds", "target %q has no bounds to click and no UIA pattern to invoke", node.Name)
		}
		if err := a.guardDesktopClick(&clickTarget{*node.X, *node.Y}); err != nil {
			return nil, err
		}
		state.setCursor(caller, *node.X, *node.Y, "tap "+node.Name)
		cache.invalidate()
		if err := a.desktop.click(*node.X, *node.Y, button, argBool(step, "double_click")); err != nil {
			return nil, err
		}
		return map[string]any{"intent": intent, "ref": node.Ref, "name": node.Name,
			"x": *node.X, "y": *node.Y, "via": "coordinates"}, nil
	case "type":
		text := argString(step, "text")
		submit := argBool(step, "submit")
		if text == "" && !submit {
			return nil, notSent("invalid_argument", "type step needs text, or submit:true")
		}
		if len([]rune(text)) > 10000 {
			return nil, notSent("invalid_argument", "type step text is capped at 10000 chars; use clipboard paste for longer text")
		}
		if target, ok := step["target"].(map[string]any); ok {
			if _, err := a.runPodStep(ctx, runArgs,
				map[string]any{"intent": "click", "target": target}, caller, gen, cache); err != nil {
				return nil, err
			}
		}
		if err := a.checkPodDriver(caller, gen); err != nil {
			return nil, err
		}
		if err := a.guardDesktop(); err != nil {
			return nil, err
		}
		info := a.desktop.status()
		state.setCursor(caller, info.CursorX, info.CursorY, "type")
		cache.invalidate()
		if text != "" {
			if err := a.desktop.typeText(text); err != nil {
				return nil, err
			}
		}
		if submit {
			if err := a.desktop.key("enter"); err != nil {
				return nil, err
			}
		}
		// Typed text is never echoed, length only.
		return map[string]any{"intent": "type", "typed_length": len([]rune(text)), "submit": submit}, nil
	case "key":
		combo := strings.TrimSpace(argString(step, "key"))
		if combo == "" {
			return nil, notSent("invalid_argument", "key step needs a key or combo like \"ctrl+c\"")
		}
		if err := a.guardDesktop(); err != nil {
			return nil, err
		}
		cache.invalidate()
		if err := a.desktop.key(combo); err != nil {
			return nil, err
		}
		return map[string]any{"intent": "key", "key": combo}, nil
	case "scroll":
		delta := argInt(step, "delta", 0)
		direction := strings.ToLower(argString(step, "direction"))
		if delta == 0 {
			switch direction {
			case "up", "right":
				delta = 3
			case "left":
				delta = -3
			default:
				delta = -3
			}
		}
		x, y := -1, -1
		if target, ok := step["target"].(map[string]any); ok {
			snap, err := cache.get(ctx, a, runArgs)
			if err != nil {
				return nil, err
			}
			node, err := resolvePodTarget(snap, target)
			if err != nil {
				return nil, err
			}
			if node.X != nil && node.Y != nil {
				x, y = *node.X, *node.Y
				state.setCursor(caller, x, y, "scroll")
			}
		}
		if err := a.guardDesktop(); err != nil {
			return nil, err
		}
		horizontal := argBool(step, "horizontal") || direction == "left" || direction == "right"
		cache.invalidate()
		if err := a.desktop.scroll(x, y, delta, horizontal); err != nil {
			return nil, err
		}
		return map[string]any{"intent": "scroll", "delta": delta}, nil
	case "open_app":
		app := strings.TrimSpace(argString(step, "app"))
		if app == "" {
			return nil, notSent("invalid_argument", "open_app step needs an app name or path")
		}
		if err := a.guardDesktop(); err != nil {
			return nil, err
		}
		// No settle: the script author waits on a condition (wait step)
		// instead of the runner guessing how long a launch takes.
		cache.invalidate()
		if err := a.desktop.openApp(app); err != nil {
			return nil, err
		}
		return map[string]any{"intent": "open_app", "app": app}, nil
	case "open_url", "navigate":
		rawURL := strings.TrimSpace(argString(step, "url"))
		if !strings.HasPrefix(rawURL, "http://") && !strings.HasPrefix(rawURL, "https://") {
			return nil, notSent("invalid_argument", "open_url step only opens http(s) URLs")
		}
		if err := a.guardDesktop(); err != nil {
			return nil, err
		}
		cache.invalidate()
		if err := a.desktop.openURL(rawURL); err != nil {
			return nil, err
		}
		return map[string]any{"intent": intent, "url": rawURL}, nil
	case "wait", "assert":
		timeoutMs := argInt(step, "timeout_ms", 0)
		if timeoutMs == 0 && intent == "wait" {
			timeoutMs = 5000
		}
		if timeoutMs < 0 {
			timeoutMs = 0
		}
		if timeoutMs > 30000 {
			timeoutMs = 30000
		}
		started := time.Now()
		deadline := started.Add(time.Duration(timeoutMs) * time.Millisecond)
		_, haltCh, _ := state.generation()
		// Event-driven wait: subscribe to UIA structure/property/focus
		// events on the target window BEFORE the first check (no
		// missed-change race), then wake on events instead of polling
		// the tree on a cadence. The only timers left are the deadline,
		// a 2s missed-event safety recheck, and halt/pause/context.
		// Without an event source the wait degrades to a named
		// 250ms fallback recheck, reported in the result.
		waitMode := "fallback_poll"
		var events <-chan struct{}
		if src, ok := a.uiTreeOps().(uiEventSource); ok && timeoutMs > 0 {
			if hwnd, _, err := uiTreeTarget(runArgs, a.uiTreeOps()); err == nil && hwnd != 0 {
				if sub, err := src.SubscribeUIEvents(hwnd); err == nil && sub != nil {
					defer sub.Close()
					events = sub.Events()
					waitMode = "event"
				}
			}
		}
		checks := 0
		for {
			snap, err := a.capturePodSnapshot(ctx, runArgs)
			if err != nil {
				return nil, err
			}
			checks++
			if cache != nil {
				cache.snap, cache.at, cache.dirty = snap, time.Now(), false
			}
			if podConditionMet(snap, step) {
				return map[string]any{"intent": intent, "found": true,
					"wait": waitMode, "checks": checks,
					"waited_ms": time.Since(started).Milliseconds()}, nil
			}
			remain := time.Until(deadline)
			if remain <= 0 {
				code := "wait_timeout"
				if intent == "assert" {
					code = "assert_failed"
				}
				return nil, notSent(code, "%s: condition not met within %dms (text=%q window_title=%q)",
					code, timeoutMs, argString(step, "text"), argString(step, "window_title"))
			}
			recheck := podlinkWaitFallbackPoll
			if events != nil {
				recheck = podlinkWaitSafetyRecheck
			}
			if remain < recheck {
				recheck = remain
			}
			timer := time.NewTimer(recheck)
			select {
			case <-events:
				timer.Stop()
			case <-haltCh:
				timer.Stop()
				return nil, notSent("lease_lost", "lease_lost: interrupted while waiting; the script stopped")
			case <-ctx.Done():
				timer.Stop()
				return nil, &backendError{Outcome: outcomeUnknown, Code: "request_cancelled",
					Msg: "request cancelled while waiting"}
			case <-timer.C:
			}
			if a.isPaused() {
				return nil, notSent("paused", pausedMessage)
			}
		}
	case "prep":
		// Speculative preparation, reversible only: resolve the
		// target and probe which pattern a tap would use, without
		// delivering any input. A script can prep every target
		// first and fail fast before the first consequential step.
		snap, err := cache.get(ctx, a, runArgs)
		if err != nil {
			return nil, err
		}
		target, _ := step["target"].(map[string]any)
		node, err := resolvePodTarget(snap, target)
		if err != nil {
			return nil, err
		}
		via := "coordinates"
		if node.Ref != "" {
			if prober, ok := a.uiTreeOps().(uiProber); ok {
				method, probed, err := prober.Probe(snap.HWND, uiInvokeTarget{
					Name: node.Name, AutomationID: node.AutomationID,
					ControlType: node.ControlType, ClassName: node.ClassName,
					Occurrence: podNodeOccurrence(node.Key),
				})
				if err != nil {
					return nil, err
				}
				if probed {
					via = method
				}
			}
		}
		return map[string]any{"intent": "prep", "prepared": true,
			"ref": node.Ref, "name": node.Name, "via": via,
			"enabled": node.Enabled, "offscreen": node.Offscreen,
			"reversible": true}, nil
	case "read":
		snap, err := cache.get(ctx, a, runArgs)
		if err != nil {
			return nil, err
		}
		return map[string]any{"intent": "read", "title": snap.Title,
			"process": snap.Process, "text": truncateRunes(snap.Text, 2000),
			"elements": len(snap.Nodes)}, nil
	}
	return nil, notSent("invalid_argument", "unknown_intent: %q (tap, type, key, scroll, open_app, open_url, wait, assert, prep, read)", intent)
}

// ---- Screencast + interrupt tools ---------------------------------------

func (a *App) backendScreencast(ctx context.Context, args map[string]any, caller rpcCaller) (json.RawMessage, error) {
	action := strings.ToLower(argString(args, "action"))
	if action == "" {
		action = "status"
	}
	state := a.podlink()
	castForCaller := func() (*podScreencast, error) {
		state.mu.Lock()
		defer state.mu.Unlock()
		if state.cast == nil {
			return nil, notSent("screencast_not_running", "no screencast is running; start one with pc_screencast action:start")
		}
		if state.castOwner != "" && caller.ClientID != "" && state.castOwner != caller.ClientID {
			return nil, notSent("busy", "another client owns the running screencast; pc_interrupt stops it")
		}
		return state.cast, nil
	}
	switch action {
	case "start":
		if a.isPaused() {
			return nil, notSent("paused", pausedMessage)
		}
		fps := argInt(args, "fps", 5)
		if fps < 1 {
			fps = 1
		}
		if fps > 15 {
			fps = 15
		}
		maxWidth := argInt(args, "max_width", 960)
		quality := argInt(args, "quality", 60)
		state.mu.Lock()
		if state.cast != nil {
			state.cast.stop()
		}
		capture := func() (map[string]any, error) {
			if a.isPaused() {
				return nil, notSent("paused", pausedMessage)
			}
			return captureScreenshot(a.desktop, a.guardDesktopCapture, maxWidth, quality)
		}
		cast := newPodScreencast(capture, time.Second/time.Duration(fps), podlinkAckTimeout)
		state.cast = cast
		state.castOwner = caller.ClientID
		state.mu.Unlock()
		cast.start()
		return marshalMap(map[string]any{"podlink": 1, "plane": "video",
			"action": "start", "fps": fps, "screencast": cast.summary()})
	case "stop":
		cast, err := castForCaller()
		if err != nil {
			if be, ok := err.(*backendError); ok && be.Code == "screencast_not_running" {
				return marshalMap(map[string]any{"podlink": 1, "plane": "video",
					"action": "stop", "screencast": podCastSummary{}})
			}
			return nil, err
		}
		state.mu.Lock()
		state.cast = nil
		state.castOwner = ""
		state.mu.Unlock()
		if cast != nil {
			cast.stop()
			return marshalMap(map[string]any{"podlink": 1, "plane": "video",
				"action": "stop", "screencast": cast.summary()})
		}
		return marshalMap(map[string]any{"podlink": 1, "plane": "video",
			"action": "stop", "screencast": podCastSummary{}})
	case "ack":
		cast, err := castForCaller()
		if err != nil {
			return nil, err
		}
		cast.ack(int64(argInt(args, "ack_seq", 0)))
		return marshalMap(map[string]any{"podlink": 1, "plane": "video",
			"action": "ack", "screencast": cast.summary()})
	case "frame":
		cast, err := castForCaller()
		if err != nil {
			return nil, err
		}
		if ackSeq := argInt(args, "ack_seq", 0); ackSeq > 0 {
			cast.ack(int64(ackSeq))
		}
		waitMs := argInt(args, "wait_ms", 1000)
		if waitMs < 0 {
			waitMs = 0
		}
		if waitMs > 5000 {
			waitMs = 5000
		}
		since := int64(argInt(args, "since_seq", 0))
		frame := cast.waitFrame(ctx, since, time.Duration(waitMs)*time.Millisecond)
		out := map[string]any{"podlink": 1, "plane": "video", "action": "frame",
			"screencast": cast.summary()}
		if frame == nil {
			out["frame"] = nil
			if errText := cast.summary().LastError; errText != "" {
				out["error"] = errText
			}
			return marshalMap(out)
		}
		// Ack the frame we hand out: the consumer acking is what lets
		// capture proceed; passing ack_seq explicitly also works.
		cast.ack(frame.Seq)
		out["seq"] = frame.Seq
		out["at_ms"] = frame.AtMs
		out["age_ms"] = time.Since(frame.capturedAt).Milliseconds()
		for k, v := range frame.Data {
			out[k] = v
		}
		out["screencast"] = cast.summary()
		return marshalMap(out)
	case "status":
		state.mu.Lock()
		cast := state.cast
		state.mu.Unlock()
		if cast == nil {
			return marshalMap(map[string]any{"podlink": 1, "plane": "video",
				"action": "status", "screencast": podCastSummary{}})
		}
		return marshalMap(map[string]any{"podlink": 1, "plane": "video",
			"action": "status", "screencast": cast.summary()})
	}
	return nil, notSent("invalid_argument", "pc_screencast action must be start, stop, frame, ack or status")
}

// backendInterrupt is the presence kill switch: revoke the lease, halt
// any running script before its next input, stop screencast, hide the
// overlay cursor. It deliberately bypasses the screen lease (screenNone)
// so it can land while a script holds it.
func (a *App) backendInterrupt(caller rpcCaller) (json.RawMessage, error) {
	revoked := ""
	if a.lease != nil {
		if snap := a.lease.snapshot(caller.ClientID); snap != nil {
			revoked = snap.Owner
		}
		a.lease.clear()
	}
	gen := a.podlink().halt("interrupt")
	agentOverlayHide()
	return marshalMap(map[string]any{
		"podlink": 1, "plane": "presence", "interrupted": true,
		"revoked_lease_owner": revoked, "halt_generation": gen,
		"cursor": nil, "screencast": podCastSummary{},
	})
}

// podlinkStatus is pc_status metadata only — never screen text.
func (a *App) podlinkStatus(caller rpcCaller) map[string]any {
	state := a.podlink()
	seq, nodes, diffs, resyncs := state.plane.stats()
	m := map[string]any{
		"seq": seq, "node_count": nodes, "diffs": diffs, "resyncs": resyncs,
		"budgets": map[string]any{
			"max_diff_nodes": podlinkMaxDiffNodes, "frame_queue": podlinkFrameQueueCap,
			"max_fps": 15, "ack_timeout_ms": podlinkAckTimeout.Milliseconds(),
		},
	}
	m["tree"] = state.plane.freshness()
	state.mu.Lock()
	m["prep"] = map[string]any{
		"used": state.prepUsed, "dropped_stale": state.prepDropped,
		"ready": state.prepSnap != nil, "max_age_ms": podlinkPrepMaxAge.Milliseconds(),
	}
	state.mu.Unlock()
	for k, v := range a.podPresence(caller) {
		m[k] = v
	}
	state.mu.Lock()
	cast := state.cast
	state.mu.Unlock()
	if cast != nil {
		m["screencast"] = cast.summary()
	}
	return m
}
