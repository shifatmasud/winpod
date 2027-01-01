import React, { useCallback, useEffect, useRef, useState } from "react";
import Button from "./components/core/Button";
import Toggle from "./components/core/Toggle";
import PodShell, { agentSetupPrompt, agentFirstPrompt, agentPromptHint } from "./PodShell";
import { AnimatePresence, MorphDiv, MorphExpand, MorphRow, MorphSection } from "./components/core/sub-components/Morph";
import podIconDark from './assets/pod-icon-dark.png';
import podIconLight from './assets/pod-icon-light.png';
import { applyShadeTokens, diffusedBorderColor, getBorder1px, getShadePalette, shadeFonts, shadeTokens, type ShadeResolvedTheme } from "./theme";
import { clearActivity, getStatus, revokeAll, revokeClient, rotatePairing, runUpdate, setPaused, testWebhook, unlockPairing, updateSettings, type ApiResult, type WinPodSettingsUpdate, type WinPodStatus } from "./api";

/* WinPod owner UI — exact DroidPod (perfect standard) PodShell geometry,
   copy and debug depth, with WinPod's real status/actions behind it.
   Setup is a full first screen (never a card above Home) until every
   check passes or the owner continues once Tailscale is live. */

export default function App() {
  const params = new URLSearchParams(window.location.search);
  const [mode, setMode] = useState<ShadeResolvedTheme>(() => {
    const q = params.get("theme");
    if (q === "light" || q === "dark") return q;
    try { return localStorage.getItem("winpod.themeMode") === "light" ? "light" : "dark"; } catch { return "dark"; }
  });
  const [page, setPage] = useState(params.get("page") === "settings" ? "settings" : "home");
  const [status, setStatus] = useState<WinPodStatus | null>(null);
  const [loadError, setLoadError] = useState<string | null>(null);
  const [notice, setNotice] = useState("");
  const [copied, setCopied] = useState("");
  // Text-field drafts; null means "show the saved backend value".
  // Every toggle below writes through /api/settings — no local-only state.
  const [hostnameDraft, setHostnameDraft] = useState<string | null>(null);
  const [webhookUrlDraft, setWebhookUrlDraft] = useState<string | null>(null);
  const [webhookSecret, setWebhookSecret] = useState("");
  const [webhookAppsDraft, setWebhookAppsDraft] = useState<string | null>(null);
  const [setupDone, setSetupDone] = useState(() => { try { return localStorage.getItem("winpod.setupDone") === "1"; } catch { return false; } });
  // Progressive disclosure: manual pairing + PC/debug/reset detail
  // start collapsed; summaries stay visible, one primary leads.
  const [manualSetupOpen, setManualSetupOpen] = useState(false);
  const [pcOpen, setPcOpen] = useState(false);
  const [debugOpen, setDebugOpen] = useState(false);
  const timer = useRef<ReturnType<typeof setTimeout> | null>(null);
  const updateCheckedAt = useRef(0);
  const [updateBusy, setUpdateBusy] = useState(false);

  const flash = useCallback((text: string) => {
    setNotice(text);
    if (timer.current) clearTimeout(timer.current);
    timer.current = setTimeout(() => setNotice(""), 6000);
  }, []);
  const refresh = useCallback(async () => {
    const res = await getStatus();
    if (res.ok && res.data) { setStatus(res.data); setLoadError(null); }
    else setLoadError(res.error ?? "WinPod didn't answer.");
    return res;
  }, []);
  useEffect(() => {
    void refresh();
    const id = setInterval(() => { if (document.visibilityState === "visible") void refresh(); }, 5000);
    return () => clearInterval(id);
  }, [refresh]);
  useEffect(() => {
    applyShadeTokens(document.documentElement, mode);
    try { localStorage.setItem("winpod.themeMode", mode); } catch { /* ignore */ }
  }, [mode]);
  // Automatic update checks (Debug console toggle): a fresh check on
  // open and again when the owner returns to this tab (resume), never
  // a surprise install. A failed check is shown in status.update and
  // does not count as checked, so the next resume retries it.
  const updateChecks = status?.settings.update_checks ?? true;
  const autoPermission = status?.settings.auto_permission ?? false;
  const checkForUpdate = useCallback(async (force: boolean) => {
    if (!force && Date.now() - updateCheckedAt.current < 60000) return;
    updateCheckedAt.current = Date.now();
    const res = await runUpdate("check");
    if (!res.ok) updateCheckedAt.current = 0;
    await refresh();
  }, [refresh]);
  useEffect(() => {
    if (updateChecks) void checkForUpdate(false);
  }, [updateChecks, checkForUpdate]);
  useEffect(() => {
    if (!updateChecks) return;
    const onResume = () => { if (document.visibilityState === "visible") void checkForUpdate(false); };
    document.addEventListener("visibilitychange", onResume);
    window.addEventListener("focus", onResume);
    return () => { document.removeEventListener("visibilitychange", onResume); window.removeEventListener("focus", onResume); };
  }, [updateChecks, checkForUpdate]);

  const act = async (run: () => Promise<ApiResult>, okText: string) => {
    const res = await run();
    // Always refresh: a failed action still changed server status
    // (e.g. update state/message), and hiding it swallows the reason.
    await refresh();
    if (res.ok) flash(okText);
    else if (res.status === 501) flash("Not built into this WinPod yet — nothing was changed.");
    else flash(res.error ?? "That didn't work. Nothing was changed.");
  };
  const runUpdateAction = async (action: "check" | "update" | "repair" | "rollback") => {
    if (updateBusy) return;
    setUpdateBusy(true);
    try {
      const res = await runUpdate(action);
      updateCheckedAt.current = res.ok ? Date.now() : 0;
      await refresh();
      const result = (res.data as { result?: { message?: string } } | null)?.result;
      if (result?.message) flash(result.message);
      else if (!res.ok) flash(res.error ?? "Update didn't work. Nothing was changed.");
    } finally { setUpdateBusy(false); }
  };
  const settings = status?.settings;
  const network = settings?.network_mode ?? "funnel";
  const hostname = hostnameDraft ?? settings?.hostname ?? "winpod";
  const webhookUrl = webhookUrlDraft ?? settings?.webhook_url ?? "";
  const webhookApps = webhookAppsDraft ?? settings?.webhook_apps ?? "";
  const saveSettings = (update: WinPodSettingsUpdate, okText: string) =>
    void act(() => updateSettings(update), okText);
  const copy = async (key: string, text: string) => {
    try { await navigator.clipboard.writeText(text); setCopied(key); setTimeout(() => setCopied(""), 2000); }
    catch { flash("Couldn't copy. Select it and copy by hand."); }
  };
  const paused = status?.paused ?? false;
  const locked = (status?.pairing.locked_for_ms ?? 0) > 0;
  const tailscaleOnline = !!status?.tailscale?.online;
  const p = getShadePalette(mode);
  const S = shadeTokens.Space, R = shadeTokens.Radius, T = shadeTokens.Type.Readable;
  const sectionCard: React.CSSProperties = { background: p.Base.Surface[2], borderRadius: R.XL, padding: S.XL, boxSizing: 'border-box', minWidth: 0, ...getBorder1px(diffusedBorderColor(p.Base.Content[1])) };
  const sectionTitle: React.CSSProperties = { margin: 0, color: p.Base.Content[1], fontFamily: shadeFonts.Readable, fontSize: T.Title.M.fontSize, fontWeight: T.Title.M.fontWeight, lineHeight: T.Title.M.lineHeight };
  const sectionBody: React.CSSProperties = { color: p.Base.Content[2], fontFamily: shadeFonts.Readable, fontSize: T.Body.M.fontSize, lineHeight: T.Body.M.lineHeight, margin: `${S.XS}px 0 ${S.L}px` };
  // DroidPod parity (perfect standard): paired actions / split rows
  // hug at S — tighter than unrelated header controls (M), so the
  // group reads as one unit (proximity ladder, within-group XS/S).
  const actionRow: React.CSSProperties = { display: 'flex', gap: S.S, flexWrap: 'wrap' };
  const splitRow: React.CSSProperties = { display: 'flex', justifyContent: 'space-between', alignItems: 'center', gap: S.S, padding: `${S.S}px 0` };
  const rowLabel: React.CSSProperties = { color: p.Base.Content[1], fontFamily: shadeFonts.Readable, fontSize: T.Body.M.fontSize, lineHeight: T.Body.M.lineHeight };
  const disclosureToggle = (open: boolean, setOpen: (v: boolean) => void) => (
    <Button variant="tertiary" size="S" label={open ? "Hide" : "Show"} aria-expanded={open} onClick={() => setOpen(!open)}
      style={{ height: 'auto', padding: `${S.S}px ${S.L}px`, margin: `-${S.S}px -${S.L}px`, color: p.Focus.Content[1], fontFamily: shadeFonts.Readable, fontSize: T.Label.L.fontSize, fontWeight: T.Label.L.fontWeight, lineHeight: T.Label.L.lineHeight, whiteSpace: 'nowrap' }} />
  );
  const sectionHeader = (text: string, open: boolean, setOpen: (v: boolean) => void) => (
    <MorphDiv style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: S.L }}>
      <h2 style={sectionTitle}>{text}</h2>
      {disclosureToggle(open, setOpen)}
    </MorphDiv>
  );
  const mcpUrl = status?.mcp_url ?? "—";
  const pairingCode = status ? status.pairing_code.replace(/(\d{3})(\d{3})/, "$1 $2") : "··· ···";
  const lastOutcome = status?.last_actions?.[status.last_actions.length - 1]?.outcome;
  const diagnostics = [
    `WinPod ${status?.version ?? "—"} · Windows`,
    `UTC · ${new Date().toISOString().replace("T", " ").slice(0, 19)}`,
    `Local · ${settings?.effective_network_mode === "tailnet" ? "Tailnet Only" : "Public Funnel"} · Paused ${paused ? "Yes" : "No"} · Service ${status ? "Yes" : "No"}`,
    `Tailscale · online ${tailscaleOnline ? "Yes" : "No"} · ${status?.tailscale?.backend_state ?? "unknown"}`,
    `Clients ${status?.clients.length ?? 0} · Sentry ${status?.sentry.state ?? "off"} · update ${status?.update?.state ?? "unknown"}`,
  ].join("\n");

  const scopeLabel = (scopes: string[]) => {
    if (!scopes.length) return "No scopes recorded";
    if (scopes.includes("pc:control")) return "Read + write (full access)";
    const names: Record<string,string> = { "pc:read":"Read only", "pc:screen":"Screen", "pc:input":"Input", "pc:windows":"Windows", "pc:files":"Files", "pc:clipboard":"Clipboard", "pc:processes":"Processes", "pc:system":"System", "pc:ui":"UI tree" };
    return scopes.map(x => names[x] ?? x).join(" · ");
  };
  const copySetupPrompt = () => void copy("prompt", agentSetupPrompt({ device: "my Windows PC", pod: "WinPod", url: mcpUrl, guide: "https://raw.githubusercontent.com/shifatmasud/winpod/main/llms-install.md", tailnet: network === "tailnet", scopes: "pc:read pc:control", statusTool: "pc_status" }));
  const checks = [
    // No "Check again" buttons: status auto-refreshes every 5s, so a
    // re-check click would prove nothing the page doesn't already do.
    { label: "WinPod service", ok: !!status, detail: "Start WinPod on this PC. This page checks itself every few seconds." },
    { label: "Tailscale & Funnel", ok: tailscaleOnline, detail: "Start Tailscale so agents can reach this PC. Sign in if Tailscale asks. This page checks itself every few seconds.",
      subProgress: status && !tailscaleOnline ? `Tailscale: ${status.tailscale?.backend_state ?? "offline"}…` : undefined },
    { label: "Pair a client", ok: (status?.clients.length ?? 0) > 0, detail: "Copy the setup prompt into your agent. It will guide you to enter the pairing code on the browser consent page.",
      extra: <MorphDiv>
        <Button variant="primary" size="L" label={copied === "prompt" ? "Copied" : "Copy setup prompt"} onClick={copySetupPrompt} />
        <MorphDiv style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: S.L, marginTop: S.L }}>
          <span style={{ fontSize: T.Title.S.fontSize, fontWeight: T.Title.S.fontWeight, lineHeight: T.Title.S.lineHeight }}>Pair manually</span>
          {disclosureToggle(manualSetupOpen, setManualSetupOpen)}
        </MorphDiv>
        <MorphExpand open={!manualSetupOpen}><p style={{ margin: `${S.XS}px 0 0`, color: p.Base.Content[2], fontSize: T.Body.M.fontSize, lineHeight: T.Body.M.lineHeight }}>Pairing code and MCP URL, for connecting by hand.</p></MorphExpand>
        <MorphExpand open={manualSetupOpen}><MorphDiv style={{ marginTop: S.L }}>
          <MorphDiv style={{ fontFamily: shadeFonts.Readable, fontSize: S['3XL'], lineHeight: `${S['5XL']}px`, fontWeight: T.Title.M.fontWeight, letterSpacing: S.S, color: p.Base.Content[1] }}>{pairingCode}</MorphDiv>
          <MorphDiv style={{ fontFamily: shadeFonts.Data, fontSize: T.Body.M.fontSize, color: p.Base.Content[2], margin: `${S.M}px 0`, overflowWrap: 'anywhere' }}>{mcpUrl}</MorphDiv>
          <MorphDiv style={actionRow}>
            <Button variant="secondary" size="M" customFill={p.Base.Surface[1]} label={copied === "code" ? "Copied" : "Copy pairing code"} onClick={() => status && copy("code", status.pairing_code)} />
            <Button variant="secondary" size="M" customFill={p.Base.Surface[1]} label={copied === "url" ? "Copied" : "Copy MCP URL"} onClick={() => copy("url", mcpUrl)} />
          </MorphDiv>
        </MorphDiv></MorphExpand>
      </MorphDiv> },
  ];
  const doneCount = checks.filter(c => c.ok).length;
  const setup = !setupDone && doneCount < checks.length ? {
    intro: "Complete these steps once to turn this PC into a standalone MCP server.",
    canSkip: tailscaleOnline,
    skipLabel: "Continue to Home →",
    onContinue: () => { setSetupDone(true); try { localStorage.setItem("winpod.setupDone", "1"); } catch { /* ignore */ } flash("Continued to Home. Finish setup anytime in Settings → System checks."); },
  } : undefined;

  return <PodShell
    name="WinPod"
    icon={<img src={mode === 'dark' ? podIconDark : podIconLight} alt="" width={shadeTokens.Space.XL + shadeTokens.Space.XS} height={shadeTokens.Space.XL + shadeTokens.Space.XS} style={{ borderRadius: shadeTokens.Radius.M - shadeTokens.Space['2XS'] / 2, display: 'block' }} />}
    mode={mode} onToggleMode={() => setMode(mode === "dark" ? "light" : "dark")}
    page={page} onPage={setPage} paused={paused} offline={!!status && !tailscaleOnline} notice={notice || loadError || undefined}
    pauseBody={!status ? "Asking WinPod how it's doing…" : !tailscaleOnline ? "Tailscale is offline. Start Tailscale so agents can reach this PC." : paused
      ? "Remote access and webhooks are off until you resume."
      : "Remote access and webhooks are on. Agents can use this PC within granted scopes."}
    onPauseToggle={() => void act(() => setPaused(!paused), paused ? "Resumed. Agents can connect again." : "Paused. All agent calls are refused.")}
    pairingCode={pairingCode}
    pairingHelper={locked
      ? `Pairing is locked for about ${Math.max(1, Math.ceil((status?.pairing.locked_for_ms ?? 0) / 60000))} more min after wrong codes.`
      : "Enter this code on the browser consent page when connecting a new client."}
    codeCopied={copied === "code"}
    onCopyCode={() => status && copy("code", status.pairing_code)}
    newCodeLabel={locked ? "Unlock" : "New"}
    onNewCode={() => locked
      ? void act(unlockPairing, "Pairing is unlocked.")
      : void act(rotatePairing, "New pairing code ready.")}
    mcpUrl={mcpUrl} urlCopied={copied === "url"} onCopyUrl={() => copy("url", mcpUrl)}
    agentPrompt={{
      hint: agentPromptHint((status?.clients.length ?? 0) > 0, network === "tailnet"),
      label: (status?.clients.length ?? 0) > 0 ? "Copy first prompt" : "Copy setup prompt",
      copied: copied === "prompt",
      onCopy: () => (status?.clients.length ?? 0) > 0
        ? void copy("prompt", agentFirstPrompt({ device: "my Windows PC", pod: "WinPod", statusTool: "pc_status", demo: "Calculator" }))
        : copySetupPrompt(),
    }}
    clients={(status?.clients ?? []).map(c => ({ id: c.client_id, name: c.client_name || "Unnamed client", meta: `${scopeLabel(c.scopes ?? [])} · Paired ${new Date(c.created_at).toLocaleString()}` }))}
    onRevoke={c => void act(() => revokeClient(c.id), `${c.name} revoked.`)}
    onRevokeAll={() => void act(revokeAll, "All clients revoked.")}
    accessExtra={<MorphDiv><div style={{ fontSize: T.Title.S.fontSize, fontWeight: T.Title.S.fontWeight }}>Default access</div><p style={{ margin: `${S.XS}px 0 0`, color: p.Base.Content[2], fontSize: T.Body.M.fontSize, lineHeight: T.Body.M.lineHeight }}>Read + write (full access) by default, like DroidPod. Pick read-only on the consent page when pairing to narrow one agent.</p></MorphDiv>}
    guard={{ label: "Protect sensitive apps", body: "Blocks screenshots and input while banking, 2FA authenticators, password managers, or wallets are open.", on: settings?.guard_sensitive_apps ?? true, onToggle: () => saveSettings({ guard_sensitive_apps: !(settings?.guard_sensitive_apps ?? true) }, settings?.guard_sensitive_apps ? "Sensitive-app protection off." : "Sensitive-app protection on.") }}
    control={{ label: "Control indicator", body: "The tray icon fills while an agent is in control, so you can see it at a glance.", on: settings?.control_indicator ?? true, onToggle: () => saveSettings({ control_indicator: !(settings?.control_indicator ?? true) }, settings?.control_indicator ? "Control indicator off." : "Control indicator on.") }}
    screenshots={{ label: "Screenshots", body: "Nothing is captured until a screenshot is requested, and pausing or revoking access turns this off. Typed text is never recorded." }}
    network={{
      value: network,
      options: [{ id: "funnel", title: "Public Funnel" }, { id: "tailnet", title: "Tailnet Only" }],
      helper: "Public Funnel: for Claude, ChatGPT, Meta Muse · Tailnet Only: private to your Tailscale devices" + (settings?.restart_needed ? " · Saved change applies when WinPod restarts." : ""),
      onChange: id => saveSettings({ network_mode: id }, id === settings?.effective_network_mode ? (id === "funnel" ? "Public Funnel on." : "Tailnet Only on.") : "Saved. Restart WinPod to apply."),
      hostnameLabel: "Tailscale hostname", hostname, onHostname: setHostnameDraft, saveLabel: "Save", saveDisabled: hostnameDraft === null || hostname === settings?.hostname,
      onSaveHostname: () => { saveSettings({ hostname }, hostname === settings?.effective_hostname ? "Hostname saved." : `Hostname ${hostname} saved. Restart WinPod to apply.`); setHostnameDraft(null); },
    }}
    keepScreen={{ label: "Keep PC awake while controlling", body: "Keeps this PC awake while an agent is in control. Pause releases it immediately.", on: settings?.keep_awake ?? true, onToggle: () => saveSettings({ keep_awake: !(settings?.keep_awake ?? true) }, settings?.keep_awake ? "Keep awake off." : "Keep awake on.") }}
    webhook={{
      status: settings?.webhook_url ? "On" : "Off",
      body: "Pushes each agent action as JSON to a public or tailnet endpoint. Typed text is never included.",
      url: webhookUrl, secret: webhookSecret, apps: webhookApps,
      onUrl: setWebhookUrlDraft, onSecret: setWebhookSecret, onApps: setWebhookAppsDraft,
      appsPlaceholder: "chrome.exe, notepad.exe",
      appsHint: "Leave blank to send actions in every app. Names match the foreground app, like chrome.exe.",
      secretPlaceholder: settings?.webhook_has_secret ? "Saved — leave blank to keep it" : "Signs each delivery with HMAC-SHA256",
      onSave: () => { saveSettings({ webhook_url: webhookUrl, webhook_secret: webhookSecret, webhook_apps: webhookApps }, webhookUrl ? "Notification webhook saved." : "Notification webhook off."); setWebhookSecret(""); setWebhookUrlDraft(null); setWebhookAppsDraft(null); },
      onTest: () => void act(testWebhook, "Test notification sent."),
      note: settings?.webhook_url ? "On. Agent actions are pushed as they arrive. Pause stops them." : "Off. Add a URL and Save to push agent actions as they arrive.",
    }}
    checks={checks}
    setup={setup}
    debug={{
      diagnostics: status ? diagnostics : "Diagnostics unavailable until WinPod answers.",
      copied: copied === 'diag',
      onCopyDiagnostics: () => void copy('diag', diagnostics),
    }}
    settingsExtra={<>
      <MorphSection aria-label="PC" style={sectionCard}>
        {sectionHeader("PC", pcOpen, setPcOpen)}
        <p style={{ ...sectionBody, margin: `${S.XS}px 0 0` }}>Update and repair run on this PC.{status?.update?.message ? ` ${status.update.message}` : ""}</p>
        <MorphExpand open={pcOpen}><MorphDiv style={{ ...actionRow, marginTop: S.L }}>
          {status?.update?.state === "available" && (
            <Button variant="primary" size="M" disabled={updateBusy}
              label={updateBusy ? "Updating…" : `Update to ${status.update.latest}`}
              onClick={() => void runUpdateAction("update")} />
          )}
          <Button variant={status?.update?.state === "available" ? "secondary" : "primary"} size="M"
            customFill={status?.update?.state === "available" ? p.Base.Surface[1] : undefined}
            disabled={updateBusy} label={updateBusy ? "Working…" : "Check for update"}
            onClick={() => void runUpdateAction("check")} />
          <Button variant="secondary" size="M" customFill={p.Base.Surface[1]} disabled={updateBusy} label="Repair"
            onClick={() => void runUpdateAction("repair")} />
          <Button variant="secondary" size="M" customFill={p.Base.Surface[1]} disabled={updateBusy} label="Roll back"
            onClick={() => void runUpdateAction("rollback")} />
        </MorphDiv></MorphExpand>
      </MorphSection>
      <MorphSection aria-label="Debug console" style={sectionCard}>
        {sectionHeader("Debug console", debugOpen, setDebugOpen)}
        <p style={{ ...sectionBody, margin: `${S.XS}px 0 0` }}>{paused ? "Paused" : tailscaleOnline ? "Live" : "Offline"} · v{status?.version ?? "—"} · Service {status ? "running" : "stopped"} · Control {lastOutcome ?? "unknown"}</p>
        <MorphExpand open={debugOpen}><>
        <p style={{ ...sectionBody, marginTop: S.L }}>Crash reporting (Sentry): {status?.sentry.state ?? "off"}{status?.sentry.message ? ` — ${status.sentry.message}` : ""}</p>
        <h3 style={{ ...sectionTitle, fontSize: T.Title.S.fontSize, lineHeight: T.Title.S.lineHeight, margin: `${S.L}px 0 ${S.S}px` }}>Recent activity</h3>
        <AnimatePresence initial={false}>
        {(status?.last_actions ?? []).slice(-30).reverse().map((a, i) => (
          <MorphRow key={`${a.ts}-${i}`}>
          <p style={{ color: p.Base.Content[2], fontFamily: shadeFonts.Readable, fontSize: T.Body.S.fontSize, lineHeight: T.Body.S.lineHeight, margin: `${S.XS}px 0` }}>
            {new Date(a.ts).toLocaleString()} · call {a.tool} · {a.outcome}{a.took_ms > 0 ? ` · ${a.took_ms} ms` : ""}
          </p>
          </MorphRow>
        ))}
        </AnimatePresence>
        <MorphExpand open={(status?.last_actions ?? []).length === 0}><p style={{ color: p.Base.Content[2], fontFamily: shadeFonts.Readable, fontSize: T.Body.S.fontSize, lineHeight: T.Body.S.lineHeight, margin: `${S.XS}px 0` }}>No activity yet.</p></MorphExpand>
        <MorphDiv style={{ marginTop: S.L }}>
          <Button variant="destructive" size="M" label="Clear activity"
            onClick={() => { if (confirm('Clear recent activity?')) void act(clearActivity, 'Activity cleared.'); }} />
        </MorphDiv>
        <MorphDiv style={{ ...splitRow, paddingTop: S.L }}>
          <span style={rowLabel}>Auto-permission after update or restart</span>
          <Toggle ariaLabel="Auto-permission after update or restart" isOn={autoPermission}
            onToggle={() => saveSettings({ auto_permission: !autoPermission }, autoPermission ? "Auto-permission off." : "Auto-permission on. Windows security prompts still need your tap.")} />
        </MorphDiv>
        <MorphDiv style={{ ...splitRow, paddingTop: S.L }}>
          <span style={rowLabel}>Automatic update checks{status?.update?.latest && status.update.latest !== status.version ? ` · ${status.update.latest} available` : ''}</span>
          <Toggle ariaLabel="Automatic update checks" isOn={updateChecks}
            onToggle={() => saveSettings({ update_checks: !updateChecks }, updateChecks ? "Automatic update checks off." : "Automatic update checks on.")} />
        </MorphDiv>
        </></MorphExpand>
      </MorphSection>
    </>}
  />;
}
