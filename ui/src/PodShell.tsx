import React, { useState } from 'react';
import { LayoutGroup, motion, useReducedMotion, type Transition } from 'framer-motion';
import { Sun, Moon, Check, Circle, CaretDown } from '@phosphor-icons/react';
import Button from './components/core/Button';
import Input from './components/core/Input';
import Toggle from './components/core/Toggle';
import SegmentedTab from './components/core/SegmentedTab';
import { AnimatePresence, MorphDiv, MorphExpand, MorphHeader, MorphPageSwap, MorphPresence, MorphRoot, MorphRow, MorphSection } from './components/core/sub-components/Morph';
import { diffusedBorderColor, diffusedBorderStrongOpacity, getBorder1px, getBorder1pxEdge, getShadePalette, shadeEase, shadeFonts, shadeTokens, type ShadeResolvedTheme } from './theme';

/* Unified pod UI — byte-identical in DroidPod (fork), WinPod, BrowserPod.
   Layout reuses the current DroidPod app EXACTLY:
   header (icon + name | theme toggle + Home/Settings),
   Home: Paused/Live banner + Resume/Pause, alert banner + Fix,
   Pairing code Copy/New + MCP URL Copy card,
   Access & Protection (clients Revoke All/Revoke, guard toggle,
   control indicator toggle, keep-awake toggle, screenshots row).
   Settings: Network segmented + hostname Save & Restart,
   system checks card, notification webhook card, then device
   extras, debug console, reset last.
   Progressive disclosure: one primary per card (agent prompt on
   Pairing, Save on Network/webhook); manual pairing, protection
   options, diagnostics and webhook settings start collapsed,
   with scope and status summaries still visible.
   Shade-DS styling only. No bottom/footer text.
   Proximity scale (Gestalt grouping, Shade Space tokens only):
   within a group XS/S (title-body, label-field), between groups
   in a card L (divider, field stack), between cards XL — never
   tighter between groups than inside one, so related things read
   as one unit and separate things never merge. */

export type PodClient = { id: string; name: string; meta: string };
export type PodToggleRow = { label: string; body: string; on: boolean; onToggle: () => void };
export type PodCheck = { label: string; ok: boolean; detail?: string; actionLabel?: string; onAction?: () => void; waiting?: boolean; subDone?: string; subProgress?: string; extra?: React.ReactNode };

/* Agent prompt (OG DroidPod): the pairing card carries one copy
   button whose label/hint switch by state — "Copy setup prompt"
   before any agent is paired (enables MCP use: connector or
   direct-HTTP pairing), "Copy first prompt" after pairing.
   Copy is the OG DroidPod wording, adapted only where a pod's
   device, scopes, status tool or auth route truly differ. */
export type PodAgentPrompt = { hint: string; label: string; copied?: boolean; onCopy: () => void };
export function agentSetupPrompt(o: {
  device: string; pod: string; url: string; guide?: string; tailnet?: boolean;
  scopes: string; statusTool: string; skill?: string; pairUrl?: string;
}): string {
  const skill = o.skill ? ` If ${o.statusTool} succeeds and you support skills, offer to install the optional ${o.pod} skill (${o.skill}) once. Install it only with my explicit consent.` : '';
  if (o.pairUrl) return `Help me connect ${o.device} via ${o.pod} at ${o.url} using Streamable HTTP. If there is no MCP connector menu or it fails, do not stop just because that menu is missing: check whether your shell or HTTP tool (such as curl or Python) can send HTTPS requests and save tokens privately in a workspace file (never in chat or logs), and if so pair directly: POST the pairing code I give you to ${o.pairUrl} with scopes ${o.scopes}, save the returned token privately, and call MCP with it as a Bearer token. Only if neither route works, guide me through connector settings and report which step failed. I will give you the pairing code only in this chat when you ask for it; it works once and expires in 5 minutes. Once paired, call ${o.statusTool} and report any setup issues.${skill}`;
  return `Help me connect ${o.device} via ${o.pod} at ${o.url} using Streamable HTTP and OAuth${o.guide ? ` (guide: ${o.guide})` : ''}.${o.tailnet ? ' The MCP client must be on my tailnet.' : ''} If there is no MCP connector menu or it fails, do not stop just because that menu is missing: check whether your shell or HTTP tool (such as curl or Python) can send HTTPS requests and save tokens privately in a workspace file (never in chat or logs), and if so use RFC 8628 Device Flow (register for urn:ietf:params:oauth:grant-type:device_code, request ${o.scopes} without a localhost callback, show the request code and verification link, poll for approval) to call MCP directly. Only if neither route works, guide me through connector settings and report which step failed. I will enter the pairing code only on the ${o.pod} consent page. Once authorized, call ${o.statusTool} and report any setup issues.${skill}`;
}
export function agentFirstPrompt(o: { device: string; pod: string; statusTool: string; skill?: string; demo: string }): string {
  const skill = o.skill ? ` If ${o.statusTool} succeeds and you support skills, offer to install the optional ${o.pod} skill (${o.skill}) once. Install it only with my explicit consent.` : '';
  return `Call ${o.statusTool} to check ${o.device}.${skill} Based on my goals, suggest three useful tasks you can do with it. Offer a ${o.demo} demo. Wait for me to choose.`;
}
export const agentPromptHint = (paired: boolean, tailnet: boolean) => paired
  ? 'Paste the first prompt into a paired agent to check the connection and get ideas.'
  : tailnet
    ? 'Use a client on your tailnet. Cloud agents need Public Funnel in Settings.'
    : `Paste the setup prompt into Muse, Grok Bot or another agent. If needed, add the MCP URL in connector settings.`;

