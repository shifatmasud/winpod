/**
 * Shade-DS light & dark tokens — single source of truth for Starfall Agent.
 * Source: https://github.com/shifatmasud/Shade-DS/blob/main/Theme.tsx (MIT, Shifat Masud)
 *
 * Base Units: Space = 4, Radius = 4, Time = 100.
 * Zero invented tokens: every light and dark color, spacing, radius, height,
 * opacity, time, and type value below comes verbatim from Shade-DS Theme.tsx.
 * Deliberate overrides (documented in AGY-UI-DESIGN.md):
 * - Effect.Shadow.Drop.1/2/3 and Effect.Shadow.Inset.1 are set to "none"
 *   per standing rule: no drop shadow ever on idle state.
 * - The getBorder1px / getBorder1pxEdge box-shadow technique is the custom
 *   Shade-DS border system (zero plain CSS `border:` declarations).
 */

export type ShadeThemeMode = "system" | "light" | "dark";
export type ShadeResolvedTheme = "light" | "dark";

export const shadeBaseUnits = {
  Space: 4,
  Radius: 4,
  Time: 100,
} as const;

/** Shared motion eases (StateLayer grow = ease-out, shrink = ease-in). */
export const shadeEase = {
  Out: [0.22, 1, 0.36, 1],
  In: [0.4, 0, 1, 1],
  Menu: [0.23, 1, 0.32, 1],
  Check: [0.16, 1, 0.3, 1],
} as const;

export const shadeFonts = {
  Readable: "'Inter', system-ui, -apple-system, BlinkMacSystemFont, sans-serif",
  Display: "'Bebas Neue', 'Inter', system-ui, sans-serif",
  Quote: "'Cause', 'Inter', system-ui, sans-serif",
  Data: "'JetBrains Mono', ui-monospace, monospace",
} as const;

const hexToRgba = (hex: string, alpha: number): string => {
  const clean = hex.replace("#", "");
  const r = Number.parseInt(clean.slice(0, 2), 16);
  const g = Number.parseInt(clean.slice(2, 4), 16);
  const b = Number.parseInt(clean.slice(4, 6), 16);
  return `rgba(${r}, ${g}, ${b}, ${alpha})`;
};

/** Exact Shade-DS Theme.tsx custom 1px border technique (zero CSS border). */
export const getBorder1px = (color: string) => ({
  border: "none" as const,
  boxShadow: `0 0 1px 0px ${color}, inset 0 0 1px 0px ${color}`,
});

export type BorderEdge = "top" | "right" | "bottom" | "left";

/** Single-edge variant of exact Shade-DS getBorder1px technique (zero corner/side bleed, zero CSS border). */
export const getBorder1pxEdge = (color: string, edge: BorderEdge) => {
  const shadows: Record<BorderEdge, string> = {
    top: `0 -2px 1px -1px ${color}, inset 0 2px 1px -1px ${color}`,
    right: `2px 0 1px -1px ${color}, inset -2px 0 1px -1px ${color}`,
    bottom: `0 2px 1px -1px ${color}, inset 0 -2px 1px -1px ${color}`,
    left: `-2px 0 1px -1px ${color}, inset 2px 0 1px -1px ${color}`,
  };
  return {
    border: "none" as const,
    boxShadow: shadows[edge],
  };
};

/** Exact Shade-DS Theme.tsx 2px inner focus outline helper. */
export const getOutline2px = (color: string) => ({
  border: "none" as const,
  outline: `2px solid ${color}`,
  outlineOffset: "-2px",
});

/** Preserved Starfall Gemini voice beam palette (standing exception in repo). */
export const geminiBeamColors = {
  red: "#FF958A",
  blue: "#85BDFF",
  blueLight: "#A6D1FF",
  green: "#5FF0A7",
  yellow: "#FFF272",
} as const;

/** Same Gemini hues at full vibrancy for PBR glass (banner + 3D loader);
    pastel beam tokens read washed out through transmission. */
export const geminiSaturatedColors = {
  red: "#ff2e1f",
  blue: "#0047ff",
  green: "#00d95f",
  yellow: "#ffc400",
} as const;

