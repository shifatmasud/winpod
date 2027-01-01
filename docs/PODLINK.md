# PodLink — WinPod realtime adapter

WinPod slice of the shared pod protocol (BrowserPod `browser_*`,
DroidPod state/control/presence): live frames for human eyes, semantic
tree diffs for agent eyes, one local script runner, one lease, one
cursor. Legacy `pc_*` tools are unchanged; PodLink tools are additive.
Core: `podlink.go` (unit-tested in `podlink_test.go` against a fake
UIA desktop — no real Windows device was available for this slice, so
on-device feel/DPI validation is still owed).

## Four planes, never mixed

| Plane | Tool | Semantics |
|---|---|---|
| Video | `pc_screencast` `start\|stop\|frame\|ack\|status` | Latest-JPEG frames from the existing GDI capture. Bounded queue (2), drop-old, latest-wins. Capture backs off while the newest frame is unacked (`frame` acks what it hands out; `ack_seq` acks explicitly) and drops it after a 1s ack timeout instead of queueing stale frames behind RPC. `frame` waits on a condition for a frame newer than `since_seq` and returns the newest JPEG only, with `seq`/`age_ms`/`dropped`. fps default 5, max 15. |
| State | `pc_observe` | UIA semantic tree, flat nodes with semantic keys (automation id, else type+class+name+occurrence — never the snapshot path). First call = snapshot with `seq`; pass `since_seq` back for a diff (`added`/`removed`/`changed`, renames paired via `new_key`). Stale `since_seq`, a window change or an oversized diff (>120 nodes) = resync snapshot. Password names redacted at source; a locked, sensitive or console screen publishes an empty resync so retained text is cleared. |
| Control | `pc_run` | One local script of semantic intents under the screen lease: `tap`/`type`/`key`/`scroll`/`open_app`/`open_url`/`wait`/`assert`/`read`. Target = `{name}`/`{automation_id}`/`{control_type}`/`{ref}` (uniqueness enforced) or `{x,y}` documented fallback. Waits are condition-based on fresh snapshots — no settle sleeps anywhere in the runner (legacy tools keep their settle for compatibility). Divergence (missing/ambiguous/disabled target, wait timeout, lease loss) stops the script and returns `failed_step` + `error_code` + `outcome` + the final observe diff — never blind-retries. Typed text never echoed (length only). |
| Presence | `pc_interrupt` + lease/cursor in observe/run/status | The existing screen lease stays the authority (single driver, heartbeat via in-flight hold + idle TTL); the cursor (position + intent) mirrors the agent overlay during `pc_run`. Interrupt bypasses the lease so it lands mid-script: it revokes the lease, halts the script before its next input, stops screencast and hides the overlay. Owner Pause and client revoke do the same. |

## Example: one model turn for a whole flow

```jsonc
// pc_observe {}                       -> {type:"snapshot", seq:1, elements:[...]}
// pc_run {since_seq:1, steps:[
//   {"intent":"type","target":{"name":"Search"},"text":"cats","submit":true},
//   {"intent":"wait","text":"results","timeout_ms":5000},
//   {"intent":"read"}]}
//   -> {ok:true, results:[...], observe:{type:"diff", seq:2, base_seq:1, ...}}
// pc_observe {since_seq:2}            -> next diff only
```

## Scopes

`pc_observe`/`pc_run` need `pc:ui` (they read the tree); `pc_run` input
steps additionally need `pc:input`, checked before anything is sent.
`pc_screencast` needs `pc:screen` (so `pc:read` covers it, like
`pc_screenshot`). `pc_interrupt` needs `pc:input`. `pc:control` covers
all of them.

## Latency (measured 2027-01-01, `go test -bench PodLink`)

Pure pod-side compute is noise: 500-node flatten+diff ~1.3ms,
screencast queue/ack bookkeeping <1us, 10-step script against fakes
~1.2-2.7ms. The real pauses are UIA tree walks (one per tap/type/
wait/read/final-observe) and the 30ms cursor settle per click/scroll.
Now pipelined: a wait/read snapshot is reused by the next step and
the final observe until an input dirties it (40ms cap; 50ms wait
polls always re-walk) — the benchmark 10-step flow drops from 10
tree walks to 6 — and a screencast ack pipelines the next capture
immediately (max 2x requested fps) instead of waiting for the next
ticker phase (avg 100ms dead time at the default 5fps after a slow
pull). At a 20ms tree walk the 10-step flow is ~290ms -> ~210ms;
at 50ms, ~590ms -> ~390ms. One model turn covers the flow;
step-by-step driving pays a model turn per step instead.

## Limits, named

- Frames are latest-JPEG over the existing MCP RPC, not a WebRTC track
  yet; the ack/drop-old discipline is the part that must not change
  when a streaming transport lands. GDI capture has no repaint push
  (unlike CDP screencast), so a static screen still costs captures at
  the requested fps — hence the low default and 15fps cap.
- Condition waits re-walk the UIA tree on a 50ms cadence (UIA has no
  push event wired yet); each walk is the same bounded walk
  `pc_ui_tree` uses, and halt/pause/context wake the wait immediately.
- Input still goes through coordinates derived from UIA bounds; there
  is no UIA invoke/pattern action yet.
