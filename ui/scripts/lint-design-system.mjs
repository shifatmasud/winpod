#!/usr/bin/env node
/**
 * Shade-DS design-system lint for the WinPod owner UI (ui/).
 *
 * Fails (exit 1) on hardcoded design values outside the token files:
 *   1. colors      hex / rgb() / hsl() / named CSS colors
 *   2. borders     plain CSS border / borderWidth / borderStyle /
 *                  borderColor / outline, except `none`/`0` resets.
 *                  Borders must use Theme.tsx getBorder1px /
 *                  getBorder1pxEdge / getOutline2px (custom 1px
 *                  box-shadow technique, never a plain CSS border).
 *   3. spacing     px/rem/em literals (except 0) and non-zero numeric
 *                  literals for margin/padding/gap/width/height/
 *                  fontSize/borderRadius/letterSpacing/inset/etc.
 *                  Use shadeTokens.Space/Radius/Type/Height (theme.ts)
 *                  or the theme-shim equivalents in core components.
 *   4. raw controls <button>/<input> outside src/components/core/**
 *                  (the reusable Shade-DS primitives define them once;
 *                  pages/shells must reuse Button/Input/Toggle/
 *                  SegmentedTab). <select>/<textarea> anywhere: add a
 *                  core component first, never a one-off raw control.
 *   5. fonts       literal fontFamily values (use shadeFonts tokens).
 *   6. motion      literal ease arrays / cubic-bezier / non-zero numeric
 *                  duration (use shadeEase / shadeStateLayerTransition:
 *                  StateLayer hover is 300ms ease-out grow, ease-in shrink).
 *   7. tap color   -webkit-tap-highlight-color must be transparent.
 *   8. proximity   in PodShell/App, XL is card padding + between-card
 *                  gap only: no flex gap / marginTop / divider margin
 *                  at XL (within group XS/S, between groups L,
 *                  between cards XL — never inverted). Paired actions
 *                  (actionRow/splitRow) hug at S, DroidPod parity.
 *
 * Narrow exceptions (documented, not loopholes):
 *   - RippleLayer's animated borderWidth/borderStyle/borderColor ring is
 *     the exact Shade-DS motion primitive (a growing ring, not a static
 *     border); static borders elsewhere still fail.
 *   - outline: var(--shade-outline-*) is the getOutline2px token.
 *   - HTML pre-JS background hex only when it equals a theme.ts token
 *     (same rule as meta theme-color).
 *
 * Token files (the only place raw values may live):
 *   src/theme.ts, src/components/core/sub-components/theme-shim.ts
 * HTML entry may carry a meta theme-color hex only when that exact
 * value exists in theme.ts (pre-JS browser chrome).
 *
 * Run: npm run lint:ds   (also wired into CI's ui job)
 * Self-test: node scripts/lint-design-system.mjs --self-test
 */
import { readFileSync, readdirSync, statSync } from 'node:fs';
import { join, relative, sep } from 'node:path';
import { fileURLToPath } from 'node:url';

const root = join(fileURLToPath(new URL('.', import.meta.url)), '..');
const TOKEN_FILES = new Set([
  'src/theme.ts',
  'src/components/core/sub-components/theme-shim.ts',
]);
const NAMED_COLORS = [
  'white', 'black', 'red', 'blue', 'green', 'yellow', 'purple',
  'orange', 'pink', 'gray', 'grey', 'brown', 'cyan', 'magenta',
];
const SPACING_PROPS = [
  'margin', 'marginTop', 'marginRight', 'marginBottom', 'marginLeft',
  'padding', 'paddingTop', 'paddingRight', 'paddingBottom', 'paddingLeft',
  'gap', 'rowGap', 'columnGap',
  'width', 'height', 'minWidth', 'maxWidth', 'minHeight', 'maxHeight',
  'fontSize', 'lineHeight', 'letterSpacing', 'fontWeight',
  'borderRadius', 'top', 'left', 'right', 'bottom', 'inset', 'flexBasis',
];

/** Blank out comments, preserving line numbers and string contents. */
function stripComments(src) {
  let out = '';
  let i = 0;
  let state = 'code';
  while (i < src.length) {
    const c = src[i];
    const n = src[i + 1] ?? '';
    if (state === 'code') {
      if (c === '/' && n === '/') { state = 'line'; out += '  '; i += 2; }
      else if (c === '/' && n === '*') { state = 'block'; out += '  '; i += 2; }
      else if (c === "'") { state = 'sq'; out += c; i += 1; }
      else if (c === '"') { state = 'dq'; out += c; i += 1; }
      else if (c === '`') { state = 'tpl'; out += c; i += 1; }
      else { out += c; i += 1; }
    } else if (state === 'line') {
      if (c === '\n') { state = 'code'; out += c; } else out += ' ';
      i += 1;
    } else if (state === 'block') {
      if (c === '*' && n === '/') { state = 'code'; out += '  '; i += 2; }
      else { out += c === '\n' ? '\n' : ' '; i += 1; }
    } else {
      out += c;
      if (c === '\\') { out += n; i += 2; continue; }
      if ((state === 'sq' && c === "'") || (state === 'dq' && c === '"') ||
          (state === 'tpl' && c === '`')) state = 'code';
      if (c === '\n' && state !== 'tpl') state = 'code';
      i += 1;
    }
  }
  return out;
}

