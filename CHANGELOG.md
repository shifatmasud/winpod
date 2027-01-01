# Changelog

## Unreleased

- Speculative prep, reversible only: `pc_run` gains a `prep` intent
  (resolve a target + probe which UIA pattern a tap would use,
  delivers nothing, outcome stays `not_sent`) so a script can fail
  fast on every target before the first consequential step. After
  `pc_observe`/`pc_run`, one read-only snapshot is pre-walked in the
  background while the lease is held and seeds the next run only
  inside a 1s freshness bound (`prepared_snapshot_age_ms` in the
  result; stale prep is dropped and counted, never served).
- Wake discipline: keep-awake now follows the screen lease only —
  connection, pairing, channel warmth and recent activity no longer
  keep the PC awake. Lease acquire/finish/clear re-evaluate at once,
  expiry releases on a timer, pause/revoke/interrupt release
  immediately. `pc_status.keep_awake` reports the policy truth.
- Tree-diff freshness: observe/diff messages carry `captured_at_ms`
  (diffs also `base_captured_at_ms` + `base_age_ms`); a diff against
  a base older than 30s becomes a `stale_snapshot` resync instead.
  `pc_status.podlink.tree` reports snapshot age + `diff_fresh`, and
  `podlink.prep` reports speculative-prep use/drop counts.

## v0.4.0

- Direct persistent transport (docs/PODLINK.md "Transport"): the same
  authenticated handler now serves LAN-direct (private interfaces
  only, authenticated routes only, no OAuth/pairing over plain HTTP;
  `WINPOD_LAN_DIRECT=0` disables, `WINPOD_DIRECT_PORT` moves it),
  tailnet-direct and Funnel-relay, in that client preference order.
  `pc_status.transport` reports `direct|relay` + via
  (lan/tailnet/derp/funnel, DERP truth from the Tailscale status
  poll) + measured RTT + `direct_endpoints`. `/podlink/channel` is a
  persistent bearer-authenticated WebSocket with 20s ping keepalive
  and pong-measured RTT; accepted sockets get TCP keepalive/NoDelay.
  `winpod bridge` probes direct endpoints first, keeps one persistent
  connection pool, refreshes tokens only via the relay endpoint, and
  falls back to relay for the next call if the direct path dies
  (never blind-retries the failed call).
- Event-driven UIA waits: `pc_run` wait/assert and `pc_wait` subscribe
  to UIA structure/property/focus events and wake on change; the old
  50ms settle polling is gone (2s missed-event safety recheck only,
  named 250ms `fallback_poll` when no event source exists). Results
  report `wait`, `checks` and `waited_ms`.
- Semantic-first taps: `pc_run` tap/click re-finds the node and acts
  through InvokePattern, then Toggle, then SelectionItem.Select;
  coordinates are the named fallback (`via` in the step result). A
  failed pattern call is `unknown`, never blind-retried as a click;
  a vanished target is `target_gone`, not a click into its place.

- PodLink latency pipelining (docs/PODLINK.md): wait/read snapshots
  are reused by the next `pc_run` step and the final observe until an
  input dirties them (10-step flow: 10 UIA tree walks -> 6), and a
  screencast ack pipelines the next capture instead of waiting for
  the next ticker phase. Benchmarks in `podlink_bench_test.go`.

- PodLink realtime (docs/PODLINK.md): additive `pc_observe` (UIA
  semantic tree snapshot + seq diffs with resync), `pc_run` (one local
  script of semantic intents under the screen lease, condition waits,
  no settle sleeps, divergence stops with context), `pc_screencast`
  (latest-JPEG frames, ack/drop-old, bounded queue) and
  `pc_interrupt` (revoke lease, halt a running script, stop
  screencast, hide cursor). Owner Pause and client revoke halt
  realtime work the same way. Legacy tools unchanged.
- Update button fixes: check is always a fresh no-cache manifest fetch
  and re-checks when the owner returns to the UI tab; a failed check
  no longer counts as checked, so resume retries it. Errors show the
  real message (not the `update_failed` code) and always refresh
  status. An "Update to vX" button appears when an update is
  available, actions are busy-guarded against double-clicks, and an
  interrupted download resumes with a Range request instead of
  restarting from zero (whole-file checksum still verified).

