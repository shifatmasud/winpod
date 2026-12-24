import React, { useState } from 'react';
import { Sun, Moon, Check, Circle } from '@phosphor-icons/react';
import Button from './components/core/Button';
import Input from './components/core/Input';
import Toggle from './components/core/Toggle';
import SegmentedTab from './components/core/SegmentedTab';
import { diffusedBorderColor, getBorder1px, getBorder1pxEdge, getShadePalette, glassPointerColors, shadeFonts, shadeTokens, type ShadeResolvedTheme } from './theme';

/* Unified pod UI — byte-identical in DroidPod (fork), WinPod, BrowserPod.
   Layout reuses the current DroidPod app EXACTLY:
   header (icon + name | theme toggle + Home/Settings),
   Home: Paused/Live banner + Resume/Pause, alert banner + Fix,
   Pairing code Copy/New + MCP URL Copy/Share card,
   Access & Protection (clients Revoke All/Revoke, guard toggle,
   control indicator toggle, screenshots row).
   Settings: Network segmented + hostname Save & Restart,
   keep-screen card, notification webhook card, system checks card.
   Shade-DS styling only. No bottom/footer text. */

export type PodClient = { id: string; name: string; meta: string };
export type PodToggleRow = { label: string; body: string; on: boolean; onToggle: () => void };
export type PodCheck = { label: string; ok: boolean; detail?: string; actionLabel?: string; onAction?: () => void };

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
  codeExtra?: React.ReactNode;
  mcpUrl: string;
  urlCopied?: boolean;
  onCopyUrl: () => void;
  onShareUrl: () => void;
  clients: PodClient[];
  onRevoke: (client: PodClient) => void;
  onRevokeAll: () => void;
  guard: PodToggleRow;
  control: PodToggleRow;
  screenshots: { label: string; body: string; actionLabel: string; onAction: () => void };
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
  };
  keepScreen: PodToggleRow;
  webhook: {
    status: string; body: string; url: string; secret: string; apps: string;
    onUrl: (v: string) => void; onSecret: (v: string) => void; onApps: (v: string) => void;
    onSave: () => void; onTest: () => void; note: string;
  };
  checks: PodCheck[];
  settingsExtra?: React.ReactNode;
  setup?: { steps: PodCheck[] };
  debugLog?: string[];
  notice?: string;
  maxWidth?: number;
};