export function lintSource(rawSrc, relPath, tokenHexes = new Set()) {
  const violations = [];
  if (TOKEN_FILES.has(relPath)) return violations;
  const src = stripComments(rawSrc);
  const lines = src.split('\n');
  const isCore = relPath.startsWith('src/components/core/');
  const isHtml = relPath.endsWith('.html');
  const push = (line, rule, text) =>
    violations.push({ file: relPath, line, rule, text: text.trim().slice(0, 160) });

  lines.forEach((text, idx) => {
    const line = idx + 1;
    for (const m of text.matchAll(/#[0-9a-fA-F]{3,8}\b/g)) {
      const allowedMeta = isHtml && tokenHexes.has(m[0].toLowerCase()) &&
        (/name="theme-color"/.test(text) || /background\s*:/.test(text));
      if (!allowedMeta) push(line, 'hardcoded-color', `${m[0]} — use a shadeTokens color token`);
    }
    if (/\b(?:rgba?|hsla?)\s*\(/.test(text)) {
      push(line, 'hardcoded-color', 'rgb()/hsl() literal — use a shadeTokens color token');
    }
    const named = new RegExp(
      `(?:color|background|backgroundColor|fill|stroke|borderColor)\\s*:\\s*['"](${NAMED_COLORS.join('|')})['"]`);
    if (named.test(text)) push(line, 'hardcoded-color', 'named CSS color — use a shadeTokens color token');

    const borderDecl = text.match(
      /\b(border|borderTop|borderRight|borderBottom|borderLeft|borderWidth|borderStyle|borderColor|outline)\s*:\s*([^,}\n]+)/);
    if (borderDecl) {
      const value = borderDecl[2].trim();
      const isRippleRing = relPath.endsWith('sub-components/RippleLayer.tsx') &&
        ['borderWidth', 'borderStyle', 'borderColor'].includes(borderDecl[1]);
      const isOutlineToken = borderDecl[1] === 'outline' && /^var\(--shade-outline-/.test(value);
      const isReset = isRippleRing || isOutlineToken || /^['"]?(none|0)['"]?$/.test(value) || value === '0';
      if (!isReset) {
        push(line, 'plain-border',
          `${borderDecl[1]}: ${value} — use getBorder1px/getBorder1pxEdge/getOutline2px`);
      }
    }
    if (isHtml && /\bborder\s*:\s*(?!none\b|0\b)/.test(text)) {
      push(line, 'plain-border', 'plain CSS border in HTML entry');
    }

    const noVars = text.replace(/var\(--[\w-]+\)/g, 'var(--token)');
    for (const m of noVars.matchAll(/(?<![\w$.])(\d+(?:\.\d+)?)(px|rem|em)\b/g)) {
      if (Number(m[1]) !== 0) {
        push(line, 'hardcoded-spacing', `${m[0]} — use shadeTokens.Space/Radius/Type`);
      }
    }
    const propRe = new RegExp(
      `\\b(${SPACING_PROPS.join('|')})\\s*:\\s*(-?\\d+(?:\\.\\d+)?)\\b`, 'g');
    for (const m of text.matchAll(propRe)) {
      if (Number(m[2]) !== 0) {
        push(line, 'hardcoded-spacing', `${m[1]}: ${m[2]} — use a shadeTokens token`);
      }
    }
    for (const m of text.matchAll(/\b(width|height|size)=\{(\d+(?:\.\d+)?)\}/g)) {
      if (Number(m[2]) !== 0) {
        push(line, 'hardcoded-spacing', `${m[1]}={${m[2]}} — use a shadeTokens token`);
      }
    }

    for (const m of text.matchAll(/<(button|input|select|textarea)\b/g)) {
      if ((m[1] === 'button' || m[1] === 'input') && isCore) continue;
      push(line, 'raw-control',
        `<${m[1]}> — reuse the Shade-DS core component (Button/Input/Toggle/SegmentedTab)`);
    }

    const font = text.match(/\bfontFamily\s*:\s*['"]([^'"]+)['"]/);
    if (font && !/inherit/.test(font[1])) {
      push(line, 'hardcoded-font', `fontFamily: '${font[1]}' — use shadeFonts tokens`);
    }

    if (/\bease\s*:\s*\[/.test(text) || /cubic-bezier\s*\(/.test(text)) {
      push(line, 'hardcoded-motion', 'literal ease — use shadeEase / shadeStateLayerTransition (300ms ease-out grow, ease-in shrink)');
    }
    const dur = text.match(/\bduration\s*:\s*(0\.\d+|\d+\.\d+)\b/);
    if (dur && Number(dur[1]) !== 0) {
      push(line, 'hardcoded-motion', `duration: ${dur[1]} — use shadeTokens.Time / shadeStateLayerTransition`);
    }
    if ((relPath === 'src/PodShell.tsx' || relPath === 'src/App.tsx') &&
        (/display:\s*'flex'[^}]*gap:\s*S\.XL\b/.test(text) ||
         /marginTop:\s*S\.XL\b/.test(text) ||
         /margin:\s*`\$\{S\.XL\}px 0`/.test(text))) {
      push(line, 'proximity-inversion',
        'XL inside a card — proximity scale is within XS/S, between groups L, between cards XL');
    }
    // DroidPod parity: paired actions (actionRow) and split rows hug
    // at S, tighter than unrelated header controls (M).
    if (relPath === 'src/App.tsx' &&
        /const (actionRow|splitRow)\b[^;]*gap:\s*S\.(M|L|XL)\b/.test(text)) {
      push(line, 'proximity-inversion',
        'paired actions/split row wider than S — DroidPod standard hugs at S (within-group)');
    }
    if (/-webkit-tap-highlight-color\s*:\s*(?!\s*transparent\b)/.test(text) ||
        /WebkitTapHighlightColor\s*:\s*['"](?!transparent['"])/.test(text)) {
      push(line, 'tap-color', '-webkit-tap-highlight-color must be transparent (no tap color)');
    }
  });
  return violations;
}

function collect(dir, acc = []) {
  for (const name of readdirSync(dir)) {
    const p = join(dir, name);
    if (statSync(p).isDirectory()) collect(p, acc);
    else if (/\.(ts|tsx|css)$/.test(name)) acc.push(p);
  }
  return acc;
}

function selfTest() {
  const bad = [
    "const a = <button style={{ color: '#fff', padding: '10px 14px', border: '1px solid red', fontSize: 14 }}>x</button>;",
    "const b = <input style={{ marginTop: 8 }} />;",
    "const c = { background: 'rgb(1,2,3)', width: 720, fontFamily: 'system-ui' };",
    "const d = { transition: { duration: 0.3, ease: [0.22, 1, 0.36, 1] } };",
    "const e = { WebkitTapHighlightColor: 'rgba(0,0,0,0.2)' };",
    "const f = <div style={{ display: 'flex', gap: S.XL, marginTop: S.XL }} />;",
    "const actionRow = { display: 'flex', gap: S.M, flexWrap: 'wrap' };",
  ].join('\n');
  const found = lintSource(bad, 'src/App.tsx');
  const rules = new Set(found.map((v) => v.rule));
  const need = ['hardcoded-color', 'plain-border', 'hardcoded-spacing', 'raw-control', 'hardcoded-font', 'hardcoded-motion', 'tap-color', 'proximity-inversion'];
  const missing = need.filter((r) => !rules.has(r));
  const clean = lintSource(
    "const ok = <Button label='x' style={{ padding: S.XL, ...getBorder1px(c), border: 'none', margin: 0, WebkitTapHighlightColor: 'transparent' }} transition={shadeStateLayerTransition.Grow} />;",
    'src/App.tsx');
  if (missing.length || clean.length) {
    console.error('lint self-test FAILED', { missing, clean });
    process.exit(1);
  }
  console.log(`lint self-test ok (${found.length} seeded violations caught, clean sample passes)`);
}

if (process.argv.includes('--self-test')) {
  selfTest();
} else {
  const themeSrc = readFileSync(join(root, 'src/theme.ts'), 'utf8');
  const tokenHexes = new Set(
    [...themeSrc.matchAll(/#[0-9a-fA-F]{3,8}\b/g)].map((m) => m[0].toLowerCase()));
  const files = [...collect(join(root, 'src')), ...['index.html'].map((f) => join(root, f))];
  let all = [];
  for (const file of files) {
    const rel = relative(root, file).split(sep).join('/');
    all = all.concat(lintSource(readFileSync(file, 'utf8'), rel, tokenHexes));
  }
  if (all.length) {
    console.error(`Shade-DS lint: ${all.length} violation(s)\n`);
    for (const v of all) console.error(`${v.file}:${v.line} [${v.rule}] ${v.text}`);
    console.error('\nFix by reusing Shade-DS tokens/components (src/theme.ts, src/components/core/*).');
    process.exit(1);
  }
  console.log(`Shade-DS lint ok: 0 violations in ${files.length} UI files`);
}
