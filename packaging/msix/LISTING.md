# Microsoft Store listing copy — WinPod

**Name:** WinPod
**Category:** Developer tools
**Short description (≤1000 chars):**
Your AI agent can now control your Windows PC. WinPod is an MCP server that
lets an agent you pair see and drive your own spare Windows PC — screenshot,
click, type, scroll, open apps, arrange windows — with a pairing code,
explicit permission scopes, and pause/revoke always in your hands.

**Description:**
WinPod does for a PC what DroidPod does for an Android phone. It embeds
Tailscale, serves an MCP (Streamable HTTP) server, and gates every agent
behind OAuth 2.0 plus a 6-digit pairing code shown only in WinPod's console
on your PC.

You stay in control:
- Pairing code + consent page: no agent connects without your approval.
- Scopes: read-only (screenshot, windows, status) or control (click, type,
  files, clipboard) — grant only what the task needs.
- Pause kill switch and per-client revoke, any time, from the console.
- Runs unelevated in your session; no admin rights; visible console window
  while active. Locking the PC stops control.
- Open source (MIT): https://github.com/shifatmasud/winpod

Getting started: launch WinPod, sign in to your Tailscale account when the
console shows the link, then give the printed MCP URL to your agent and
approve pairing with the 6-digit code.

**Search terms:** MCP, AI agent, remote control, automation, Tailscale,
computer use, desktop agent

**Privacy:** WinPod stores pairing state locally on your PC (hashed tokens,
no usable secrets). It communicates over your own Tailscale tailnet.
Optional crash reporting is off unless you set an opt-in DSN; typed text,
clipboard and files are never sent. Privacy details in the repository
SECURITY.md.

**Support:** https://github.com/shifatmasud/winpod/issues
**Website:** https://winpod.starfall.page