/** Exact lightThemeColors from shifatmasud/Shade-DS/blob/main/Theme.tsx */
export const shadeLightColors = {
  Base: {
    Surface: { 1: "#FFFFFF", 2: "#F5F5F5", 3: "#EEEEEE" },
    Content: { 1: "#111111", 2: "#555555", 3: "#888888" },
  },
  Accent: {
    Surface: { 1: "#0f0f0f" },
    Content: { 1: "#f0f0f0" },
  },
  Success: { Surface: { 1: "#E6F4EA" }, Content: { 1: "#137333" } },
  Warning: { Surface: { 1: "#FFF8E1" }, Content: { 1: "#935200" } },
  Error: { Surface: { 1: "#FBEAEB" }, Content: { 1: "#C5221F" } },
  Focus: { Surface: { 1: "#E3F2FD" }, Content: { 1: "#1565C0" } },
  Active: { Surface: { 1: "#F3E5F5" }, Content: { 1: "#6A1B9A" } },
} as const;

/** Shade-DS darkThemeColors; page Surface 1 = pod app-icon dark bg (#0A0C0F) */
export const podIconDarkBg = "#0A0C0F";
export const shadeDarkColors = {
  Base: {
    Surface: { 1: podIconDarkBg, 2: "#1E1E1E", 3: "#333333" },
    Content: { 1: "#E0E0E0", 2: "#AAAAAA", 3: "#777777" },
  },
  Accent: {
    Surface: { 1: "#f0f0f0" },
    Content: { 1: "#0f0f0f" },
  },
  Success: { Surface: { 1: "#032a1d" }, Content: { 1: "#6DD78C" } },
  Warning: { Surface: { 1: "#2c1f04" }, Content: { 1: "#FF9800" } },
  Error: { Surface: { 1: "#281718" }, Content: { 1: "#FF453A" } },
  Focus: { Surface: { 1: "#0D1B2A" }, Content: { 1: "#64B5F6" } },
  Active: { Surface: { 1: "#1C062E" }, Content: { 1: "#D9A7F7" } },
} as const;