export type PodShellProps = {
  name: string;
  icon: React.ReactNode;
  mode: ShadeResolvedTheme;
  onToggleMode: () => void;
  page: string; // 'home' | 'settings'
  onPage: (page: string) => void;
  paused: boolean;
  offline?: boolean;
  pauseBody: string;
  onPauseToggle: () => void;
  alert?: { text: string; actionLabel: string; onAction: () => void };
  pairingCode: string;
  pairingHelper: string;
  codeCopied?: boolean;
  onCopyCode: () => void;
  onNewCode: () => void;
  newCodeLabel?: string;
  /* Adapter slot inside Access & Protection (scope lives with access). */
  accessExtra?: React.ReactNode;
  mcpUrl: string;
  urlCopied?: boolean;
  onCopyUrl: () => void;
  /* Optional: omit where Share would only duplicate Copy. */
  onShareUrl?: () => void;
  agentPrompt?: PodAgentPrompt;
  clients: PodClient[];
  onRevoke: (client: PodClient) => void;
  onRevokeAll: () => void;
  guard: PodToggleRow;
  control: PodToggleRow;
  /* actionLabel/onAction optional: omit where a check button would
     prove nothing (privacy copy alone, no fake capture test). */
  screenshots: { label: string; body: string; actionLabel?: string; onAction?: () => void };
  homeExtra?: React.ReactNode;
  network: {
    value: string;
    options: { id: string; title: string }[];
    helper: string;
    onChange: (id: string) => void;
    hostnameLabel: string;
    hostname: string;
    onHostname: (v: string) => void;
    onSaveHostname: () => void;
    /* Platform adapter copy; defaults are the DroidPod wording. */
    saveLabel?: string;
    /* Disable Save while the hostname is unchanged (no-op click). */
    saveDisabled?: boolean;
  };
  keepScreen: PodToggleRow;
  webhook: {
    status: string; body: string; url: string; secret: string; apps: string;
    onUrl: (v: string) => void; onSecret: (v: string) => void; onApps: (v: string) => void;
    onSave: () => void; onTest: () => void; note: string;
    /* Platform adapter copy; defaults are the DroidPod wording. */
    appsPlaceholder?: string; appsHint?: string; secretPlaceholder?: string;
  };
  checks: PodCheck[];
  /* One setup first screen, identical in the phone WebView and web
     /owner: shown until every check passes or the owner continues. */
  setup?: { intro: string; canSkip: boolean; skipLabel?: string; onContinue: () => void;
    restricted?: { title: string; body: string; actionLabel: string; onAction: () => void };
    tailnetHint?: { text: string; onClick: () => void } };
  settingsExtra?: React.ReactNode;
  /* Diagnostics live inside the Network card (one card IA, BrowserPod
     parity): pre + Copy + Check after the hostname divider, never
     duplicated in the Debug console. */
  debug?: {
    diagnostics: string;
    copied?: boolean; onCopyDiagnostics: () => void;
    /* Optional: omit where a re-check only repeats auto-refresh. */
    checkLabel?: string; onCheck?: () => void;
  };
  notice?: string;
  maxWidth?: number;
};

