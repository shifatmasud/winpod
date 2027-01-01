package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeUIOps serves scripted UIA trees: each Tree call returns the next
// tree (the last one repeats), so a test can model the screen changing
// under a script exactly the way a real app changes it.
type fakeUIOps struct {
	mu    sync.Mutex
	trees []*uiRawNode
	calls int
}

func (f *fakeUIOps) Tree(hwnd uintptr, depth, nodeLimit int) (*uiRawNode, int, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	i := f.calls
	f.calls++
	if i >= len(f.trees) {
		i = len(f.trees) - 1
	}
	root := f.trees[i]
	return root, countRaw(root), false, nil
}
func (f *fakeUIOps) ResolveHWND(pid int) (uintptr, bool) { return 7, true }
func (f *fakeUIOps) ForegroundHWND() uintptr             { return 7 }

func countRaw(n *uiRawNode) int {
	c := 1
	for i := range n.Children {
		c += countRaw(&n.Children[i])
	}
	return c
}

func rawNode(name, id string, typeID int, bounds [4]int, children ...uiRawNode) uiRawNode {
	b := bounds
	return uiRawNode{Name: name, AutomationID: id, ControlTypeID: typeID,
		Bounds: &b, Enabled: true, Children: children}
}

func searchTree(result string) *uiRawNode {
	kids := []uiRawNode{
		rawNode("Search", "searchBox", 50004, [4]int{10, 10, 210, 40}),
		rawNode("Go", "goBtn", 50000, [4]int{220, 10, 280, 40}),
	}
	if result != "" {
		kids = append(kids, rawNode(result, "resultText", 50020, [4]int{10, 60, 300, 90}))
	}
	root := rawNode("Finder", "", 50032, [4]int{0, 0, 800, 600}, kids...)
	return &root
}

func podlinkTestApp(t *testing.T, trees ...*uiRawNode) (*App, *fakeDesktop) {
	t.Helper()
	app := newTestOnlyApp(t)
	fake := app.desktop.(*fakeDesktop)
	fake.opErr = map[string]error{
		"click": nil, "type": nil, "key": nil, "scroll": nil,
		"open_app": nil, "open_url": nil,
	}
	fake.info.Foreground = &windowInfo{Handle: "0x7", Title: "Finder", Process: "finder.exe", PID: 42, HWND: 7}
	fake.windows = []windowInfo{*fake.info.Foreground}
	app.uiOps = &fakeUIOps{trees: trees}
	return app, fake
}