export default function PodShell(props: PodShellProps) {
  const { mode, page, paused } = props;
  const [checksOpen, setChecksOpen] = useState(true);
  const p = getShadePalette(mode);
  const S = shadeTokens.Space, R = shadeTokens.Radius, T = shadeTokens.Type.Readable;
  const card: React.CSSProperties = { background: p.Base.Surface[2], borderRadius: R.XL, padding: S.XL, boxSizing: 'border-box', minWidth: 0, ...getBorder1px(diffusedBorderColor(p.Base.Content[1])) };
  const banner = (tone: 'warning' | 'success'): React.CSSProperties => ({
    background: tone === 'warning' ? p.Warning.Surface[1] : p.Success.Surface[1],
    borderRadius: R.XL, padding: S.XL, boxSizing: 'border-box', minWidth: 0,
    ...getBorder1px(diffusedBorderColor(tone === 'warning' ? p.Warning.Content[1] : p.Success.Content[1], 0.35)),
    display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: S.L,
  });
  const title = (s: string) => <h2 style={{ margin: 0, color: p.Base.Content[1], fontFamily: shadeFonts.Readable, fontSize: T.Title.M.fontSize, fontWeight: T.Title.M.fontWeight, lineHeight: T.Title.M.lineHeight }}>{s}</h2>;
  const body = (s: string) => <p style={{ margin: `${S.XS}px 0 0`, color: p.Base.Content[2], fontFamily: shadeFonts.Readable, fontSize: T.Body.M.fontSize, lineHeight: T.Body.M.lineHeight }}>{s}</p>;
  const label = (s: string) => <span style={{ color: p.Base.Content[2], fontFamily: shadeFonts.Readable, fontSize: T.Label.L.fontSize, fontWeight: T.Label.L.fontWeight, letterSpacing: T.Label.L.letterSpacing }}>{s}</span>;
  const fieldLabel = (s: string) => <div style={{ margin: `${S.L}px 0 ${S.S}px`, color: p.Base.Content[2], fontFamily: shadeFonts.Readable, fontSize: T.Label.L.fontSize, fontWeight: T.Label.L.fontWeight }}>{s}</div>;
  const divider = <div aria-hidden="true" style={{ height: 0, margin: `${S.XL}px 0`, ...getBorder1pxEdge(diffusedBorderColor(p.Base.Content[1]), 'bottom') }} />;
  const textLink = (text: string, onClick: () => void, color: string = p.Focus.Content[1]) => (
    <Button variant="tertiary" size="S" label={text} customColor={color} onClick={onClick}
      style={{ height: 'auto', padding: `${S.S}px ${S.XS}px`, margin: `-${S.S}px 0`, fontFamily: shadeFonts.Readable, fontSize: T.Label.L.fontSize, fontWeight: T.Label.L.fontWeight, whiteSpace: 'nowrap' }} />
  );
  const toggleRow = (r: PodToggleRow) => (
    <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: S.XL }}>
      <div style={{ flex: 1, minWidth: 0 }}><div style={{ color: p.Base.Content[1], fontFamily: shadeFonts.Readable, fontSize: T.Title.S.fontSize, fontWeight: T.Title.S.fontWeight }}>{r.label}</div>{body(r.body)}</div>
      <div style={{ flex: 'none' }}><Toggle ariaLabel={r.label} isOn={r.on} onToggle={r.onToggle} /></div>
    </div>
  );
  const ready = props.checks.filter(c => c.ok).length;

  return (
    <main style={{ WebkitTapHighlightColor: 'transparent', minHeight: '100dvh', background: p.Base.Surface[1], color: p.Base.Content[1], fontFamily: shadeFonts.Readable, padding: S.L, boxSizing: 'border-box' }}>
      <div style={{ maxWidth: props.maxWidth ?? 720, width: '100%', margin: '0 auto', display: 'grid', gridTemplateColumns: 'minmax(0, 1fr)', gap: S.L, boxSizing: 'border-box' }}>
        <header style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', gap: S.S, padding: `${S.S}px 0` }}>
          <div style={{ display: 'flex', alignItems: 'center', gap: S.S, minWidth: 0 }}>
            <div style={{ flex: 'none', display: 'flex' }}>{props.icon}</div>
            <h1 style={{ margin: 0, fontSize: T.Title.M.fontSize, lineHeight: T.Title.M.lineHeight, fontWeight: T.Title.M.fontWeight, whiteSpace: 'nowrap' }}>{props.name}</h1>
          </div>
          <div style={{ display: 'flex', alignItems: 'center', gap: S.S }}>
            <div style={{ flex: 'none' }}><Button variant="secondary" size="M" style={{ width: S['3XL'], height: S['3XL'], flex: 'none' }} aria-label={mode === 'dark' ? 'Switch to light theme' : 'Switch to dark theme'}
              icon={mode === 'dark' ? <Sun size={S.L + S.XS} weight="bold" /> : <Moon size={S.L + S.XS} weight="bold" />} onClick={props.onToggleMode} /></div>
            <div style={{ width: `min(${S['9XL'] + S['5XL']}px, calc(100vw - ${S['9XL'] + S['5XL'] + S['3XL'] + S.XL + S.L + S.XS}px))`, flex: 'none' }}>
              <SegmentedTab ariaLabel={`${props.name} pages`} layoutId="pod-pages" activeTab={page} onTabClick={props.onPage}
                tabs={[{ id: 'home', title: 'Home' }, { id: 'settings', title: 'Settings' }]} />
            </div>
          </div>
        </header>

        {props.notice && <div role="status" style={{ ...card, padding: S.L, background: p.Success.Surface[1], color: p.Success.Content[1], fontSize: T.Body.M.fontSize }}>{props.notice}</div>}

        {page === 'home' && <>
          {props.setup && props.setup.steps.some(c => !c.ok) && <section style={card} aria-label="Finish setup">
            <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>{title('Finish setup')}{label(`${props.setup.steps.filter(c=>c.ok).length} of ${props.setup.steps.length} ready`)}</div>
            <div style={{ display: 'grid', gap: S.L, marginTop: S.XL }}>
              {props.setup.steps.map(c => <div key={c.label} style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: S.L }}>
                <div style={{ display: 'flex', alignItems: 'center', gap: S.M, minWidth: 0 }}>
                  {c.ok ? <span aria-hidden="true" style={{ flex: 'none', width: S.XL+S.XS, height: S.XL+S.XS, borderRadius: R.Full, background: p.Success.Content[1], color: p.Base.Surface[1], display: 'flex', alignItems: 'center', justifyContent: 'center' }}><Check size={S.L} weight="bold" /></span>
                  : <Circle size={S.XL+S.XS} weight="bold" color={p.Warning.Content[1]} />}
                  <div><div style={{ fontSize: T.Body.L.fontSize }}>{c.label}</div>{!c.ok && c.detail && body(c.detail)}</div>
                </div>
                {!c.ok && c.actionLabel && c.onAction && <div style={{ flex: 'none' }}><Button variant="secondary" size="L" label={c.actionLabel} onClick={c.onAction} /></div>}
              </div>)}
            </div>
          </section>}
          <section style={banner(paused || props.offline ? 'warning' : 'success')} aria-label="Status">
            <div>
              <div style={{ display: 'flex', alignItems: 'center', gap: S.S, flexWrap: 'nowrap', whiteSpace: 'nowrap' }}>
                <span aria-hidden="true" style={{ flex: 'none', width: S.S, height: S.S, borderRadius: R.Full, background: paused || props.offline ? p.Warning.Content[1] : p.Success.Content[1] }} />
                <span style={{ color: paused || props.offline ? p.Warning.Content[1] : p.Success.Content[1], fontSize: T.Title.M.fontSize, fontWeight: T.Title.M.fontWeight }}>{paused ? 'Paused' : props.offline ? 'Offline' : 'Live'}</span>
              </div>
              {body(props.pauseBody)}
            </div>
            <div style={{ flex: 'none' }}><Button variant="primary" size="L" label={paused ? 'Resume' : 'Pause'} onClick={props.onPauseToggle} /></div>
          </section>

          {props.alert && !(props.setup && props.setup.steps.some(c => !c.ok)) && <section style={banner('warning')} aria-label="Needs attention">
            <span style={{ color: p.Warning.Content[1], fontSize: T.Body.L.fontSize }}>{props.alert.text}</span>
            <div style={{ flex: 'none' }}><Button variant="secondary" size="L" label={props.alert.actionLabel} onClick={props.alert.onAction} /></div>
          </section>}

          <section style={card} aria-label="Pairing">
            <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: S.L }}>
              {label('Pairing code')}
              <div style={{ display: 'flex', gap: S.XL }}>
                {textLink(props.codeCopied ? 'Copied' : 'Copy', props.onCopyCode)}
                {textLink(props.newCodeLabel ?? 'New', props.onNewCode)}
              </div>
            </div>
            <div style={{ fontFamily: shadeFonts.Readable, fontSize: S['3XL'], lineHeight: `${S['5XL']}px`, fontWeight: T.Title.M.fontWeight, letterSpacing: S.S, color: p.Base.Content[1], margin: `${S.M}px 0 ${S.S}px` }}>{props.pairingCode}</div>
            {body(props.pairingHelper)}
            {props.codeExtra}
            {divider}
            <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: S.L }}>
              {label('MCP URL')}
              <div style={{ display: 'flex', gap: S.XL }}>
                {textLink(props.urlCopied ? 'Copied' : 'Copy', props.onCopyUrl)}
                {textLink('Share', props.onShareUrl)}
              </div>
            </div>
            <div style={{ fontFamily: shadeFonts.Data, fontSize: T.Body.M.fontSize, marginTop: S.M, overflowWrap: 'anywhere' }}>{props.mcpUrl}</div>
          </section>

          <section style={card} aria-label="Access and protection">
            {title('Access & Protection')}
            <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: S.L, marginTop: S.XL }}>
              <div>
                <div style={{ fontSize: T.Title.S.fontSize, fontWeight: T.Title.S.fontWeight }}>Connected clients</div>
                {body(`${props.clients.length} connected`)}
              </div>
              {props.clients.length > 0 && <div style={{ flex: 'none' }}><Button variant="destructive" size="M" label="Revoke All" onClick={props.onRevokeAll} /></div>}
            </div>
            {props.clients.length > 0 && <div style={{ marginTop: S.L, background: p.Base.Surface[1], borderRadius: R.L, padding: `0 ${S.L}px`, ...getBorder1px(diffusedBorderColor(p.Base.Content[1])) }}>
              {props.clients.map((c, i) => (
                <div key={c.id} style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: S.L, padding: `${S.L}px 0`, ...(i > 0 ? getBorder1pxEdge(diffusedBorderColor(p.Base.Content[1]), 'top') : {}) }}>
                  <div style={{ minWidth: 0 }}>
                    <div style={{ fontSize: T.Body.L.fontSize }}>{c.name}</div>
                    <div style={{ color: p.Base.Content[2], fontSize: T.Body.S.fontSize, marginTop: S.XS }}>{c.meta}</div>
                  </div>
                  {textLink('Revoke', () => props.onRevoke(c), p.Error.Content[1])}
                </div>
              ))}
            </div>}
            {divider}
            {toggleRow(props.guard)}
            {divider}
            {toggleRow(props.control)}
            {divider}
            <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: S.XL }}>
              <div style={{ flex: 1, minWidth: 0 }}>
                <div style={{ fontSize: T.Title.S.fontSize, fontWeight: T.Title.S.fontWeight }}>{props.screenshots.label}</div>
                {body(props.screenshots.body)}
              </div>
              <div style={{ flex: 'none' }}><Button variant="primary" size="L" label={props.screenshots.actionLabel} onClick={props.screenshots.onAction} /></div>
            </div>
          </section>
          {props.homeExtra}
        </>}

        {page === 'settings' && <>
          <section style={card} aria-label="Network">
            {title('Network')}
            <div style={{ marginTop: S.L }}>
              <SegmentedTab ariaLabel="Network" layoutId="pod-network" activeTab={props.network.value} onTabClick={props.network.onChange} tabs={props.network.options} />
            </div>
            <div style={{ marginTop: S.M }}>{body(props.network.helper)}</div>
            {divider}
            {fieldLabel(props.network.hostnameLabel)}
            <div style={{ display: 'flex', gap: S.M, alignItems: 'stretch' }}>
              <div style={{ flex: 1, minWidth: 0 }}>
                <Input style={{ boxSizing: 'border-box' }} ariaLabel={props.network.hostnameLabel} value={props.network.hostname} onChange={e => props.network.onHostname(e.target.value)} />
              </div>
              <div style={{ flex: 'none' }}><Button variant="primary" size="M" label="Save & Restart" onClick={props.network.onSaveHostname} /></div>
            </div>
          </section>

          <section style={card} aria-label={props.keepScreen.label}>{toggleRow(props.keepScreen)}</section>

          <section style={card} aria-label="Notification webhook">
            <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: S.L }}>
              {title('Notification webhook')}{label(props.webhook.status)}
            </div>
            {body(props.webhook.body)}
            {fieldLabel('Webhook URL')}
            <Input style={{ boxSizing: 'border-box' }} ariaLabel="Webhook URL" value={props.webhook.url} placeholder="https://example.com/hook" onChange={e => props.webhook.onUrl(e.target.value)} />
            {fieldLabel('Signing secret (optional)')}
            <Input style={{ boxSizing: 'border-box' }} ariaLabel="Signing secret" type="password" value={props.webhook.secret} placeholder="Signs each delivery with HMAC-SHA256" onChange={e => props.webhook.onSecret(e.target.value)} />
            {fieldLabel('Apps filter (optional)')}
            <Input style={{ boxSizing: 'border-box' }} ariaLabel="Apps filter" value={props.webhook.apps} placeholder="com.whatsapp, com.kakao.talk" onChange={e => props.webhook.onApps(e.target.value)} />
            <div style={{ marginTop: S.S }}>{body('Leave blank to send every app allowed by Sensitive App Guard.')}</div>
            <div style={{ display: 'flex', gap: S.M, marginTop: S.L }}>
              <div style={{ flex: 1 }}><Button variant="secondary" size="L" style={{ width: '100%' }} label="Save" onClick={props.webhook.onSave} /></div>
              <div style={{ flex: 1 }}><Button variant="secondary" size="L" style={{ width: '100%' }} label="Send Test" onClick={props.webhook.onTest} /></div>
            </div>
            <div style={{ marginTop: S.M }}>{body(props.webhook.note)}</div>
          </section>

          <section style={card} aria-label="System checks">
            <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: S.L }}>
              {title('System checks')}
              {textLink(`${ready}/${props.checks.length} ready · ${checksOpen ? 'Hide' : 'Show'}`, () => setChecksOpen(!checksOpen), ready === props.checks.length ? p.Success.Content[1] : p.Warning.Content[1])}
            </div>
            {checksOpen && <div style={{ display: 'grid', gap: S.L, marginTop: S.XL }}>
              {props.checks.map(c => c.ok ? (
                <div key={c.label} style={{ display: 'flex', alignItems: 'center', gap: S.M }}>
                  <span aria-hidden="true" style={{ flex: 'none', width: S.XL + S.XS, height: S.XL + S.XS, borderRadius: R.Full, background: p.Success.Content[1], color: p.Base.Surface[1], display: 'flex', alignItems: 'center', justifyContent: 'center' }}>
                    <Check size={S.L} weight="bold" />
                  </span>
                  <span style={{ color: p.Base.Content[2], fontSize: T.Body.L.fontSize }}>{c.label}</span>
                </div>
              ) : (
                <div key={c.label} style={{ background: p.Base.Surface[1], borderRadius: R.L, padding: S.L, ...getBorder1px(diffusedBorderColor(p.Base.Content[1])) }}>
                  <div style={{ display: 'flex', alignItems: 'center', gap: S.M }}>
                    <Circle size={S.XL + S.XS} weight="bold" color={p.Success.Content[1]} />
                    <span style={{ fontSize: T.Body.L.fontSize }}>{c.label}</span>
                  </div>
                  {c.detail && <div style={{ marginLeft: S['3XL'] }}>{body(c.detail)}</div>}
                  {c.actionLabel && c.onAction && <div style={{ margin: `${S.L}px 0 0 ${S['3XL']}px` }}>
                    <Button variant="secondary" size="L" label={c.actionLabel} onClick={c.onAction} />
                  </div>}
                </div>
              ))}
            </div>}
          </section>
          <section style={card} aria-label="Debug console">
            <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>{title('Debug console')}
              <svg width={S.XL + S.XS} height={S.XL + S.XS} viewBox="0 0 28 28" aria-label="Agent pointer" role="img"><defs><linearGradient id="pod-pointer-glass" x1="0" y1="0" x2="1" y2="1"><stop offset="0" stopColor={glassPointerColors.Highlight} stopOpacity=".95"/><stop offset=".55" stopColor={glassPointerColors.Mid} stopOpacity=".72"/><stop offset="1" stopColor={glassPointerColors.Low} stopOpacity=".58"/></linearGradient><filter id="pod-pointer-blur" x="-40%" y="-40%" width="180%" height="180%"><feGaussianBlur stdDeviation="1.6"/></filter></defs><path d="M6 3 L22 14 L15 16 L18 23 L14.5 25 L11.5 18 L6 22 Z" fill="url(#pod-pointer-glass)" style={{ backdropFilter: `blur(${S.XS + S['2XS']}px)` }} /><path d="M6 3 L22 14 L15 16 L18 23 L14.5 25 L11.5 18 L6 22 Z" fill="none" stroke={glassPointerColors.Stroke} strokeOpacity=".55" strokeWidth="3" filter="url(#pod-pointer-blur)" clipPath={`inset(0 round ${R.S}px)`} /></svg>
            </div>
            {body('Status, checks and recent tool outcomes. Typed text and secrets are never shown.')}
            <pre style={{ margin: `${S.L}px 0 0`, padding: S.L, borderRadius: R.L, background: p.Base.Surface[1], color: p.Base.Content[2], fontFamily: shadeFonts.Data, fontSize: T.Body.S.fontSize, lineHeight: T.Body.M.lineHeight, whiteSpace: 'pre-wrap', overflowWrap: 'anywhere', maxHeight: S['13XL'] - S.L, overflow: 'auto' }}>{(props.debugLog?.length ? props.debugLog : ['No debug events yet.']).join('\n')}</pre>
          </section>
          {props.settingsExtra}
        </>}
      </div>
    </main>
  );
}
