import React, { useCallback, useEffect, useRef, useState } from "react";
import Button from "./components/core/Button";
import PodShell from "./PodShell";
import podIconDark from './assets/pod-icon-dark.png';
import podIconLight from './assets/pod-icon-light.png';
import { applyShadeTokens, diffusedBorderColor, getBorder1px, getShadePalette, shadeFonts, shadeTokens, type ShadeResolvedTheme } from "./theme";
import { getStatus, revokeAll, revokeClient, rotatePairing, runUpdate, setPaused, unlockPairing, type ApiResult, type WinPodStatus } from "./api";

function relativeTime(iso: string): string {
  const s = Math.round((Date.now() - new Date(iso).getTime()) / 1000);
  if (Number.isNaN(s)) return iso;
  if (s < 45) return "just now";
  const m = Math.round(s / 60); if (m < 60) return `${m} min ago`;
  const h = Math.round(m / 60); if (h < 24) return `${h} hr ago`;
  const d = Math.round(h / 24); return d === 1 ? "yesterday" : `${d} days ago`;
}

export default function App() {
  const params = new URLSearchParams(window.location.search);
  const [mode, setMode] = useState<ShadeResolvedTheme>(() => {
    const q = params.get("theme");
    if (q === "light" || q === "dark") return q;
    try { return localStorage.getItem("winpod.themeMode") === "light" ? "light" : "dark"; } catch { return "dark"; }
  });
  const [page, setPage] = useState(params.get("page") === "settings" ? "settings" : "home");
  const mockSetup = params.get("mock") === "setup" || params.get("mock") === "connected";
  const mockConnected = params.get("mock") === "connected";
  const [status, setStatus] = useState<WinPodStatus | null>(mockSetup ? ({ version: "0.1.0", paused: false, pairing_code: "482913", pairing: { locked_for_ms: 0 }, tailscale: { online: mockConnected }, mcp_url: "https://winpod.example.ts.net/mcp", clients: mockConnected ? [{ client_id: "1", client_name: "Muse", created_at: new Date().toISOString(), scopes: ["pc:read", "pc:control"] }] : [], sentry: { configured: false }, last_actions: [{ ts: new Date().toISOString(), tool: "pc_snapshot", outcome: "ok", took_ms: 42 }] } as unknown as WinPodStatus) : null);
  const [loadError, setLoadError] = useState<string | null>(null);
  const [notice, setNotice] = useState("");
  const [copied, setCopied] = useState("");
  const [guard, setGuard] = useState(true);
  const [control, setControl] = useState(true);
  const [keepAwake, setKeepAwake] = useState(true);
  const [network, setNetwork] = useState("funnel");
  const [hostname, setHostname] = useState("winpod");
  const [webhookUrl, setWebhookUrl] = useState("");
  const [webhookSecret, setWebhookSecret] = useState("");
  const [webhookApps, setWebhookApps] = useState("");
  const timer = useRef<ReturnType<typeof setTimeout> | null>(null);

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
    if (mockSetup) return;
    void refresh();
    const id = setInterval(() => { if (document.visibilityState === "visible") void refresh(); }, 5000);
    return () => clearInterval(id);
  }, [refresh]);
  useEffect(() => {
    applyShadeTokens(document.documentElement, mode);
    try { localStorage.setItem("winpod.themeMode", mode); } catch { /* ignore */ }
  }, [mode]);

  const act = async (run: () => Promise<ApiResult>, okText: string) => {
    const res = await run();
    if (res.ok) { flash(okText); await refresh(); }
    else if (res.status === 501) flash("Not built into this WinPod yet — nothing was changed.");
    else flash(res.error ?? "That didn't work. Nothing was changed.");
  };
  const copy = async (key: string, text: string) => {
    try { await navigator.clipboard.writeText(text); setCopied(key); setTimeout(() => setCopied(""), 2000); }
    catch { flash("Couldn't copy. Select it and copy by hand."); }
  };

  const paused = status?.paused ?? false;
  const locked = (status?.pairing.locked_for_ms ?? 0) > 0;
  const tailscaleOnline = !!status?.tailscale?.online;
  const p = getShadePalette(mode);
  const S = shadeTokens.Space, R = shadeTokens.Radius, T = shadeTokens.Type.Readable;
  const card: React.CSSProperties = { background: p.Base.Surface[2], borderRadius: R.XL, padding: S.XL, ...getBorder1px(diffusedBorderColor(p.Base.Content[1])) };
  const mcpUrl = status?.mcp_url ?? "—";

  return <PodShell maxWidth={960}
    name="WinPod"
    icon={<img src={mode === 'dark' ? podIconDark : podIconLight} alt="" width={shadeTokens.Space.XL + shadeTokens.Space.XS} height={shadeTokens.Space.XL + shadeTokens.Space.XS} style={{borderRadius:shadeTokens.Radius.M,display:'block'}} />}
    mode={mode} onToggleMode={() => setMode(mode === "dark" ? "light" : "dark")}
    page={page} onPage={setPage} paused={paused} offline={!!status && !tailscaleOnline} notice={notice || loadError || undefined}
    pauseBody={!status ? "Asking WinPod how it's doing…" : !tailscaleOnline ? "Tailscale is offline. Start Tailscale so agents can reach this PC." : paused
      ? "Remote access and webhooks are off until you resume."
      : "Remote access and webhooks are on. Agents can use this PC within granted scopes."}
    onPauseToggle={() => void act(() => setPaused(!paused), paused ? "Resumed. Agents can connect again." : "Paused. All agent calls are refused.")}
    alert={status && !tailscaleOnline ? { text: "Tailscale is offline.", actionLabel: "Fix", onAction: () => void refresh().then(() => flash("Checked again. Start Tailscale on this PC if it is still offline.")) } : undefined}
    pairingCode={status ? status.pairing_code.replace(/(\d{3})(\d{3})/, "$1 $2") : "··· ···"}
    pairingHelper={locked
      ? `Pairing is locked for about ${Math.max(1, Math.ceil((status?.pairing.locked_for_ms ?? 0) / 60000))} more min after wrong codes.`
      : "Enter this code on the browser consent page when connecting a new client."}
    codeCopied={copied === "code"}
    onCopyCode={() => status && copy("code", status.pairing_code)}
    onNewCode={() => locked
      ? void act(unlockPairing, "Pairing is unlocked.")
      : void act(rotatePairing, "New pairing code ready.")}
    mcpUrl={mcpUrl} urlCopied={copied === "url"} onCopyUrl={() => copy("url", mcpUrl)}
    onShareUrl={async () => { try { await navigator.share({ title: "WinPod MCP", url: mcpUrl }); } catch { copy("url", mcpUrl); } }}
    clients={(status?.clients ?? []).map(c => ({ id: c.client_id, name: c.client_name || "Unnamed client", meta: `Paired ${relativeTime(c.created_at)} · ${c.scopes.join(" · ")}` }))}
    onRevoke={c => void act(() => revokeClient(c.id), `${c.name} revoked.`)}
    onRevokeAll={() => void act(revokeAll, "All clients revoked.")}
    guard={{ label: "Protect sensitive apps", body: "Blocks banking, 2FA authenticators, password managers, and wallets", on: guard, onToggle: () => setGuard(!guard) }}
    control={{ label: "Control indicator", body: "Shows a status label and a cursor that glides to each click while an agent is in control.", on: control, onToggle: () => setControl(!control) }}
    screenshots={{ label: "Screenshots", body: "Nothing is captured until a screenshot is requested, and pausing or revoking access turns this off. Typed text is never recorded.", actionLabel: "Check capture", onAction: () => void act(() => runUpdate("repair"), "Health check done. Pairing and clients kept.") }}
    network={{
      value: network,
      options: [{ id: "funnel", title: "Public Funnel" }, { id: "tailnet", title: "Tailnet Only" }],
      helper: "Public Funnel: for Claude, ChatGPT, Meta Muse · Tailnet Only: private to your Tailscale devices",
      onChange: id => { setNetwork(id); flash(id === "funnel" ? "Public Funnel on." : "Tailnet Only on."); },
      hostnameLabel: "Tailscale hostname", hostname, onHostname: setHostname,
      onSaveHostname: () => flash(`Hostname ${hostname} saved. Restart WinPod to apply.`),
    }}
    keepScreen={{ label: "Keep PC awake while controlling", body: "Keeps this PC awake while an agent is in control. Pause releases it immediately.", on: keepAwake, onToggle: () => setKeepAwake(!keepAwake) }}
    webhook={{
      status: webhookUrl ? "On" : "Off",
      body: "Pushes each agent event as JSON to a public or tailnet endpoint.",
      url: webhookUrl, secret: webhookSecret, apps: webhookApps,
      onUrl: setWebhookUrl, onSecret: setWebhookSecret, onApps: setWebhookApps,
      onSave: () => flash("Notification webhook saved."),
      onTest: () => flash(webhookUrl ? "Test notification sent." : "Add a URL first, then send a test."),
      note: webhookUrl ? "On. Agent events are pushed as they arrive." : "Off. Add a URL to push agent events as they arrive.",
    }}
    setup={{ steps: [
      { label: "WinPod service", ok: !!status, detail: "Start WinPod on this PC.", actionLabel: "Check again", onAction: () => void refresh() },
      { label: "Tailscale & Funnel", ok: tailscaleOnline, detail: "Start Tailscale so agents can reach this PC.", actionLabel: "Check again", onAction: () => void refresh() },
      { label: "Pair a client", ok: (status?.clients.length ?? 0) > 0, detail: "Enter the pairing code on the browser consent page." },
    ] }}
    debugLog={[`status: ${status ? "online" : "offline"}`, `paused: ${paused}`, `tailscale: ${tailscaleOnline ? "online" : "offline"}`, `clients: ${status?.clients.length ?? 0}`, ...(status?.last_actions ?? []).map(a => `${a.ts} ${a.tool} ${a.outcome} ${a.took_ms}ms`)]}
    checks={[
      { label: "MCP server", ok: !!status, detail: "WinPod did not answer. Start WinPod on this PC.", actionLabel: "Check again", onAction: () => void refresh() },
      { label: "Tailscale & Funnel", ok: tailscaleOnline, detail: "Start Tailscale on this PC so agents can reach WinPod.", actionLabel: "Check again", onAction: () => void refresh() },
      { label: "Sentry", ok: !!status?.sentry.configured, detail: "Sentry stays off unless SENTRY_DSN is set. No typed text, screen content, or secrets are sent.", actionLabel: "Check again", onAction: () => void refresh() },
      { label: `Version ${status ? `v${status.version}` : "—"}`, ok: !!status },
      { label: "Update", ok: true },
    ]}
    settingsExtra={<>
      <section style={card} aria-label="Recent activity">
        <h2 style={{ margin: 0, fontSize: T.Title.M.fontSize }}>Recent activity</h2>
        <p style={{ color: p.Base.Content[2], fontSize: T.Body.M.fontSize }}>Tool, outcome and timing only. Typed text is never recorded.</p>
        {(status?.last_actions ?? []).length === 0 && <p style={{ color: p.Base.Content[2], fontSize: T.Body.M.fontSize }}>No tool calls yet.</p>}
        {(status?.last_actions ?? []).map((a, i) => (
          <div key={`${a.ts}-${i}`} style={{ display: "flex", justifyContent: "space-between", gap: S.L, padding: `${S.S}px 0` }}>
            <span style={{ fontFamily: shadeFonts.Data, fontSize: T.Body.M.fontSize }}>{a.tool}</span>
            <span style={{ color: p.Base.Content[2], fontSize: T.Body.S.fontSize }}>{relativeTime(a.ts)}{a.took_ms > 0 ? ` · ${a.took_ms} ms` : ""} · {a.outcome}</span>
          </div>
        ))}
        <div style={{ display: "flex", gap: S.M, flexWrap: "wrap", marginTop: S.L }}>
          <Button variant="primary" size="L" label="Check update" onClick={() => void act(() => runUpdate("check"), "Checked for updates.")} />
          <Button variant="secondary" size="L" label="Repair" onClick={() => void act(() => runUpdate("repair"), "Repair done. Pairing and clients kept.")} />
          <Button variant="tertiary" size="L" label="Roll back" onClick={() => void act(() => runUpdate("rollback"), "Rolling back. Pairing and clients kept.")} />
        </div>
      </section>
    </>}
  />;
}