func callPodlink(t *testing.T, app *App, action string, args map[string]any) map[string]any {
	t.Helper()
	raw, err := app.callBackend(context.Background(), action, args, rpcCaller{})
	if err != nil {
		t.Fatalf("%s: %v", action, err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestPodLinkObserveSnapshotThenDiffThenResync(t *testing.T) {
	app, _ := podlinkTestApp(t, searchTree(""), searchTree("3 results"), searchTree("4 results"))

	first := callPodlink(t, app, "observe", map[string]any{})
	if first["type"] != "snapshot" || first["seq"] != float64(1) {
		t.Fatalf("first observe = %v, want snapshot seq 1", first)
	}
	els, _ := first["elements"].([]any)
	if len(els) != 3 {
		t.Fatalf("snapshot elements = %d, want 3", len(els))
	}

	second := callPodlink(t, app, "observe", map[string]any{"since_seq": float64(1)})
	if second["type"] != "diff" || second["seq"] != float64(2) || second["base_seq"] != float64(1) {
		t.Fatalf("second observe = %v, want diff seq 2 base 1", second)
	}
	added, _ := second["added"].([]any)
	if len(added) != 1 {
		t.Fatalf("diff added = %v, want the result node only", second["added"])
	}

	// Stale since_seq: never diff into the void, resync snapshot instead.
	third := callPodlink(t, app, "observe", map[string]any{"since_seq": float64(1)})
	if third["type"] != "snapshot" || third["resync"] != true || third["seq"] != float64(3) {
		t.Fatalf("stale observe = %v, want resync snapshot seq 3", third)
	}
}

func TestPodLinkDiffRenameAndReceiverGap(t *testing.T) {
	plane := newPodStatePlane()
	aTree := searchTree("")
	aTree.Children[1].AutomationID = "" // name-keyed node: rename mints a new key
	a := flattenPodSnapshot("handle 0x7", "Finder", "finder.exe", aTree)
	bTree := searchTree("")
	bTree.Children[1].AutomationID = ""
	bTree.Children[1].Name = "Search now"
	b := flattenPodSnapshot("handle 0x7", "Finder", "finder.exe", bTree)

	snap := plane.observe(a, nil)
	one := int64(1)
	diff := plane.observe(b, &one)
	if diff.Type != "diff" || len(diff.Changed) != 1 || len(diff.Added) != 0 || len(diff.Removed) != 0 {
		t.Fatalf("rename diff = %+v, want one changed, no add/remove", diff)
	}
	if diff.Changed[0].NewKey == "" {
		t.Fatal("rename must carry new_key so the receiver can rekey")
	}

	recv := &podStateReceiver{}
	if ok, _ := recv.apply(snap); !ok {
		t.Fatal("receiver rejected snapshot")
	}
	if ok, _ := recv.apply(diff); !ok {
		t.Fatal("receiver rejected in-order diff")
	}
	// Replay the same diff: seq gap, state untouched, resync requested.
	if ok, resync := recv.apply(diff); ok || !resync {
		t.Fatalf("receiver replay ok=%v resync=%v, want gap resync", ok, resync)
	}
	found := false
	for _, n := range recv.state.Nodes {
		if n.Name == "Search now" {
			found = true
		}
	}
	if !found {
		t.Fatal("receiver state missing renamed node")
	}
}

func TestPodLinkPasswordNameNeverLeaves(t *testing.T) {
	tree := searchTree("")
	pw := rawNode("hunter2", "pw", 50004, [4]int{10, 100, 210, 130})
	pw.Password = true
	tree.Children = append(tree.Children, pw)
	snap := flattenPodSnapshot("t", "Finder", "finder.exe", tree)
	for _, n := range snap.Nodes {
		if strings.Contains(n.Name, "hunter2") || strings.Contains(n.Key, "hunter2") {
			t.Fatalf("password leaked in node %+v", n)
		}
	}
	if strings.Contains(snap.Text, "hunter2") {
		t.Fatal("password leaked in snapshot text")
	}
}

func TestPodLinkResolveTargetUniqueness(t *testing.T) {
	snap := flattenPodSnapshot("t", "Finder", "finder.exe", searchTree(""))
	node, err := resolvePodTarget(snap, map[string]any{"automation_id": "goBtn"})
	if err != nil || node.Name != "Go" {
		t.Fatalf("resolve by id = %+v, %v", node, err)
	}
	if _, err := resolvePodTarget(snap, map[string]any{"control_type": "edit"}); err != nil {
		t.Fatalf("unique type resolve: %v", err)
	}
	dup := searchTree("")
	dup.Children = append(dup.Children, rawNode("Go", "goBtn2", 50000, [4]int{300, 10, 360, 40}))
	snap2 := flattenPodSnapshot("t", "Finder", "finder.exe", dup)
	if _, err := resolvePodTarget(snap2, map[string]any{"name": "Go"}); err == nil ||
		!strings.Contains(err.Error(), "ambiguous") {
		t.Fatalf("ambiguous target err = %v", err)
	}
	if _, err := resolvePodTarget(snap, map[string]any{"name": "Nope"}); err == nil ||
		!strings.Contains(err.Error(), "not_found") {
		t.Fatalf("missing target err = %v", err)
	}
}

func TestPodLinkRunLocalScriptNoSettle(t *testing.T) {
	// Tree sequence: resolve type target, then wait sees results, then
	// read, then final observe.
	app, fake := podlinkTestApp(t,
		searchTree(""), searchTree("3 results"), searchTree("3 results"), searchTree("3 results"))
	started := time.Now()
	res := callPodlink(t, app, "run", map[string]any{
		"steps": []any{
			map[string]any{"intent": "type", "target": map[string]any{"name": "Search"},
				"text": "secret query", "submit": true},
			map[string]any{"intent": "wait", "text": "results", "timeout_ms": float64(2000)},
			map[string]any{"intent": "read"},
		},
	})
	elapsed := time.Since(started)
	if res["ok"] != true {
		t.Fatalf("run = %v", res)
	}
	// Legacy click/type each settle 300ms; a local script must not.
	if elapsed > 250*time.Millisecond {
		t.Fatalf("run took %v; settle sleeps leaked into the script runner", elapsed)
	}
	raw, _ := json.Marshal(res)
	if strings.Contains(string(raw), "secret query") {
		t.Fatal("typed text echoed in run result")
	}
	if fake.lastType != "secret query" {
		t.Fatalf("fake typed %q", fake.lastType)
	}
	obs, _ := res["observe"].(map[string]any)
	if obs == nil || obs["seq"] == nil {
		t.Fatalf("run result missing final observe: %v", res)
	}
	t.Logf("3-step local run (type+wait+read+observe) took %v", elapsed)
}

func TestPodLinkRunDivergenceStopsScript(t *testing.T) {
	app, fake := podlinkTestApp(t, searchTree(""))
	res := callPodlink(t, app, "run", map[string]any{
		"steps": []any{
			map[string]any{"intent": "wait", "text": "never appears", "timeout_ms": float64(150)},
			map[string]any{"intent": "click", "target": map[string]any{"name": "Go"}},
		},
	})
	if res["ok"] != false || res["failed_step"] != float64(0) {
		t.Fatalf("run = %v, want failure at step 0", res)
	}
	for _, c := range fake.calls {
		if c == "click" {
			t.Fatal("input delivered after divergence")
		}
	}
}

func TestPodLinkInterruptHaltsWaitAndClearsLease(t *testing.T) {
	app, _ := podlinkTestApp(t, searchTree(""))
	caller := rpcCaller{ClientID: "c1", ClientName: "Agent", Scope: scopeFull}
	release, _, conflict := app.lease.acquire(caller, "pc_run", screenControl)
	if conflict != nil {
		t.Fatal("lease conflict")
	}
	defer release()
	app.podlink().setCursor(caller, 10, 20, "tap Go")

	done := make(chan map[string]any, 1)
	go func() {
		raw, err := app.callBackend(context.Background(), "run", map[string]any{
			"steps": []any{
				map[string]any{"intent": "wait", "text": "never", "timeout_ms": float64(10000)},
				map[string]any{"intent": "click", "target": map[string]any{"name": "Go"}},
			},
		}, caller)
		if err != nil {
			done <- map[string]any{"err": err.Error()}
			return
		}
		var m map[string]any
		_ = json.Unmarshal(raw, &m)
		done <- m
	}()
	time.Sleep(80 * time.Millisecond)
	started := time.Now()
	callPodlink(t, app, "interrupt", map[string]any{})
	select {
	case res := <-done:
		if time.Since(started) > time.Second {
			t.Fatalf("halt took %v", time.Since(started))
		}
		if res["ok"] != false {
			t.Fatalf("interrupted run = %v", res)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("run did not halt on interrupt")
	}
	if snap := app.lease.snapshot("c1"); snap != nil {
		t.Fatalf("lease survived interrupt: %+v", snap)
	}
	if cur := app.podlink().cursorSnapshot(); cur != nil {
		t.Fatalf("cursor survived interrupt: %+v", cur)
	}
}

func TestPodLinkScreencastAckDropOld(t *testing.T) {
	var mu sync.Mutex
	n := 0
	capture := func() (map[string]any, error) {
		mu.Lock()
		defer mu.Unlock()
		n++
		return map[string]any{"base64": fmt.Sprintf("frame-%d", n), "mime_type": "image/jpeg"}, nil
	}
	s := newPodScreencast(capture, 5*time.Millisecond, 25*time.Millisecond)
	s.start()
	defer s.stop()
	deadline := time.Now().Add(2 * time.Second)
	for {
		sum := s.summary()
		if sum.Frames >= 6 && sum.Dropped > 0 {
			if sum.Queued > 2 {
				t.Fatalf("queue grew past bound: %+v", sum)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("screencast never dropped old frames: %+v", sum)
		}
		time.Sleep(5 * time.Millisecond)
	}
	latest := s.latest()
	if latest == nil || latest.Seq < 6 {
		t.Fatalf("latest frame = %+v", latest)
	}
	s.ack(latest.Seq)
	if got := s.summary().AckedSeq; got != latest.Seq {
		t.Fatalf("acked_seq = %d, want %d", got, latest.Seq)
	}
	t.Logf("screencast summary after no-ack run: %+v", s.summary())
}

func TestPodLinkToolsRegisteredWithScopes(t *testing.T) {
	want := map[string]string{
		"pc_observe": scopeUI, "pc_run": scopeUI,
		"pc_screencast": scopeScreen, "pc_interrupt": scopeInput,
	}
	for name, cap := range want {
		spec, ok := toolActions[name]
		if !ok || spec.capability != cap {
			t.Fatalf("%s spec = %+v ok=%v, want capability %s", name, spec, ok, cap)
		}
	}
	readOnly := toolsForScope(scopeRead)
	for _, tool := range readOnly {
		if tool["name"] == "pc_run" || tool["name"] == "pc_observe" {
			t.Fatalf("read-only token can see %s", tool["name"])
		}
	}
}

func TestPodLinkRunInputNeedsInputScope(t *testing.T) {
	app, _ := podlinkTestApp(t, searchTree(""))
	caller := rpcCaller{ClientID: "ui-only", Scope: scopeUI}
	_, err := app.callBackend(context.Background(), "run", map[string]any{
		"steps": []any{map[string]any{"intent": "click", "target": map[string]any{"name": "Go"}}},
	}, caller)
	if err == nil || !strings.Contains(err.Error(), "pc:input") {
		t.Fatalf("ui-only run input err = %v, want pc:input refusal", err)
	}
}

func TestPodLinkObserveLockedPublishesEmptyResync(t *testing.T) {
	app, fake := podlinkTestApp(t, searchTree("3 results"))
	first := callPodlink(t, app, "observe", map[string]any{})
	if len(first["elements"].([]any)) == 0 {
		t.Fatal("first observe empty")
	}
	fake.info.Locked = true
	second := callPodlink(t, app, "observe", map[string]any{"since_seq": float64(1)})
	if second["type"] != "snapshot" || second["resync"] != true {
		t.Fatalf("locked observe = %v, want empty resync", second)
	}
	if els, _ := second["elements"].([]any); len(els) != 0 {
		t.Fatalf("locked observe leaked %d elements", len(els))
	}
}

func BenchmarkPodLinkDiff500Nodes(b *testing.B) {
	kids := make([]uiRawNode, 0, 499)
	for i := 0; i < 499; i++ {
		kids = append(kids, rawNode(fmt.Sprintf("Item %d", i), fmt.Sprintf("item%d", i),
			50007, [4]int{0, i * 10, 200, i*10 + 8}))
	}
	root := rawNode("List", "", 50032, [4]int{0, 0, 800, 600}, kids...)
	a := flattenPodSnapshot("t", "List", "app.exe", &root)
	kids[250].Name = "Item 250 changed"
	root2 := rawNode("List", "", 50032, [4]int{0, 0, 800, 600}, kids...)
	c := flattenPodSnapshot("t", "List", "app.exe", &root2)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		plane := newPodStatePlane()
		plane.observe(a, nil)
		one := int64(1)
		plane.observe(c, &one)
	}
}

func TestPodLinkRunReusesSnapshotUntilInput(t *testing.T) {
	// 10-step flow: tap/type/wait/read/tap/scroll/tap/type/wait/read
	// plus final observe. Without reuse that is 10 UIA tree walks;
	// wait/read snapshots are reused by the next step and the final
	// observe until an input dirties them: 6 walks.
	app, _ := podlinkTestApp(t, benchTree(50, ""))
	steps := []any{
		map[string]any{"intent": "tap", "target": map[string]any{"name": "Go"}},
		map[string]any{"intent": "type", "target": map[string]any{"name": "Search"}, "text": "query", "submit": true},
		map[string]any{"intent": "wait", "text": "results", "timeout_ms": float64(2000)},
		map[string]any{"intent": "read"},
		map[string]any{"intent": "tap", "target": map[string]any{"name": "Go"}},
		map[string]any{"intent": "scroll", "direction": "down"},
		map[string]any{"intent": "tap", "target": map[string]any{"name": "Go"}},
		map[string]any{"intent": "type", "target": map[string]any{"name": "Search"}, "text": "more", "submit": true},
		map[string]any{"intent": "wait", "text": "results", "timeout_ms": float64(2000)},
		map[string]any{"intent": "read"},
	}
	res := callPodlink(t, app, "run", map[string]any{"steps": steps})
	if res["ok"] != true {
		t.Fatalf("run = %v", res)
	}
	if calls := app.uiOps.(*fakeUIOps).calls; calls != 6 {
		t.Fatalf("UIA tree walks = %d, want 6 (10 without snapshot reuse)", calls)
	}
}

func TestPodLinkScreencastAckPipelinesNextCapture(t *testing.T) {
	capture := func() (map[string]any, error) { return map[string]any{"data": "jpeg"}, nil }
	// Interval far in the future: only the ack can produce frame 2.
	s := newPodScreencast(capture, 10*time.Second, time.Second)
	s.start()
	defer s.stop()
	deadline := time.Now().Add(2 * time.Second)
	for s.latest() == nil && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if s.latest() == nil {
		t.Fatal("no first frame")
	}
	// Simulate a slow consumer returning after the fps gate.
	s.mu.Lock()
	s.lastCapture = time.Now().Add(-6 * time.Second)
	s.mu.Unlock()
	s.ack(1)
	deadline = time.Now().Add(2 * time.Second)
	for (s.latest() == nil || s.latest().Seq < 2) && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if s.latest() == nil || s.latest().Seq < 2 {
		t.Fatal("ack did not pipeline the next capture")
	}
}
