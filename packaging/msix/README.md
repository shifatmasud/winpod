# WinPod on the Microsoft Store (MSIX) — plan

## Why

SignPath Foundation declined WinPod's free code-signing application on
2026-12-27 (not enough public trust/visibility signals yet; reapply after
broader recognition). The SOTA free alternative is the Microsoft Store:

- Individual developer registration is **free** (the old $19 fee was dropped
  in 2025; register at https://storedeveloper.microsoft.com).
- Microsoft **re-signs MSIX packages** after certification — no purchased
  certificate, no SmartScreen warning, no unknown-publisher prompt.
- Updates, hosting and discovery are handled by the Store.
- Source: Microsoft Learn, "Code signing options for Windows app developers"
  (https://learn.microsoft.com/en-us/windows/apps/package-and-deploy/code-signing-options)
  and "Publish your first Windows app"
  (https://learn.microsoft.com/en-us/windows/apps/package-and-deploy/publish-first-app).

Paid routes stay parked under the free-only rule: Azure Artifact Signing
(~$9.99/mo, individuals only in USA/Canada), Certum Open Source (~€49/yr),
OV certificates ($150–300/yr). GitHub-release exes stay unsigned with
published SHA-256 hashes until SignPath reapplication or Store listing.

## Steps

1. **Shifat (identity step, ~10 min):** register the free individual
   developer account at https://storedeveloper.microsoft.com with his
   Microsoft account; verify identity (government ID + selfie). This is the
   one step only he can do.
2. Reserve the app name **WinPod** in Partner Center.
3. Copy the three identity values from Partner Center → WinPod → Product
   management → Product identity into repo variables
   `WINPOD_MSIX_IDENTITY_NAME`, `WINPOD_MSIX_PUBLISHER`,
   `WINPOD_MSIX_PUBLISHER_DISPLAY` (public values, not secrets).
4. Run the `msix` workflow (manual dispatch, version input). It builds the
   exe for x64 + arm64, packs `.msix` per arch with `build-msix.ps1`, and
   uploads them as artifacts.
5. Submit in Partner Center: upload both `.msix` files, paste the listing
   copy from `LISTING.md`, add screenshots, and the restricted-capability
   justification below. Certification typically takes 1–3 business days.

## Restricted capability justification (paste in Partner Center)

> WinPod is an open-source (MIT) MCP server that lets the PC owner's own AI
> agent see and drive the owner's PC — screenshot, click, type, window and
> file tools — only after the owner pairs the agent with a 6-digit code and
> approves explicit permission scopes (read vs control) on a consent page.
> The owner can pause or revoke access at any time from the console. Full
> trust is required because the app runs in the owner's interactive session
> and uses Win32/UI Automation to observe and control the desktop the owner
> asked it to drive. It runs unelevated, needs no admin rights, shows a
> visible console window while active, and sends no data anywhere except the
> owner's own Tailscale tailnet. Source: https://github.com/shifatmasud/winpod

## Known MSIX adaptations (verify on a real PC before submitting)

- **Autostart:** the unpackaged `winpod install` scheduled task is replaced
  by the manifest `windows.startupTask` (disabled by default; user enables
  it in Settings → Apps → Startup). Inside MSIX, `winpod install` should
  point users there instead of registering a task.
- **Self-update:** Store builds must not self-update from GitHub releases;
  the Store delivers updates. Gate the updater off when packaged
  (detect package identity) before first submission.
- **State:** `%APPDATA%\WinPod` is virtualized per-package by MSIX and
  persists across Store updates; uninstall removes it. Pairing/Tailscale
  state therefore survives updates but not uninstall — document this.
- **Console window:** full-trust packaged console app; verify the console
  appears on Start-menu launch and via the `winpod.exe` execution alias on
  the ASUS Windows machine, plus pairing end-to-end, before submitting.

## Files

- `AppxManifest.xml.in` — manifest template (identity placeholders).
- `build-msix.ps1` — stage → makeappx pack → throwaway-cert sign.
- `Assets/` — Store tiles generated from the WinPod icon.
- `LISTING.md` — Store listing copy.
- `.github/workflows/msix.yml` — manual-dispatch packaging workflow.
