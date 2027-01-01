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
| Control | `pc_run` | One local script of semantic intents under the screen lease: `tap`/`type`/`key`/`scroll`/`open_app`/`open_url`/`wait`/`assert`/`prep`/`read`. `prep` is speculative and reversible only: resolve + probe a target's pattern, deliver nothing. Target = `{name}`/`{automation_id}`/`{control_type}`/`{ref}` (uniqueness enforced) or `{x,y}` documented fallback. Tap/click is semantic first: the node is re-found in the live tree and acted on through InvokePattern, then Toggle, then SelectionItem.Select (`via` in the step result names the path); coordinates are the fallback for pattern-less controls, right/double clicks and raw `{x,y}`. A failed pattern call is `unknown` and never blind-retried as a click; a vanished target is `target_gone`. Waits subscribe to UIA structure/property/focus events and wake on change — no settle sleeps, no polling cadence (2s missed-event safety recheck; named 250ms `fallback_poll` only when no event source exists; result carries `wait`/`checks`/`waited_ms`). Divergence stops the script and returns `failed_step` + `error_code` + `outcome` + the final observe diff. Typed text never echoed (length only). |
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

## Transport: direct first, relay fallback

Funnel is the rendezvous (discovery + pairing), not the data path.
The same authenticated handler serves, in client preference order:

1. **LAN direct** — plain HTTP bound to each private/link-local IPv4
   interface address on port 47615 (`WINPOD_DIRECT_PORT` moves it,
   `WINPOD_LAN_DIRECT=0` disables). Authenticated data-plane routes
   only (`/mcp`, `/files`, `/podlink/channel`, `/health`, discovery
   documents): OAuth, pairing and registration never cross plain
   HTTP, and the listener never binds a public interface. A bearer
   token on a hostile LAN can still be sniffed — that is the named
   cost of LAN speed; disable it on networks you do not trust.
2. **Tailnet direct** — the tsnet listener accepts tailnet peers
   directly on the same port as Funnel. `pc_status.transport`
   classifies each connection: a peer with a current direct endpoint
   is `direct/tailnet`; a peer reachable only via DERP or peer relay
   (truth from the Tailscale status poll) is `relay/derp`.
3. **Funnel relay** — public ingress (`relay/funnel`), always the
   fallback.

`pc_status.transport` reports `kind: direct|relay`, `via`, measured
`rtt_ms`, active connections by via, `direct_endpoints` (LAN first,
then the tailnet name) and `relay_endpoint`. Accepted sockets get
TCP keepalive (20s) + NoDelay and HTTP keep-alive stays on.
`GET /podlink/channel` (bearer-authenticated WebSocket) is the
persistent pipe a client holds open: `hello` names kind/via, the
server pings every 20s and pushes measured `rtt`, and the client may
send `{"type":"ping"}` / `{"type":"status"}`. It carries no screen
data and no input. `winpod bridge` probes `direct_endpoints` first
(800ms each), keeps one persistent connection pool, refreshes tokens
only via the relay endpoint, and falls back to relay for the next
call if the direct path dies — the failed call itself is never
blind-retried. `WINPOD_DIRECT=0` pins the bridge to the relay.

## Freshness, prep, wake

Tree diffs carry freshness: every observe message has
`captured_at_ms`, diffs add `base_captured_at_ms`/`base_age_ms`, and
a diff against a base older than 30s is refused in favour of a
`stale_snapshot` resync. `pc_status.podlink.tree` reports the last
snapshot's age and whether a diff against it is still fresh.
Speculative prep is reversible only: after an observe/run, one
read-only snapshot is pre-walked in the background while the lease
is held and seeds the next `pc_run` only inside 1s
(`prepared_snapshot_age_ms`); stale prep is dropped and counted in
`pc_status.podlink.prep`, never served as current. The `prep` intent
does the same per target inside a script. Wake discipline:
keep-awake follows the screen lease only (acquire/finish/clear apply
at once, expiry releases on a timer, pause/revoke/interrupt release
immediately); connection or channel warmth alone never keeps the PC
awake. `pc_status.keep_awake` reports it.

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
the final observe until an input dirties it (40ms cap; event waits
always re-walk) — the benchmark 10-step flow drops from 10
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
- Waits wake on UIA events, but a provider that raises no events is
  only caught by the 2s safety recheck; without an event source at
  all (non-Windows build, registration failure) the wait degrades to
  the named 250ms `fallback_poll`. Each check is the same bounded
  tree walk `pc_ui_tree` uses, and halt/pause/context wake the wait
  immediately.
- Semantic invoke covers Invoke/Toggle/SelectionItem. Controls with
  none of those patterns (canvas apps, custom-drawn UIs) still take
  the coordinate path with its 30ms cursor settle.
- LAN direct is plain HTTP (see Transport): authenticated routes
  only, private interfaces only, but a LAN sniffer can capture a
  bearer token. Tailnet direct and Funnel stay TLS/WireGuard.
- The UIA event handler and pattern calls are raw COM (vtable
  indexes counted from the SDK IDL order and cross-checked against
  the production tree walk); they are unit-tested at the seam and
  cross-compiled for Windows amd64/arm64, but real-device proof on
  the ASUS is still owed.