- Owner UI is reachable and honest: tray **Open WinPod UI** + console `ui`
  start the loopback PodShell UI (previously dead code); every toggle
  (sensitive-app guard, control indicator, keep-awake, network/hostname,
  update checks, notification webhook) is persisted and backend-enforced
  instead of local UI state; update buttons run the signed update loop.
  Sentry UI status now reads `WINPOD_SENTRY_DSN` (the reporter's var),
  stays off by default, and tool tags are allowlisted.

- Added the `/files` streaming endpoint plus `winpod upload` and
  `winpod download` for moving single files without the 64 MiB base64
  round-trip: PUT streams the request body atomically to the destination
  (8 GiB cap, SHA-256 in the response), GET streams the file back with
  Range support. Either the `pc:files` bearer token or a one-shot,
  method+path-bound `?ticket=` URL minted by the new
  `pc_file_transfer_url` tool authorizes the transfer.

- Added `winpod pair` and `winpod bridge` (issue #1): pair runs the OAuth
  device flow from the client machine and stores the tokens in a per-user
  pairing file; bridge is a stdio-to-Streamable-HTTP proxy so clients that
  only launch local stdio servers (Claude Desktop MCPB, Smithery,
  registries) can reach the remote agent. The bridge refreshes expired
  access tokens through the stored refresh token, relays the server's
  JSON-RPC errors verbatim, and reports transport failures as JSON-RPC
  errors instead of hanging. A `--token`/`WINPOD_TOKEN` override serves
  clients that manage their own credentials.

- Fixed a scope-widening hole in the browser authorization flow: a request
  naming only unknown scopes was silently normalized to full access, so a
  client that believed it had narrowed its grant held the widest one. Such
  requests are now rejected like the device flow already rejects them.
  Mixed requests keep dropping unknown values (the grant never exceeds a
  named scope) and a missing scope keeps its legacy behavior.

- Added `pc_process_list`: process inventory with pid/parent, exe path,
  memory, thread count and per-process window correlation, filtered by
  name/pid/window presence. Requires the new `pc:processes` scope.
- Added `pc_ui_tree` and `pc_ui_find`: read-only UI Automation tree
  access with names, automation ids, control types, exact screen-pixel
  bounds and control state, bounded in depth and node count. Implemented
  as raw COM vtable calls so the no-cgo single-binary build is unchanged.
  Uses a new `pc:ui` scope because the tree can expose content that is
  scrolled out of view.
- Added fine-grained capability scopes (`pc:screen`, `pc:input`,
  `pc:windows`, `pc:files`, `pc:clipboard`, `pc:processes`, `pc:system`) so
  clients can request only the tool families they need. Enforcement is
  server-side at dispatch time, the consent page describes each grant in
  plain words, and the legacy scopes keep their meaning: `pc:read` remains
  exactly screen reading, `pc:control` remains the full-control umbrella
  covering everything added later.
- Add explicit window-manipulation tools: `pc_window_maximize`,
  `pc_window_minimize`, `pc_window_move`, `pc_window_resize`,
  `pc_window_close`, and `pc_window_terminate`.
- Add explicit window-manipulation tools: `pc_window_focus`,
  `pc_window_maximize`, `pc_window_minimize`, `pc_window_move`,
  `pc_window_resize`, `pc_window_close`, and `pc_window_terminate`.
- `pc_list_windows` and foreground-window summaries now expose a hexadecimal
  window handle plus maximized state. Window tools prefer exact handles and
  reject ambiguous PID/title matches with candidates.
- Normal close is a cooperative `WM_CLOSE`; forceful termination is separate,
  requires `confirm:true`, is explicitly process-wide, and refuses
  WinPod itself or critical Windows processes.
- Window focus and placement results include before/after state and
  verification so fixed-size, foreground-locked, or uncooperative applications
  are visible instead of silently assumed successful.
- Added remote filesystem tools under the new `pc:files` capability scope: directory listing,
  copy/move/rename/delete, and file/folder upload/download. Folder transfer
  uses zip+base64 archives; destructive deletes require explicit confirmation
  and recursive opt-in, and core filesystem paths are protected.
- Uploads can alternatively read from `source_path`/`source_archive_path`
  and downloads can write to `destination_path` on the PC, so transfers
  involving content already local to the machine avoid base64 round-trips
  through the MCP channel.
- Added clipboard tools behind the `pc:clipboard` capability: `pc_clipboard_get` reads clipboard
  text with length/SHA-256 metadata, format listing and the clipboard
  sequence number; `pc_clipboard_set` replaces the clipboard with Unicode
  text, making long or complex input a set-plus-paste workflow instead of
  keystroke typing.
- Added `pc_system_info` behind the reserved `pc:system` capability: Windows name/build/display_version,
  CPU model and core count, memory total/available/in-use, uptime,
  per-fixed-drive free space, network interfaces, and monitor topology
  (bounds, work area, DPI scale) with a note on how displays map to the
  input coordinate space.

## v0.1.0 — 2026-12-13

First public release.

- Single `winpod.exe` (no install, no admin) embedding Tailscale Funnel.
- MCP (Streamable HTTP) server with OAuth device-flow pairing; 6-digit
  console pairing code, rotating every run and after each pairing.
- Tools: `pc_status`, `pc_screenshot`, `pc_list_windows`, `pc_wait`,
  `pc_click`, `pc_type`, `pc_key`, `pc_scroll`, `pc_open_app`,
  `pc_open_url`.
- `pc:read` / `pc:control` scopes enforced server-side.
- Console excluded from screen capture (`WDA_EXCLUDEFROMCAPTURE`) so the
  pairing code cannot leak via screenshot — fix for an issue caught in
  review by HyunSeob (DroidPod maintainer).
- Verified live on an ASUS E410, Windows 10 Home (build 19045).
