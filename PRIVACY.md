# WinPod Privacy Policy

Effective: 1 January 2027

WinPod is an open-source MCP server that runs on your own Windows PC and
lets an AI agent you pair see and drive that PC. This policy describes what
the WinPod application itself does with data. It does not cover services
you separately choose to connect — your Tailscale account, the AI agent or
MCP client you pair, an optional webhook endpoint, or an optional Sentry
project — which have their own privacy policies.

## The short version

- WinPod has no advertising, no analytics, and no telemetry. The developer
  does not operate a WinPod cloud service that receives your PC's data.
- Data from your PC goes only to destinations you set up: the agent/MCP
  client you pair and approve, your own Tailscale tailnet, and — only if
  you configure them — your webhook endpoint and your Sentry project.
- Pairing state and settings are stored locally on your PC. You can pause
  WinPod, revoke a paired client, or delete its state folder at any time.

## Data a paired agent can access

WinPod only serves an agent after you approve pairing with the 6-digit
code shown in the WinPod console on your PC, and only within the
permission scopes you grant. Depending on those scopes, a paired agent can
request, and WinPod will return to that agent:

- Screenshots of the primary display, window lists and titles, and UI
  Automation trees (control names, automation ids, bounds and state),
  which can include on-screen or background content.
- PC status and system information, such as hostname, Windows version,
  screen size, lock state, cursor position, foreground window, CPU,
  memory, uptime, drive free space, network interfaces, monitor topology,
  and running-process information.
- Clipboard text, when the clipboard scope is granted.
- Files and folders you or the agent select: `pc_file_upload` writes a
  file or zipped folder sent by the agent to your PC, and
  `pc_file_download` sends a file or folder from your PC back to the
  agent (inline base64, or to/from a local path in local modes). The
  streaming `/files` endpoint and `winpod upload` / `winpod download`
  transfer files the same way, authenticated with a paired token.
- The results of control actions the agent performs, such as clicks,
  typing, scrolling, opening apps or URLs, and file operations.

What that agent or its provider does with data it receives is governed by
that provider's own policies, not this one. Grant only the scopes a task
needs, and revoke or pause access when it is done.

## Network connections WinPod makes

- **Your Tailscale tailnet.** WinPod embeds Tailscale (`tsnet`) and, by
  default, serves its MCP endpoint over Tailscale Funnel so your paired
  agent can reach it. You sign in to your own Tailscale account; Tailscale
  handles the connection under its own privacy policy. In tailnet-only
  mode (`TS_MODE=tailnet`) the endpoint is served only inside your
  tailnet. In local stdio mode, WinPod talks only to the local MCP client
  that launched it.
- **Updates from GitHub.** When you run `winpod update` or use the owner
  UI's update check/apply actions, WinPod downloads the signed release
  manifest and, for an update, the release binary from this project's
  GitHub Releases. No screenshots, files, clipboard content, or other PC
  content are sent with those requests; GitHub sees the request itself
  (for example your IP address) as with any download, under GitHub's
  privacy statement.
- **Optional webhook (off until you save a URL).** If you configure a
  notification webhook in Settings, WinPod sends each mutating agent
  action to your endpoint as signed JSON containing only the event type,
  tool name, outcome, foreground app process name, and timestamp. Typed
  text, window titles, file paths, and clipboard content are not included.
  Pausing WinPod stops agent-action events.
- **Optional error reporting (off by default).** Sentry reporting is
  disabled unless you set the `WINPOD_SENTRY_DSN` environment variable to
  a Sentry DSN. If you do, tool errors and panics are reported to that
  Sentry project with only an allowlisted tool name, the error type (not
  its message), the WinPod release version, OS/architecture, and a
  duration bucket. Error messages, arguments, typed text, results,
  screenshots, window titles, file paths, clipboard/file contents, and
  tokens are never sent.

WinPod does not sell personal data, and it contains no advertising or
analytics SDKs.

## Data stored on your PC

Everything WinPod persists lives in `%APPDATA%\WinPod` (override with
`WINPOD_STATE_DIR`):

- Tailscale node state for your tailnet.
- `mcp-state.json`: paired clients (client id, name, redirect URIs, grant
  and scope information), access/refresh tokens stored only as hashes,
  wrong-pairing-code lockout state, and your owner settings (including a
  webhook URL and signing secret if you saved them; the secret is never
  shown back in the UI).
- Paused state, so a paused WinPod stays paused across restarts.

A short recent-activity list (the last 5 mutating actions: tool, a brief
summary such as coordinates, character count, or file path, outcome,
duration, and timestamp — never typed text itself) is kept in memory only
for the owner UI and `pc_status`, and is gone when WinPod exits. Console
logs go to the WinPod console/stderr on your PC; WinPod does not upload
them.

## Your controls

- **Pause** from the console or owner UI refuses new agent requests and
  authorizations until you resume.
- **Revoke** a paired client (or all clients) to end its access.
- **Delete** the `%APPDATA%\WinPod` state folder to forget the tailnet
  node, all pairings, and saved settings.
- Turn the webhook off by clearing its URL in Settings, and turn error
  reporting off by unsetting `WINPOD_SENTRY_DSN`.

## Changes and contact

If WinPod's data practices change, this file will be updated in the
repository. Questions or concerns: open an issue at
<https://github.com/shifatmasud/winpod/issues>. For security reports, use
GitHub's private vulnerability reporting on this repository (see
[SECURITY.md](SECURITY.md)) instead of a public issue.