export default function PodShell(props: PodShellProps) {
  const { mode, page, paused } = props;
  const [checksChoice, setChecksChoice] = useState<boolean | null>(null);
  // Per-check expand overrides; defaults derive from state below
  // (setup: first todo open; settings: incomplete open, done closed
  // but still expandable whenever a check carries detail).
  const [setupCheckOpen, setSetupCheckOpen] = useState<Record<string, boolean>>({});
  const [settingsCheckOpen, setSettingsCheckOpen] = useState<Record<string, boolean>>({});
  const reducedMotion = useReducedMotion();
  // Progressive disclosure: one primary action per card leads;
  // manual/advanced detail stays collapsed until asked for.
  const [manualOpen, setManualOpen] = useState(!props.agentPrompt);
  const [protectionOpen, setProtectionOpen] = useState(false);
  const [diagnosticsOpen, setDiagnosticsOpen] = useState(false);
  const [webhookOpen, setWebhookOpen] = useState(false);
  const p = getShadePalette(mode);
  const S = shadeTokens.Space, R = shadeTokens.Radius, T = shadeTokens.Type.Readable;
  const card: React.CSSProperties = { background: p.Base.Surface[2], borderRadius: R.XL, padding: S.XL, boxSizing: 'border-box', minWidth: 0, ...getBorder1px(diffusedBorderColor(p.Base.Content[1])) };
  const banner = (tone: 'warning' | 'success'): React.CSSProperties => ({
    background: tone === 'warning' ? p.Warning.Surface[1] : p.Success.Surface[1],
    borderRadius: R.XL, padding: S.XL, boxSizing: 'border-box', minWidth: 0,
    ...getBorder1px(diffusedBorderColor(tone === 'warning' ? p.Warning.Content[1] : p.Success.Content[1], diffusedBorderStrongOpacity)),
    display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: S.L,
  });
  const title = (s: string) => <h2 style={{ margin: 0, color: p.Base.Content[1], fontFamily: shadeFonts.Readable, fontSize: T.Title.M.fontSize, fontWeight: T.Title.M.fontWeight, lineHeight: T.Title.M.lineHeight }}>{s}</h2>;
  const body = (s: string) => <p style={{ margin: `${S.XS}px 0 0`, color: p.Base.Content[2], fontFamily: shadeFonts.Readable, fontSize: T.Body.M.fontSize, lineHeight: T.Body.M.lineHeight }}>{s}</p>;
  const label = (s: string) => <span style={{ color: p.Base.Content[2], fontFamily: shadeFonts.Readable, fontSize: T.Label.L.fontSize, fontWeight: T.Label.L.fontWeight, letterSpacing: T.Label.L.letterSpacing }}>{s}</span>;
  const fieldLabel = (s: string, top: number = S.L) => <div style={{ margin: `${top}px 0 ${S.S}px`, color: p.Base.Content[2], fontFamily: shadeFonts.Readable, fontSize: T.Label.L.fontSize, fontWeight: T.Label.L.fontWeight }}>{s}</div>;
  const divider = <div aria-hidden="true" style={{ height: 0, margin: `${S.L}px 0`, ...getBorder1pxEdge(diffusedBorderColor(p.Base.Content[1]), 'bottom') }} />;
  // Text actions reuse the exact Shade-DS Button (tertiary), never a
  // raw button element: same StateLayer hover (Time.3x), no tap highlight.
  const textLink = (text: string, onClick: () => void, color: string = p.Focus.Content[1]) => (
    <Button variant="tertiary" size="S" label={text} customColor={color} onClick={onClick}
      style={{ height: 'auto', padding: `${S.S}px ${S.L}px`, margin: `-${S.S}px -${S.L}px`, color, fontFamily: shadeFonts.Readable, fontSize: T.Label.L.fontSize, fontWeight: T.Label.L.fontWeight, lineHeight: T.Label.L.lineHeight, whiteSpace: 'nowrap' }} />
  );
  // Disclosure row: section title + Show/Hide, reusing the same
  // tertiary Button as every other text action (StateLayer hover).
  const disclosure = (text: string, open: boolean, setOpen: (v: boolean) => void) => (
    <MorphDiv style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: S.L }}>
      <div style={{ fontSize: T.Title.S.fontSize, fontWeight: T.Title.S.fontWeight, lineHeight: T.Title.S.lineHeight }}>{text}</div>
      <Button variant="tertiary" size="S" label={open ? 'Hide' : 'Show'} aria-expanded={open} onClick={() => setOpen(!open)}
        style={{ height: 'auto', padding: `${S.S}px ${S.L}px`, margin: `-${S.S}px -${S.L}px`, color: p.Focus.Content[1], fontFamily: shadeFonts.Readable, fontSize: T.Label.L.fontSize, fontWeight: T.Label.L.fontWeight, lineHeight: T.Label.L.lineHeight, whiteSpace: 'nowrap' }} />
    </MorphDiv>
  );
  const toggleRow = (r: PodToggleRow) => (
    <MorphDiv style={{ display: 'flex', alignItems: 'flex-start', justifyContent: 'space-between', gap: S.L }}>
      <MorphDiv style={{ flex: 1, minWidth: 0 }}><div style={{ color: p.Base.Content[1], fontFamily: shadeFonts.Readable, fontSize: T.Title.S.fontSize, fontWeight: T.Title.S.fontWeight, lineHeight: T.Title.S.lineHeight }}>{r.label}</div>{body(r.body)}</MorphDiv>
      <MorphDiv style={{ flex: 'none', height: T.Title.S.lineHeight, display: 'flex', alignItems: 'center' }}><Toggle ariaLabel={r.label} isOn={r.on} onToggle={r.onToggle} /></MorphDiv>
    </MorphDiv>
  );
  // Screenshot settings live in Home's Access & Protection card,
  // reusing the exact Shade-DS Button + tokens (no duplicate card).
  const screenshotsRow = (
    <MorphDiv style={{ display: 'flex', flexDirection: 'column', gap: S.M }}>
      <MorphDiv style={{ minWidth: 0 }}>
        <div style={{ fontSize: T.Title.S.fontSize, fontWeight: T.Title.S.fontWeight }}>{props.screenshots.label}</div>
        {body(props.screenshots.body)}
      </MorphDiv>
      <MorphExpand open={!!(props.screenshots.actionLabel && props.screenshots.onAction)} style={{ alignSelf: 'flex-start' }}>
        <Button variant="secondary" size="M" customFill={p.Base.Surface[1]} label={props.screenshots.actionLabel ?? ''} onClick={props.screenshots.onAction} />
      </MorphExpand>
    </MorphDiv>
  );
  // Check item = expandable card, never a pill button. The exact
  // Shade-DS Button fills the whole card (absolute inset, Radius.L)
  // under the content, so its StateLayer + ripple cover the full
  // card area clipped to Radius.L — no header-only layer, no
  // negative margins, no HoverPillRows pill overlay on a card.
  // Content sits above with pointerEvents none, so a tap anywhere
  // on the card toggles it; nested action/extra controls opt back
  // into pointerEvents auto and keep their own Button layers.
  // Expand/collapse morphs layout height (Time.3x, shadeEase) with
  // zero fade: detail is clipped-revealed at constant opacity and
  // sibling cards glide with the height change, never jumpcut.
  const morph: Transition = reducedMotion
    ? { duration: 0 }
    : { duration: shadeTokens.Time['3x'] / 1000, ease: shadeEase.Out };
  const morphIn: Transition = reducedMotion
    ? { duration: 0 }
    : { duration: shadeTokens.Time['3x'] / 1000, ease: shadeEase.In };
  const checkCard = (c: PodCheck, o: {
    id: string; open: boolean; onToggle: () => void;
    actionVariant: 'primary' | 'secondary';
  }) => {
    const expandable = Boolean(c.detail || c.subDone || c.subProgress || c.extra || (c.actionLabel && c.onAction));
    const open = expandable && o.open;
    return (
      <motion.div key={c.label} layout="position" transition={morph}
        style={{ position: 'relative', background: p.Base.Surface[1], borderRadius: R.L, overflow: 'hidden', minHeight: S['5XL'], boxSizing: 'border-box', ...getBorder1px(diffusedBorderColor(p.Base.Content[1])) }}>
        {expandable && <Button variant="tertiary" size="M" customRadius={R.L} customColor={p.Base.Content[1]}
          aria-expanded={open} aria-controls={`${o.id}-detail`}
          aria-label={`${c.label}, ${c.ok ? 'done' : 'not done'}`}
          onClick={o.onToggle}
          whileHover={{ scale: 1, y: 0 }} whileTap={{ scale: 1, y: 0 }} animate={{ scale: 1, y: 0 }}
          style={{ position: 'absolute', inset: 0, width: '100%', height: '100%', minWidth: S['5XL'], minHeight: S['5XL'], padding: 0, margin: 0 }} />}
        <div style={{ position: 'relative', padding: S.L, pointerEvents: 'none', boxSizing: 'border-box' }}>
          <div style={{ display: 'flex', alignItems: 'center', gap: S.M, minHeight: S.XL + S.XS }}>
            {c.ok ? (
              <span aria-hidden="true" style={{ flex: 'none', width: S.XL + S.XS, height: S.XL + S.XS, borderRadius: R.Full, background: p.Success.Content[1], color: p.Base.Surface[1], display: 'flex', alignItems: 'center', justifyContent: 'center' }}>
                <Check size={S.L} weight="bold" />
              </span>
            ) : (
              <Circle aria-hidden="true" size={S.XL + S.XS} weight="bold" color={open ? p.Success.Content[1] : p.Base.Content[2]} style={{ flex: 'none' }} />
            )}
            <span style={{ flex: 1, minWidth: 0, color: c.ok ? p.Base.Content[2] : p.Base.Content[1], fontSize: T.Body.L.fontSize, lineHeight: T.Body.L.lineHeight }}>{c.label}</span>
            {expandable && <motion.span aria-hidden="true" initial={false}
              animate={{ rotate: open ? 180 : 0 }} transition={morph}
              style={{ flex: 'none', display: 'flex', color: p.Base.Content[2] }}>
              <CaretDown size={S.L + S.XS} weight="bold" />
            </motion.span>}
          </div>
          <AnimatePresence initial={false}>
            {open && <motion.div key="detail" id={`${o.id}-detail`}
              initial={{ height: 0 }} animate={{ height: 'auto' }}
              exit={{ height: 0, transition: morphIn }} transition={morph}
              style={{ overflow: 'hidden' }}>
              <div style={{ marginLeft: S['3XL'] }}>
                {c.detail && body(c.detail)}
                {c.subDone && <div style={{ marginTop: S.S, color: p.Success.Content[1], fontSize: T.Body.M.fontSize }}>✓ {c.subDone}</div>}
                {c.subProgress && <div style={{ marginTop: S.S, color: p.Base.Content[2], fontSize: T.Body.M.fontSize }}>{c.subProgress}</div>}
                {c.extra && <div style={{ marginTop: S.L, pointerEvents: 'auto' }}>{c.extra}</div>}
                {c.actionLabel && c.onAction && <div style={{ marginTop: S.L, pointerEvents: 'auto' }}>
                  <Button variant={o.actionVariant} size="L" label={c.actionLabel} onClick={c.onAction} />
                </div>}
              </div>
            </motion.div>}
          </AnimatePresence>
        </div>
      </motion.div>
    );
  };
  const ready = props.checks.filter(c => c.ok).length;
  // Quiet when ready, expanded when action is needed; tap overrides.
  const checksOpen = checksChoice ?? ready < props.checks.length;
  const setChecksOpen = (v: boolean) => setChecksChoice(v);

  return (
    <main style={{ minHeight: '100dvh', background: p.Base.Surface[1], color: p.Base.Content[1], fontFamily: shadeFonts.Readable, padding: `${S.L}px ${S.L}px ${S.XL}px`, boxSizing: 'border-box' }}>
      {/* Exact Starfall custom scrollbar (styles.css): Space.XS pill,
          Content 3 diffused, no track/buttons/corner, short centered
          pill, deepens hover/drag. Tokens from theme.ts. */}
      <style>{`
        html { scrollbar-gutter: stable; -webkit-tap-highlight-color: transparent; }
        * { -webkit-tap-highlight-color: transparent; }
        button, a, input, [role="button"] { transition: background-color var(--shade-time-3x) ease-out, color var(--shade-time-3x) ease-out; }
        button:active, a:active, [role="button"]:active { -webkit-tap-highlight-color: transparent; }
        @supports not selector(::-webkit-scrollbar) {
          * { scrollbar-width: thin; scrollbar-color: var(--shade-scrollbar-thumb) transparent; }
        }
        *::-webkit-scrollbar { width: var(--shade-scrollbar-size); height: 0; }
        *::-webkit-scrollbar-track, *::-webkit-scrollbar-corner { background: transparent; }
        *::-webkit-scrollbar-button { display: none; width: 0; height: 0; }
        *::-webkit-scrollbar-thumb {
          --scrollbar-thumb-current: var(--shade-scrollbar-thumb);
          background: linear-gradient(to bottom, transparent 0 calc(50% - var(--shade-space-4xl)), var(--scrollbar-thumb-current) calc(50% - var(--shade-space-4xl)) calc(50% + var(--shade-space-4xl)), transparent calc(50% + var(--shade-space-4xl)) 100%);
          border-radius: var(--shade-radius-full);
        }
        *::-webkit-scrollbar-thumb:hover { --scrollbar-thumb-current: var(--shade-scrollbar-thumb-hover); }
        *::-webkit-scrollbar-thumb:active { --scrollbar-thumb-current: var(--shade-scrollbar-thumb-active); }
      `}</style>
      <MorphRoot>
      <MorphDiv style={{ maxWidth: props.maxWidth ?? (S['14XL'] + S['13XL'] + S['3XL']), width: '100%', margin: '0 auto', display: 'grid', gridTemplateColumns: 'minmax(0, 1fr)', gap: S.XL, boxSizing: 'border-box' }}>
        <MorphHeader style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', gap: S.S }}>
          <MorphDiv style={{ display: 'flex', alignItems: 'center', gap: S.S, minWidth: 0 }}>
            <MorphDiv style={{ flex: 'none', display: 'flex' }}>{props.icon}</MorphDiv>
            <h1 style={{ margin: 0, fontSize: T.Title.M.fontSize, lineHeight: T.Title.M.lineHeight, fontWeight: T.Title.M.fontWeight, whiteSpace: 'nowrap' }}>{props.name}</h1>
          </MorphDiv>
          <MorphDiv style={{ display: 'flex', alignItems: 'center', gap: S.M }}>
            <MorphDiv style={{ flex: 'none' }}><Button variant="secondary" size="M" style={{ width: S['5XL'], height: S['5XL'], flex: 'none' }} aria-label={mode === 'dark' ? 'Switch to light theme' : 'Switch to dark theme'}
              icon={mode === 'dark' ? <Sun size={S.XL - S.XS} weight="bold" /> : <Moon size={S.XL - S.XS} weight="bold" />} onClick={props.onToggleMode} /></MorphDiv>
            <MorphDiv style={{ width: `min(${S['9XL'] + S['5XL']}px, calc(100vw - ${S['9XL'] + S['5XL'] + S['5XL'] + S.XL + S.L + S.S}px))`, flex: 'none' }}>
              <SegmentedTab ariaLabel={`${props.name} pages`} layoutId="pod-pages" activeTab={page} onTabClick={props.onPage}
                tabs={[{ id: 'home', title: 'Home' }, { id: 'settings', title: 'Settings' }]} />
            </MorphDiv>
          </MorphDiv>
        </MorphHeader>

        <MorphPresence open={!!props.notice} collapseGap={S.XL}>
          <MorphDiv role="status" style={{ ...card, padding: `${S.L}px ${S.XL}px`, background: p.Success.Surface[1], color: p.Success.Content[1], fontSize: T.Body.M.fontSize }}>{props.notice}</MorphDiv>
        </MorphPresence>

        <MorphPageSwap activeKey={props.setup && page === 'home' && ready < props.checks.length ? 'setup' : page} style={{ gap: S.XL }}>
        {props.setup && page === 'home' && ready < props.checks.length ? <>
          <MorphSection style={card} aria-label="Finish setup">
            <MorphDiv style={{ display: 'flex', alignItems: 'baseline', justifyContent: 'space-between', gap: S.L }}>
              {title('Finish setup')}
              <span style={{ color: p.Base.Content[2], fontSize: T.Body.M.fontSize, whiteSpace: 'nowrap' }}>{ready} of {props.checks.length} ready</span>
            </MorphDiv>
            {body(props.setup.intro)}
            <MorphPresence open={!!props.setup.restricted && props.checks.some((c, i) => (i === 1 || i === 2) && !c.ok
                && (setupCheckOpen[c.label] ?? i === props.checks.findIndex(x => !x.ok)))}>
              <MorphDiv style={{ marginTop: S.L, background: p.Warning.Surface[1], borderRadius: R.L, padding: S.L, ...getBorder1px(diffusedBorderColor(p.Warning.Content[1], diffusedBorderStrongOpacity)) }}>
                <div style={{ color: p.Warning.Content[1], fontSize: T.Body.L.fontSize, fontWeight: T.Title.S.fontWeight }}>{props.setup.restricted?.title}</div>
                {body(props.setup.restricted?.body ?? '')}
                <div style={{ marginTop: S.L }}><Button variant="secondary" size="L" label={props.setup.restricted?.actionLabel ?? ''} onClick={props.setup.restricted?.onAction} /></div>
              </MorphDiv>
            </MorphPresence>
            <LayoutGroup id="setup-checks">
              <MorphDiv style={{ display: 'grid', gap: S.L, marginTop: S.L }}>
                {props.checks.map((c, i) => {
                  const open = setupCheckOpen[c.label] ?? i === props.checks.findIndex(x => !x.ok);
                  return checkCard(c, {
                    id: `setup-check-${i}`, open, actionVariant: 'primary',
                    onToggle: () => setSetupCheckOpen(prev => ({ ...prev, [c.label]: !open })),
                  });
                })}
              </MorphDiv>
            </LayoutGroup>
            <MorphPresence open={!!props.setup.tailnetHint}><div style={{ marginTop: S.L }}><Button variant="tertiary" size="M" customColor={p.Base.Content[2]} onClick={props.setup.tailnetHint?.onClick}
              style={{ width: '100%', height: 'auto', padding: `${S.M}px ${S.L}px`, margin: `-${S.M}px -${S.L}px`, justifyContent: 'flex-start', color: p.Base.Content[2], fontFamily: shadeFonts.Readable, fontSize: T.Body.M.fontSize, lineHeight: T.Body.M.lineHeight, textAlign: 'left', whiteSpace: 'normal' }}>
              <span style={{ display: 'block', flex: 1, minWidth: 0, whiteSpace: 'normal', textAlign: 'left' }}>{props.setup.tailnetHint?.text}</span>
            </Button></div></MorphPresence>
            <MorphPresence open={props.setup.canSkip}><div style={{ marginTop: S.L }}>{textLink(props.setup.skipLabel ?? 'Continue without all permissions →', props.setup.onContinue)}</div></MorphPresence>
          </MorphSection>
        </> : page === 'home' ? <>
          <MorphSection style={banner(paused || props.offline ? 'warning' : 'success')} aria-label="Status">
            <MorphDiv>
              <MorphDiv style={{ display: 'flex', alignItems: 'center', gap: S.S, flexWrap: 'nowrap', whiteSpace: 'nowrap' }}>
                <span aria-hidden="true" style={{ flex: 'none', width: S.S, height: S.S, borderRadius: R.Full, background: paused || props.offline ? p.Warning.Content[1] : p.Success.Content[1] }} />
                <span style={{ color: paused || props.offline ? p.Warning.Content[1] : p.Success.Content[1], fontSize: T.Title.M.fontSize, fontWeight: T.Title.M.fontWeight }}>{paused ? 'Paused' : props.offline ? 'Offline' : 'Live'}</span>
              </MorphDiv>
              {body(props.pauseBody)}
            </MorphDiv>
            <MorphDiv style={{ flex: 'none' }}><Button variant="primary" size="L" label={paused ? 'Resume' : 'Pause'} onClick={props.onPauseToggle} /></MorphDiv>
          </MorphSection>

          <MorphPresence open={!!props.alert} collapseGap={S.XL}>
          <MorphSection style={banner('warning')} aria-label="Needs attention">
            <span style={{ color: p.Warning.Content[1], fontSize: T.Body.L.fontSize }}>{props.alert?.text}</span>
            <MorphDiv style={{ flex: 'none' }}><Button variant="secondary" size="L" label={props.alert?.actionLabel ?? ''} onClick={props.alert?.onAction} /></MorphDiv>
          </MorphSection>
          </MorphPresence>

          <MorphSection style={card} aria-label="Pairing">
            {title('Pairing')}
            <MorphPresence open={!!props.agentPrompt}><MorphDiv style={{ marginTop: S.L }}>
              <Button variant="primary" size="L" label={props.agentPrompt?.copied ? 'Copied' : props.agentPrompt?.label ?? ''} onClick={props.agentPrompt?.onCopy} />
              {body(props.agentPrompt?.hint ?? '')}
              {divider}
            </MorphDiv></MorphPresence>
            {disclosure('Pair manually', manualOpen, setManualOpen)}
            <MorphExpand open={!manualOpen}>{body('Pairing code and MCP URL, for connecting by hand.')}</MorphExpand>
            <MorphExpand open={manualOpen}><MorphDiv style={{ marginTop: S.L }}>
              <MorphDiv style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: S.L }}>
                {label('Pairing code')}
                <div style={{ display: 'flex', gap: S.L }}>
                  {textLink(props.codeCopied ? 'Copied' : 'Copy', props.onCopyCode)}
                  {textLink(props.newCodeLabel ?? 'New', props.onNewCode)}
                </div>
              </MorphDiv>
              <MorphDiv style={{ fontFamily: shadeFonts.Readable, fontSize: S['3XL'], lineHeight: `${S['5XL']}px`, fontWeight: T.Title.M.fontWeight, letterSpacing: S.S, color: p.Base.Content[1], margin: `${S.M}px 0 0` }}>{props.pairingCode}</MorphDiv>
              {body(props.pairingHelper)}
              {divider}
              <MorphDiv style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: S.L }}>
                {label('MCP URL')}
                <div style={{ display: 'flex', gap: S.L }}>
                  {textLink(props.urlCopied ? 'Copied' : 'Copy', props.onCopyUrl)}
                  <MorphExpand open={!!props.onShareUrl}>{textLink('Share', props.onShareUrl ?? (() => {}))}</MorphExpand>
                </div>
              </MorphDiv>
              <MorphDiv style={{ fontFamily: shadeFonts.Data, fontSize: T.Body.M.fontSize, marginTop: S.S, overflowWrap: 'anywhere' }}>{props.mcpUrl}</MorphDiv>
            </MorphDiv></MorphExpand>
          </MorphSection>

          <MorphSection style={card} aria-label="Access and protection">
            {title('Access & Protection')}
            <MorphDiv style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: S.L, marginTop: S.L }}>
              <MorphDiv>
                <div style={{ fontSize: T.Title.S.fontSize, fontWeight: T.Title.S.fontWeight }}>Connected clients</div>
                {body(`${props.clients.length} connected`)}
              </MorphDiv>
              <MorphExpand open={props.clients.length > 1} style={{ flex: 'none' }}>{textLink('Revoke all', props.onRevokeAll, p.Error.Content[1])}</MorphExpand>
            </MorphDiv>
            <MorphPresence open={props.clients.length > 0}>
            <MorphDiv style={{ marginTop: S.L, background: p.Base.Surface[1], borderRadius: R.L, padding: `0 ${S.L}px`, ...getBorder1px(diffusedBorderColor(p.Base.Content[1])) }}>
              <AnimatePresence initial={false}>
              {props.clients.map((c, i) => (
                <MorphRow key={c.id}>
                <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: S.L, padding: `${S.L}px 0`, ...(i > 0 ? getBorder1pxEdge(diffusedBorderColor(p.Base.Content[1]), 'top') : {}) }}>
                  <div style={{ minWidth: 0 }}>
                    <div style={{ fontSize: T.Body.L.fontSize }}>{c.name}</div>
                    <div style={{ color: p.Base.Content[2], fontSize: T.Body.S.fontSize, marginTop: S.XS }}>{c.meta}</div>
                  </div>
                  {textLink('Revoke', () => props.onRevoke(c), p.Error.Content[1])}
                </div>
                </MorphRow>
              ))}
              </AnimatePresence>
            </MorphDiv>
            </MorphPresence>
            <MorphPresence open={!!props.accessExtra}><>{divider}{props.accessExtra}</></MorphPresence>
            {divider}
            {disclosure('Protection options', protectionOpen, setProtectionOpen)}
            <MorphExpand open={!protectionOpen}>{body(`Sensitive apps ${props.guard.on ? 'protected' : 'not protected'} · Control indicator ${props.control.on ? 'on' : 'off'} · Keep awake ${props.keepScreen.on ? 'on' : 'off'}`)}</MorphExpand>
            <MorphExpand open={protectionOpen}><MorphDiv style={{ marginTop: S.L }}>
              {toggleRow(props.guard)}
              {divider}
              {toggleRow(props.control)}
              {divider}
              {toggleRow(props.keepScreen)}
              {divider}
              {screenshotsRow}
            </MorphDiv></MorphExpand>
          </MorphSection>
          {props.homeExtra}
        </> : page === 'settings' ? <>
          <MorphSection style={card} aria-label="Network">
            {title('Network')}
            <MorphDiv style={{ marginTop: S.L }}>
              <SegmentedTab nested ariaLabel="Network" layoutId="pod-network" activeTab={props.network.value} onTabClick={props.network.onChange} tabs={props.network.options} />
            </MorphDiv>
            <MorphDiv style={{ marginTop: S.XS }}>{body(props.network.helper)}</MorphDiv>
            {divider}
            {fieldLabel(props.network.hostnameLabel, 0)}
            <MorphDiv style={{ display: 'flex', gap: S.M, alignItems: 'center' }}>
              <MorphDiv style={{ flex: 1, minWidth: 0 }}>
                <Input style={{ boxSizing: 'border-box' }} ariaLabel={props.network.hostnameLabel} value={props.network.hostname} onChange={e => props.network.onHostname(e.target.value)} />
              </MorphDiv>
              <MorphDiv style={{ flex: 'none' }}><Button variant="primary" size="M" label={props.network.saveLabel ?? 'Save & Restart'} disabled={props.network.saveDisabled} onClick={props.network.onSaveHostname} /></MorphDiv>
            </MorphDiv>
            <MorphPresence open={!!props.debug}><>
              {divider}
              {disclosure('Diagnostics', diagnosticsOpen, setDiagnosticsOpen)}
              <MorphExpand open={diagnosticsOpen}><MorphDiv style={{ marginTop: S.L }}>
                <MorphDiv><pre aria-label="Diagnostics log" style={{ margin: 0, padding: S.L, borderRadius: R.L, background: p.Base.Surface[1], color: p.Base.Content[2], fontFamily: shadeFonts.Data, fontSize: T.Body.S.fontSize, lineHeight: T.Body.M.lineHeight, whiteSpace: 'pre-wrap', overflowWrap: 'anywhere', ...getBorder1px(diffusedBorderColor(p.Base.Content[1])) }}>{props.debug?.diagnostics}</pre></MorphDiv>
                <MorphDiv style={{ display: 'flex', gap: S.M, flexWrap: 'wrap', marginTop: S.M }}>
                  <Button variant="secondary" size="M" customFill={p.Base.Surface[1]} label={props.debug?.copied ? 'Copied' : 'Copy diagnostics'} onClick={props.debug?.onCopyDiagnostics} />
                  <MorphExpand open={!!(props.debug?.checkLabel && props.debug?.onCheck)}><Button variant="secondary" size="M" customFill={p.Base.Surface[1]} label={props.debug?.checkLabel ?? ''} onClick={props.debug?.onCheck} /></MorphExpand>
                </MorphDiv>
              </MorphDiv></MorphExpand>
            </></MorphPresence>
          </MorphSection>

          <MorphSection style={card} aria-label="System checks">
            <MorphDiv style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: S.L }}>
              {title('System checks')}
              {textLink(`${ready}/${props.checks.length} ready · ${checksOpen ? 'Hide' : 'Show'}`, () => setChecksOpen(!checksOpen), ready === props.checks.length ? p.Success.Content[1] : p.Warning.Content[1])}
            </MorphDiv>
            <MorphExpand open={checksOpen}>
              <LayoutGroup id="settings-checks">
                <MorphDiv style={{ display: 'grid', gap: S.L, marginTop: S.L }}>
                  {props.checks.map((c, i) => {
                    const open = settingsCheckOpen[c.label] ?? !c.ok;
                    return checkCard(c, {
                      id: `settings-check-${i}`, open, actionVariant: 'secondary',
                      onToggle: () => setSettingsCheckOpen(prev => ({ ...prev, [c.label]: !open })),
                    });
                  })}
                </MorphDiv>
              </LayoutGroup>
            </MorphExpand>
          </MorphSection>

          <MorphSection style={card} aria-label="Notification webhook">
            <MorphDiv style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: S.L }}>
              {title('Notification webhook')}{label(props.webhook.status)}
            </MorphDiv>
            {body(props.webhook.body)}
            <MorphDiv style={{ marginTop: S.L }}>{disclosure('Webhook settings', webhookOpen, setWebhookOpen)}</MorphDiv>
            <MorphExpand open={!webhookOpen}>{body(props.webhook.note)}</MorphExpand>
            <MorphExpand open={webhookOpen}><>
              {fieldLabel('Webhook URL')}
              <Input style={{ boxSizing: 'border-box' }} ariaLabel="Webhook URL" value={props.webhook.url} placeholder="https://example.com/hook" onChange={e => props.webhook.onUrl(e.target.value)} />
              {fieldLabel('Signing secret (optional)')}
              <Input style={{ boxSizing: 'border-box' }} ariaLabel="Signing secret" type="password" value={props.webhook.secret} placeholder={props.webhook.secretPlaceholder ?? 'Signs each delivery with HMAC-SHA256'} onChange={e => props.webhook.onSecret(e.target.value)} />
              {fieldLabel('Apps filter (optional)')}
              <Input style={{ boxSizing: 'border-box' }} ariaLabel="Apps filter" value={props.webhook.apps} placeholder={props.webhook.appsPlaceholder ?? 'com.whatsapp, com.kakao.talk'} onChange={e => props.webhook.onApps(e.target.value)} />
              <MorphDiv style={{ marginTop: S.XS }}>{body(props.webhook.appsHint ?? 'Leave blank to send every app allowed by Sensitive App Guard.')}</MorphDiv>
              <MorphDiv style={{ display: 'flex', gap: S.M, marginTop: S.L }}>
                <MorphDiv style={{ flex: 1 }}><Button variant="primary" size="L" style={{ width: '100%' }} label="Save" onClick={props.webhook.onSave} /></MorphDiv>
                <MorphExpand open={props.webhook.status !== 'Off'} style={{ flex: 1 }}><Button variant="outline" size="L" style={{ width: '100%' }} label="Send Test" onClick={props.webhook.onTest} /></MorphExpand>
              </MorphDiv>
            </></MorphExpand>
          </MorphSection>
          {props.settingsExtra}
        </> : null}
        </MorphPageSwap>
      </MorphDiv>
      </MorphRoot>
    </main>
  );
}