const shadeSharedTokens = {
  BaseUnits: shadeBaseUnits,
  Drop: { 1: "none", 2: "none", 3: "none" },
  Inset: { 1: "none" },
  Space: {
    "2XS": 2, XS: 4, S: 8, M: 12, L: 16, XL: 24,
    "2XL": 32, "3XL": 40, "4XL": 44, "5XL": 48, "6XL": 56, "7XL": 64,
    "8XL": 80, "9XL": 100, "10XL": 120, "11XL": 148, "12XL": 200, "13XL": 280, "14XL": 400,
    Panel: { Width: 400, Height: 600 },
  },
  Radius: { S: 4, M: 8, L: 12, XL: 16, Full: 9999 },
  Time: {
    "1x": 100, "2x": 200, "3x": 300, "4x": 400,
    Subtle: { 1: 150, 2: 250 },
  },
  Opacity: {
    Subtle: 0.1, Light: 0.2, Medium: 0.5, High: 0.8,
    Disabled: 0.4, Hover: 0.08, Pressed: 0.12,
  },
  Height: { XS: 32, S: 40, M: 44, L: 56, XL: 64, Half: 180 },
  Font: shadeFonts,
  Type: {
    Readable: {
      Title: {
        L: { fontSize: 22, lineHeight: "28px", fontWeight: 600, letterSpacing: "0em", fontFamily: shadeFonts.Readable },
        M: { fontSize: 16, lineHeight: "24px", fontWeight: 600, letterSpacing: "0em", fontFamily: shadeFonts.Readable },
        S: { fontSize: 14, lineHeight: "20px", fontWeight: 600, letterSpacing: "0em", fontFamily: shadeFonts.Readable },
      },
      Body: {
        L: { fontSize: 16, lineHeight: "24px", fontWeight: 400, letterSpacing: "0.01em", fontFamily: shadeFonts.Readable },
        M: { fontSize: 14, lineHeight: "20px", fontWeight: 400, letterSpacing: "0.01em", fontFamily: shadeFonts.Readable },
        S: { fontSize: 12, lineHeight: "16px", fontWeight: 400, letterSpacing: "0.01em", fontFamily: shadeFonts.Readable },
      },
      Label: {
        L: { fontSize: 14, lineHeight: "20px", fontWeight: 500, letterSpacing: "0.02em", fontFamily: shadeFonts.Readable },
        M: { fontSize: 12, lineHeight: "16px", fontWeight: 500, letterSpacing: "0.02em", fontFamily: shadeFonts.Readable },
        S: { fontSize: 11, lineHeight: "16px", fontWeight: 500, letterSpacing: "0.02em", fontFamily: shadeFonts.Readable },
      },
    },
    Expressive: {
      Display: {
        L: { fontSize: 52, lineHeight: "52px", fontWeight: 400, letterSpacing: "-0.02em", fontFamily: shadeFonts.Display },
        L_Mobile: { fontSize: 48, lineHeight: "52px", fontWeight: 400, letterSpacing: "-0.02em", fontFamily: shadeFonts.Display },
        M: { fontSize: 40, lineHeight: "40px", fontWeight: 400, letterSpacing: "-0.02em", fontFamily: shadeFonts.Display },
        S: { fontSize: 36, lineHeight: "36px", fontWeight: 400, letterSpacing: "-0.02em", fontFamily: shadeFonts.Display },
      },
      Headline: {
        L: { fontSize: 32, lineHeight: "32px", fontWeight: 400, letterSpacing: "0em", fontFamily: shadeFonts.Display },
        M: { fontSize: 28, lineHeight: "28px", fontWeight: 400, letterSpacing: "0em", fontFamily: shadeFonts.Display },
        S: { fontSize: 24, lineHeight: "24px", fontWeight: 400, letterSpacing: "0em", fontFamily: shadeFonts.Display },
      },
      Quote: { fontSize: 24, lineHeight: "24px", fontWeight: 400, letterSpacing: "0.01em", fontFamily: shadeFonts.Quote },
      Data: { fontSize: 12, lineHeight: "12px", fontWeight: 400, letterSpacing: "0.03em", fontFamily: shadeFonts.Data },
    },
  },
  Label: {
    S: { fontSize: 11, lineHeight: "16px", fontWeight: 500, letterSpacing: "0.02em" },
    M: { fontSize: 12, lineHeight: "16px", fontWeight: 500, letterSpacing: "0.02em" },
    L: { fontSize: 14, lineHeight: "20px", fontWeight: 500, letterSpacing: "0.02em" },
  },
} as const;

/**
 * Diffused border color (Shifat 2026-12-21: calm UI, containers/borders/
 * outlines/dividers/lines need very subtle opacity). Exact Shade-DS
 * Opacity.Subtle on the Content token — same 1px custom border, blends
 * into the page color,
 * so containers are carried by surface/spacing and lines barely whisper.
 * Focus borders/outlines stay full strength (a11y must be unmistakable).
 */
export const diffusedBorderColor = (
  hex: string,
  opacity: number = shadeSharedTokens.Opacity.Subtle,
): string => hexToRgba(hex, opacity);

/** Status-banner border strength: exact preserved pod value, token-owned
 *  here so shells never inline a raw opacity (design-system lint). */
export const diffusedBorderStrongOpacity = 0.35;

/** Default dark export (preserves backward compatibility across Starfall). */
export const shadeTokens = {
  ...shadeDarkColors,
  ...shadeSharedTokens,
} as const;

/** Shared layout-morph motion (Shifat 2026-12-29): every layout size /
 * position change morphs, no jumpcuts, zero fade. Time.3x (300ms) +
 * shadeEase.Out — same duration/ease as the StateLayer grow, so hover
 * pill and layout morph move as one language. Single token reused by
 * Morph.tsx in every pod; never duplicate locally. */
export const shadeMorphTransition = {
  duration: shadeSharedTokens.Time["3x"] / 1000,
  ease: shadeEase.Out,
} as const;


export const getShadePalette = (resolved: ShadeResolvedTheme) =>
  resolved === "light" ? shadeLightColors : shadeDarkColors;

export const getSystemShadeTheme = (): ShadeResolvedTheme => {
  if (typeof window === "undefined" || typeof window.matchMedia !== "function") {
    return "dark";
  }
  return window.matchMedia("(prefers-color-scheme: light)").matches ? "light" : "dark";
};

