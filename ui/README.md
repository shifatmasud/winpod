# WinPod owner UI

Loopback-only single page for the WinPod Go binary: status, pause/resume,
pairing code, clients + scopes, recent activity, update/repair/rollback,
Sentry/Tailscale health, theme. Typed text is never shown.

## Design system — exact Shade-DS

`src/theme.ts`, `src/components/core/{Button,Toggle,SegmentedTab,Select,HoverPillRows}.tsx`,
`src/components/core/sub-components/{StateLayer,RippleLayer,SuccessLayer,AnimatedCheckIcon}.tsx`,
`theme-shim.ts`, `src/hooks/useHost.ts`, `src/touch-scrub.ts` and
`src/services/soundService.ts` are byte-identical copies from Starfall's
Shade-DS tree (Shade-DS by Shifat Masud, MIT — attribution preserved in each
file header). The folder shape matches Starfall's, so no import paths needed
adjusting. All colors/type/spacing/radius/motion come from `theme.ts` tokens;
no plain CSS borders (`npm run check` enforces it) — containers use the
custom diffused `getBorder1px` technique.

Icons: `@phosphor-icons/react`, 20 bold for section/settings icons, 18 in the
sidebar (regular, bold when active).

## API contract (Go side)

- Auth: page opened with `#t=<token>`; token moves to `sessionStorage`, hash
  is scrubbed, every call sends header `X-WinPod-UI: <token>`.
- `GET /api/status` → `{version, paused, mcp_url, pairing_code,
  pairing:{failures, locked_for_ms}, clients:[{client_id, client_name,
  created_at, scopes:[]}], client_count, token_count, registered_count,
  tailscale:{online, backend_state, key_expired}|null,
  last_actions:[{tool, summary, outcome, took_ms, ts}],
  update:{state, current, latest, message}|null,
  sentry:{configured, state, message}}`
- `POST /api/pause {paused}` · `POST /api/revoke {client_id}` ·
  `POST /api/revoke-all` · `POST /api/rotate` · `POST /api/unlock` ·
  `POST /api/update {action: "check"|"update"|"repair"|"rollback"}`
- A `501` from `/api/update` is shown honestly ("not built into this WinPod
  yet — nothing was changed"), never as success.

## Develop / build

```sh
npm install
npm run dev        # http://127.0.0.1:5174/?mock=1  (rich mock data)
npm run check      # token lint: no plain CSS borders
npm run build      # tsc + vite → dist/ (embed this in the Go binary)
```

Mock mode: `?mock=1` (mutations mutate the in-memory copy only).
Theme override for screenshots: `?theme=light|dark|system`.

## Zero-install embedding

`dist/` is plain static assets (relative `./assets/...` paths) meant for
`go:embed` in the single WinPod exe — no Node/Electron/installer at runtime,
served locally by the exe itself. `dist/` is committed/kept so building the
exe never needs Node; rebuild it only after UI changes. Phone gets the full
React Shade-DS UI (same Button/StateLayer/Toggle/SegmentedTab/Select/
HoverPillRows + touch scrub) — responsive layout only, never a downgraded
mobile variant or native controls.