export const resolveShadeTheme = (mode: ShadeThemeMode): ShadeResolvedTheme =>
  mode === "system" ? getSystemShadeTheme() : mode;

export const subscribeSystemShadeTheme = (
  onChange: (resolved: ShadeResolvedTheme) => void,
): (() => void) => {
  if (typeof window === "undefined" || typeof window.matchMedia !== "function") {
    return () => {};
  }
  const mq = window.matchMedia("(prefers-color-scheme: light)");
  const handler = (e: MediaQueryListEvent) => onChange(e.matches ? "light" : "dark");
  mq.addEventListener("change", handler);
  return () => mq.removeEventListener("change", handler);
};

let activeResolvedTheme: ShadeResolvedTheme = "dark";
const themeListeners = new Set<(resolved: ShadeResolvedTheme) => void>();

export const getActiveShadeTheme = (): ShadeResolvedTheme => activeResolvedTheme;

export const subscribeActiveShadeTheme = (
  listener: (resolved: ShadeResolvedTheme) => void,
): (() => void) => {
  themeListeners.add(listener);
  return () => {
    themeListeners.delete(listener);
  };
};

export const theme = {
  bg: shadeTokens.Base.Surface[1],
  surface: shadeTokens.Base.Surface[2],
  surface2: shadeTokens.Base.Surface[3],
  border: shadeTokens.Base.Surface[3],
  text: shadeTokens.Base.Content[1],
  muted: shadeTokens.Base.Content[2],
  faint: shadeTokens.Base.Content[3],
  accent: shadeTokens.Accent.Surface[1],
  accentInk: shadeTokens.Accent.Content[1],
  focus: shadeTokens.Focus.Content[1],
  active: shadeTokens.Active.Content[1],
  success: shadeTokens.Success.Content[1],
  warning: shadeTokens.Warning.Content[1],
  error: shadeTokens.Error.Content[1],
  radius: {
    s: shadeTokens.Radius.S,
    m: shadeTokens.Radius.M,
    l: shadeTokens.Radius.L,
    xl: shadeTokens.Radius.XL,
    full: shadeTokens.Radius.Full,
  },
  space: (n: number) => n * shadeBaseUnits.Space,
  time: {
    fast: `${shadeTokens.Time["1x"]}ms`,
    med: `${shadeTokens.Time["2x"]}ms`,
    slow: `${shadeTokens.Time["4x"]}ms`,
  },
  font: {
    display: shadeFonts.Display,
    body: shadeFonts.Readable,
    mono: shadeFonts.Data,
  },
} as const;

/** Generates the full set of --shade-* CSS custom properties for light or dark theme. */
export const getShadeCssVars = (resolved: ShadeResolvedTheme = "dark"): Record<string, string> => {
  const { Base, Accent, Success, Warning, Error, Focus, Active } = getShadePalette(resolved);
  const { Space, Radius, Time, Opacity, Height, Type, Font } = shadeSharedTokens;
  const px = (n: number) => `${n}px`;
  const ms = (n: number) => `${n}ms`;

  return {
    "--shade-base-surface-1": Base.Surface[1],
    "--shade-base-surface-2": Base.Surface[2],
    "--shade-base-surface-3": Base.Surface[3],
    "--shade-base-content-1": Base.Content[1],
    "--shade-base-content-2": Base.Content[2],
    "--shade-base-content-3": Base.Content[3],
    "--shade-accent-surface-1": Accent.Surface[1],
    "--shade-accent-content-1": Accent.Content[1],
    "--shade-success-surface-1": Success.Surface[1],
    "--shade-success-content-1": Success.Content[1],
    "--shade-warning-surface-1": Warning.Surface[1],
    "--shade-warning-content-1": Warning.Content[1],
    "--shade-error-surface-1": Error.Surface[1],
    "--shade-error-content-1": Error.Content[1],
    "--shade-focus-surface-1": Focus.Surface[1],
    "--shade-focus-content-1": Focus.Content[1],
    "--shade-active-surface-1": Active.Surface[1],
    "--shade-active-content-1": Active.Content[1],
    // Scrim must dim in both themes: dark Surface 1 is near-black, light
    // Surface 1 is white (a white "scrim" would not dim), so light uses
    // exact Base Content 1 at the same Opacity.High token.
    "--shade-scrim": hexToRgba(resolved === "light" ? Base.Content[1] : Base.Surface[1], Opacity.High),
    "--shade-base-content-muted": Base.Content[2], /* full Content 2: @Opacity.High failed AA in light (4.48:1) */

    // Ultra-minimal scrollbar (Shifat 2026-12-21 20:52): Content 3 at
    // Opacity.Light idle — a whisper against the page, never attention-
    // grabbing; deepens only on hover (Opacity.Disabled) / drag
    // (Opacity.Medium). Size is exact Space.XS; track stays transparent.
    "--shade-scrollbar-thumb": hexToRgba(Base.Content[3], Opacity.Disabled),
    "--shade-scrollbar-thumb-hover": hexToRgba(Base.Content[3], Opacity.Medium),
    "--shade-scrollbar-thumb-active": hexToRgba(Base.Content[3], Opacity.High),
    "--shade-scrollbar-size": px(Space.XS),

    // Custom 1px borders via Shade-DS getBorder1px / getBorder1pxEdge.
    // Very subtle (2026-12-21): every container/neutral/status border and
    // outline at exact Opacity.Subtle (blends into page color); stronger
    // Content 2 (composer focus, avatar ring) at Opacity.Light; focus
    // border/outline full strength (a11y). Surfaces + labels carry
    // identification, borders only whisper.
    "--shade-border-1px-content3": getBorder1px(diffusedBorderColor(Base.Content[3])).boxShadow,
    "--shade-border-1px-content2": getBorder1px(diffusedBorderColor(Base.Content[2], Opacity.Light)).boxShadow,
    "--shade-border-1px-accent": getBorder1px(diffusedBorderColor(Base.Content[3])).boxShadow,
    "--shade-border-1px-focus": getBorder1px(Focus.Content[1]).boxShadow,
    "--shade-border-1px-success": getBorder1px(diffusedBorderColor(Success.Content[1])).boxShadow,
    "--shade-border-1px-warning": getBorder1px(diffusedBorderColor(Warning.Content[1])).boxShadow,
    "--shade-border-1px-error": getBorder1px(diffusedBorderColor(Error.Content[1])).boxShadow,

    // Single-edge 1px dividers/lines reuse the exact diffused button border
    // (Base Content 3 at Opacity.Subtle) in both themes — blends into page.
    "--shade-border-1px-top-content3": getBorder1pxEdge(diffusedBorderColor(Base.Content[3]), "top").boxShadow,
    "--shade-border-1px-bottom-content3": getBorder1pxEdge(diffusedBorderColor(Base.Content[3]), "bottom").boxShadow,
    "--shade-border-1px-right-content3": getBorder1pxEdge(diffusedBorderColor(Base.Content[3]), "right").boxShadow,

    // Focus outlines
    "--shade-outline-2px-focus": getOutline2px(Focus.Content[1]).outline,
    "--shade-outline-offset": getOutline2px(Focus.Content[1]).outlineOffset,

    "--shade-drop-1": shadeSharedTokens.Drop[1],
    "--shade-drop-2": shadeSharedTokens.Drop[2],
    "--shade-drop-3": shadeSharedTokens.Drop[3],
    "--shade-inset-1": shadeSharedTokens.Inset[1],

    "--shade-space-2xs": px(Space["2XS"]),
    "--shade-space-xs": px(Space.XS),
    "--shade-space-s": px(Space.S),
    "--shade-space-m": px(Space.M),
    "--shade-space-l": px(Space.L),
    "--shade-space-xl": px(Space.XL),
    "--shade-space-2xl": px(Space["2XL"]),
    "--shade-space-3xl": px(Space["3XL"]),
    "--shade-space-4xl": px(Space["4XL"]),
    "--shade-space-5xl": px(Space["5XL"]),
    "--shade-space-6xl": px(Space["6XL"]),
    "--shade-space-7xl": px(Space["7XL"]),
    "--shade-space-8xl": px(Space["8XL"]),
    "--shade-space-9xl": px(Space["9XL"]),
    "--shade-space-10xl": px(Space["10XL"]),
    "--shade-space-11xl": px(Space["11XL"]),
    "--shade-space-12xl": px(Space["12XL"]),
    "--shade-space-13xl": px(Space["13XL"]),
    "--shade-space-14xl": px(Space["14XL"]),
    "--shade-panel-width": px(Space.Panel.Width),
    "--shade-panel-height": px(Space.Panel.Height),

    "--shade-radius-s": px(Radius.S),
    "--shade-radius-m": px(Radius.M),
    "--shade-radius-l": px(Radius.L),
    "--shade-radius-xl": px(Radius.XL),
    "--shade-radius-full": px(Radius.Full),
    // Concentric child radii: child = max(0, parent radius - inset padding),
    // derived only from Shade-DS Radius + Space tokens above.
    "--shade-radius-child-l-xs": px(Math.max(0, Radius.L - Space.XS)),
    "--shade-radius-child-l-s": px(Math.max(0, Radius.L - Space.S)),
    "--shade-radius-child-xl-s": px(Math.max(0, Radius.XL - Space.S)),
    "--shade-radius-child-xl-m": px(Math.max(0, Radius.XL - Space.M)),
    "--shade-radius-child-xl-l": px(Math.max(0, Radius.XL - Space.L)),

    "--shade-time-1x": ms(Time["1x"]),
    "--shade-time-2x": ms(Time["2x"]),
    "--shade-time-3x": ms(Time["3x"]),
    "--shade-time-4x": ms(Time["4x"]),
    "--shade-time-subtle-1": ms(Time.Subtle[1]),
    "--shade-time-subtle-2": ms(Time.Subtle[2]),

    "--shade-opacity-subtle": String(Opacity.Subtle),
    "--shade-opacity-light": String(Opacity.Light),
    "--shade-opacity-medium": String(Opacity.Medium),
    "--shade-opacity-high": String(Opacity.High),
    "--shade-opacity-disabled": String(Opacity.Disabled),
    "--shade-opacity-hover": String(Opacity.Hover),
    "--shade-opacity-pressed": String(Opacity.Pressed),

    "--shade-height-xs": px(Height.XS),
    "--shade-height-s": px(Height.S),
    "--shade-height-m": px(Height.M),
    "--shade-height-l": px(Height.L),
    "--shade-height-xl": px(Height.XL),
    "--shade-height-half": px(Height.Half),

    "--shade-font-readable": Font.Readable,
    "--shade-font-display": Font.Display,
    "--shade-font-quote": Font.Quote,
    "--shade-font-data": Font.Data,

    "--shade-title-l-size": px(Type.Readable.Title.L.fontSize),
    "--shade-title-l-lh": Type.Readable.Title.L.lineHeight,
    "--shade-title-l-weight": String(Type.Readable.Title.L.fontWeight),
    "--shade-title-l-ls": Type.Readable.Title.L.letterSpacing,
    "--shade-title-m-size": px(Type.Readable.Title.M.fontSize),
    "--shade-title-m-lh": Type.Readable.Title.M.lineHeight,
    "--shade-title-m-weight": String(Type.Readable.Title.M.fontWeight),
    "--shade-title-m-ls": Type.Readable.Title.M.letterSpacing,
    "--shade-title-s-size": px(Type.Readable.Title.S.fontSize),
    "--shade-title-s-lh": Type.Readable.Title.S.lineHeight,
    "--shade-title-s-weight": String(Type.Readable.Title.S.fontWeight),
    "--shade-title-s-ls": Type.Readable.Title.S.letterSpacing,

    "--shade-body-l-size": px(Type.Readable.Body.L.fontSize),
    "--shade-body-l-lh": Type.Readable.Body.L.lineHeight,
    "--shade-body-l-weight": String(Type.Readable.Body.L.fontWeight),
    "--shade-body-l-ls": Type.Readable.Body.L.letterSpacing,
    "--shade-body-m-size": px(Type.Readable.Body.M.fontSize),
    "--shade-body-m-lh": Type.Readable.Body.M.lineHeight,
    "--shade-body-m-weight": String(Type.Readable.Body.M.fontWeight),
    "--shade-body-m-ls": Type.Readable.Body.M.letterSpacing,
    "--shade-body-s-size": px(Type.Readable.Body.S.fontSize),
    "--shade-body-s-lh": Type.Readable.Body.S.lineHeight,
    "--shade-body-s-weight": String(Type.Readable.Body.S.fontWeight),
    "--shade-body-s-ls": Type.Readable.Body.S.letterSpacing,

    "--shade-label-l-size": px(Type.Readable.Label.L.fontSize),
    "--shade-label-l-lh": Type.Readable.Label.L.lineHeight,
    "--shade-label-l-weight": String(Type.Readable.Label.L.fontWeight),
    "--shade-label-l-ls": Type.Readable.Label.L.letterSpacing,
    "--shade-label-m-size": px(Type.Readable.Label.M.fontSize),
    "--shade-label-m-lh": Type.Readable.Label.M.lineHeight,
    "--shade-label-m-weight": String(Type.Readable.Label.M.fontWeight),
    "--shade-label-m-ls": Type.Readable.Label.M.letterSpacing,
    "--shade-label-s-size": px(Type.Readable.Label.S.fontSize),
    "--shade-label-s-lh": Type.Readable.Label.S.lineHeight,
    "--shade-label-s-weight": String(Type.Readable.Label.S.fontWeight),
    "--shade-label-s-ls": Type.Readable.Label.S.letterSpacing,

    "--shade-headline-l-size": px(Type.Expressive.Headline.L.fontSize),
    "--shade-headline-l-lh": Type.Expressive.Headline.L.lineHeight,
    "--shade-headline-l-weight": String(Type.Expressive.Headline.L.fontWeight),
    "--shade-headline-l-ls": Type.Expressive.Headline.L.letterSpacing,
    "--shade-headline-m-size": px(Type.Expressive.Headline.M.fontSize),
    "--shade-headline-m-lh": Type.Expressive.Headline.M.lineHeight,
    "--shade-headline-m-weight": String(Type.Expressive.Headline.M.fontWeight),
    "--shade-headline-m-ls": Type.Expressive.Headline.M.letterSpacing,
    "--shade-headline-s-size": px(Type.Expressive.Headline.S.fontSize),
    "--shade-headline-s-lh": Type.Expressive.Headline.S.lineHeight,
    "--shade-headline-s-weight": String(Type.Expressive.Headline.S.fontWeight),
    "--shade-headline-s-ls": Type.Expressive.Headline.S.letterSpacing,
    "--shade-display-m-size": px(Type.Expressive.Display.M.fontSize),
    "--shade-display-m-lh": Type.Expressive.Display.M.lineHeight,
    "--shade-display-m-weight": String(Type.Expressive.Display.M.fontWeight),
    "--shade-display-m-ls": Type.Expressive.Display.M.letterSpacing,
    "--shade-display-s-size": px(Type.Expressive.Display.S.fontSize),
    "--shade-display-s-lh": Type.Expressive.Display.S.lineHeight,
    "--shade-display-s-weight": String(Type.Expressive.Display.S.fontWeight),
    "--shade-display-s-ls": Type.Expressive.Display.S.letterSpacing,
    "--shade-quote-size": px(Type.Expressive.Quote.fontSize),
    "--shade-quote-lh": Type.Expressive.Quote.lineHeight,
    "--shade-quote-weight": String(Type.Expressive.Quote.fontWeight),
    "--shade-quote-ls": Type.Expressive.Quote.letterSpacing,
    "--shade-display-l-size": px(Type.Expressive.Display.L.fontSize),
    "--shade-display-l-lh": Type.Expressive.Display.L.lineHeight,
    "--shade-display-l-weight": String(Type.Expressive.Display.L.fontWeight),
    "--shade-display-l-ls": Type.Expressive.Display.L.letterSpacing,
    "--shade-display-l-mobile-size": px(Type.Expressive.Display.L_Mobile.fontSize),
    "--shade-display-l-mobile-lh": Type.Expressive.Display.L_Mobile.lineHeight,
    "--shade-data-size": px(Type.Expressive.Data.fontSize),
    "--shade-data-lh": Type.Expressive.Data.lineHeight,
    "--shade-data-weight": String(Type.Expressive.Data.fontWeight),
    "--shade-data-ls": Type.Expressive.Data.letterSpacing,

    // Layout tokens (centralized 2026-12-21): z ladder + page gutter were
    // hand-declared in styles.css :root; values identical, now token-owned.
    // Z: composer 20 < sticky 30 < scrim 40 < toast 45 < rail drawer 50.
    "--z-composer": "20",
    "--z-sticky": "30",
    "--z-scrim": "40",
    "--z-toast": "45",
    "--z-rail": "50",
    // Generous side padding: Space XL phone (desktop Space 3XL via media
    // query in styles.css, which can only override, never redefine tokens).
    "--page-gutter": px(Space.XL),
    // App layout sizes, derived only from Shade Space/Height/Type tokens
    // (2026-12-23 hardcoded purge: no px literals outside this file).
    "--layout-rail-width": px(Space["10XL"] * 2),
    "--layout-drawer-width": px((Space.Panel.Width * 3) / 4),
    "--layout-app-max": px(Space["14XL"] + Space["13XL"] + Space["9XL"]),
    "--layout-thread-max": px(Space["14XL"] + Space["13XL"] + Space["8XL"]),
    "--layout-card-max": px(Space["14XL"] + Space.L + Space.XS),
    "--layout-bubble-max": px(Space["14XL"] + Space["9XL"]),
    "--layout-toast-max": px(Space["12XL"] + Space["6XL"] + Space.XS),
    "--layout-composer-max-height": px(Space["11XL"] + Space.XS),
    "--layout-settings-max": px(Space["14XL"] + Space["12XL"] + Space["3XL"]),
    "--layout-field-label": px(Height.Half),
    "--layout-field-input": px(Space["12XL"]),
    "--layout-segmented-min": px(Space["13XL"] + Space["3XL"]),
    "--layout-icon": px(Type.Readable.Label.L.fontSize + Space.XS),
    "--layout-sr": px(Space["2XS"] / 2),
    "--layout-chip-enter-y": px(Space.S - Space["2XS"]),
    "--motion-chip-enter-scale": "0.96",
    "--motion-chevron-scale": "0.8",
    // Motion eases (mirror src/motion.ts; CSS cannot import TS).
    "--ease-out-back": "cubic-bezier(0.34, 1.56, 0.64, 1)",
    "--ease-in-back": "cubic-bezier(0.36, 0, 0.66, -0.56)",
    "--ease-out-back-soft": "cubic-bezier(0.34, 1.25, 0.64, 1)",
    "--ease-in-back-soft": "cubic-bezier(0.36, 0, 0.66, -0.25)",
    "--ease-out": "cubic-bezier(0.22, 1, 0.36, 1)",

    "--gemini-red": geminiBeamColors.red,
    "--gemini-blue": geminiBeamColors.blue,
    "--gemini-blue-light": geminiBeamColors.blueLight,
    "--gemini-green": geminiBeamColors.green,
    "--gemini-yellow": geminiBeamColors.yellow,
  };
};

/** Injects all Shade-DS CSS custom properties onto :root and notifies Button theme subscribers. */
export const applyShadeTokens = (
  root: HTMLElement = document.documentElement,
  mode: ShadeThemeMode = "system",
): ShadeResolvedTheme => {
  const resolved = resolveShadeTheme(mode);
  activeResolvedTheme = resolved;
  root.setAttribute("data-shade-theme", resolved);
  root.style.colorScheme = resolved;
  // Canvas follows the resolved theme too (boot-theme.js set it pre-body;
  // keep it in sync so explicit light never sits on a black page).
  root.style.background = getShadePalette(resolved).Base.Surface[1];
  // Browser chrome follows the exact Base Surface 1 token of the active theme.
  // Both media-scoped metas get the resolved surface, so explicit
  // light/dark wins over the OS scheme in browser chrome too.
  document
    .querySelectorAll('meta[name="theme-color"]')
    .forEach((meta) =>
      meta.setAttribute("content", getShadePalette(resolved).Base.Surface[1]),
    );
  const vars = getShadeCssVars(resolved);
  for (const [name, value] of Object.entries(vars)) {
    root.style.setProperty(name, value);
  }
  for (const listener of themeListeners) {
    listener(resolved);
  }
  return resolved;
};
