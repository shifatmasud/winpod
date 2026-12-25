/**
 * WinPod owner-UI API contract (Go side, loopback-only).
 *
 * Auth: the Go binary opens this page with `#t=<token>` in the URL hash.
 * We move it into sessionStorage and scrub the hash immediately, then send
 * it as `X-WinPod-UI` on every call. It never touches localStorage, the
 * network beyond loopback, or any log.
 *
 * Mock mode: `?mock=1` serves rich in-memory data (screenshots / design
 * review) and mutations mutate that copy only. Nothing is faked in real mode:
 * a 501 from /api/update is surfaced honestly to the owner.
 */

export interface WinPodClient {
  client_id: string;
  client_name: string;
  created_at: number; // unix ms (Go uiClient.CreatedAt)
  scopes: string[];
}

export interface WinPodAction {
  tool: string;
  summary: string;
  outcome: string;
  took_ms: number;
  ts: number; // unix ms (Go lastAction.TS)
}

export interface WinPodSettings {
  guard_sensitive_apps: boolean;
  control_indicator: boolean;
  keep_awake: boolean;
  update_checks: boolean;
  network_mode: string;
  hostname: string;
  webhook_url: string;
  webhook_has_secret: boolean;
  webhook_apps: string;
  effective_network_mode: string;
  effective_hostname: string;
  restart_needed: boolean;
}

export type WinPodSettingsUpdate = Partial<{
  guard_sensitive_apps: boolean;
  control_indicator: boolean;
  keep_awake: boolean;
  update_checks: boolean;
  network_mode: string;
  hostname: string;
  webhook_url: string;
  webhook_secret: string;
  webhook_apps: string;
}>;

export interface WinPodStatus {
  version: string;
  paused: boolean;
  mcp_url: string;
  pairing_code: string;
  pairing: { failures: number; locked_for_ms: number };
  clients: WinPodClient[];
  client_count: number;
  token_count: number;
  registered_count: number;
  tailscale: { online: boolean; backend_state: string; key_expired: boolean } | null;
  last_actions: WinPodAction[];
  update: { state: string; current: string; latest: string; message: string } | null;
  sentry: { configured: boolean; state: string; message: string };
  settings: WinPodSettings;
}

export type UpdateAction = "check" | "update" | "repair" | "rollback";

export interface ApiResult<T = unknown> {
  ok: boolean;
  status: number;
  data: T | null;
  error: string | null;
}

const TOKEN_KEY = "winpod.uiToken";

export const isMock = (): boolean =>
  new URLSearchParams(window.location.search).get("mock") === "1";

/** Capture `#t=` once, scrub it from the address bar, keep it for the tab. */
export function captureToken(): string | null {
  const hash = window.location.hash.replace(/^#/, "");
  const fromHash = new URLSearchParams(hash).get("t");
  if (fromHash) {
    try {
      sessionStorage.setItem(TOKEN_KEY, fromHash);
    } catch {
      /* private mode: keep it in memory via the return value */
    }
    window.history.replaceState(null, "", window.location.pathname + window.location.search);
    return fromHash;
  }
  try {
    return sessionStorage.getItem(TOKEN_KEY);
  } catch {
    return null;
  }
}

let memoryToken: string | null = null;
export function initToken(): void {
  memoryToken = captureToken();
}
const token = (): string | null => {
  if (memoryToken) return memoryToken;
  try {
    return sessionStorage.getItem(TOKEN_KEY);
  } catch {
    return null;
  }
};

async function request<T>(path: string, init?: RequestInit): Promise<ApiResult<T>> {
  if (isMock()) return mockRequest<T>(path, init);
  const t = token();
  try {
    const res = await fetch(path, {
      ...init,
      headers: {
        "Content-Type": "application/json",
        ...(t ? { "X-WinPod-UI": t } : {}),
        ...(init?.headers ?? {}),
      },
    });
    let data: T | null = null;
    let error: string | null = null;
    const text = await res.text();
    if (text) {
      try {
        const parsed = JSON.parse(text) as Record<string, unknown>;
        data = parsed as T;
        if (!res.ok && typeof parsed.error === "string") error = parsed.error;
        if (!res.ok && !error && typeof parsed.message === "string") error = parsed.message;
      } catch {
        if (!res.ok && !text.trimStart().startsWith("<")) error = text.slice(0, 200);
      }
    }
    if (!res.ok && !error) {
      error =
        res.status === 401 || res.status === 403
          ? "This page needs its owner link. Open WinPod again from this PC so it can hand you a fresh one."
          : res.status === 501
            ? "Not built into this WinPod yet."
            : `WinPod answered ${res.status}.`;
    }
    return { ok: res.ok, status: res.status, data, error };
  } catch {
    return {
      ok: false,
      status: 0,
      data: null,
      error: "Can't reach WinPod on this PC. Is it still running?",
    };
  }
}

export const getStatus = () => request<WinPodStatus>("/api/status");
const post = <T = unknown>(path: string, body?: unknown) =>
  request<T>(path, { method: "POST", body: body === undefined ? undefined : JSON.stringify(body) });

export const setPaused = (paused: boolean) => post("/api/pause", { paused });
export const revokeClient = (client_id: string) => post("/api/revoke", { client_id });
export const revokeAll = () => post("/api/revoke-all");
export const rotatePairing = () => post("/api/rotate");
export const unlockPairing = () => post("/api/unlock");
export const runUpdate = (action: UpdateAction) => post("/api/update", { action });
export const clearActivity = () => post("/api/clear-activity");
export const updateSettings = (update: WinPodSettingsUpdate) => post("/api/settings", update);
export const testWebhook = () => post("/api/webhook/test");

/* ------------------------------------------------------------------ mock */

const minutesAgo = (m: number) => Date.now() - m * 60_000;
const daysAgo = (d: number) => Date.now() - d * 86_400_000;

let mock: WinPodStatus = {
  version: "0.4.2",
  paused: false,
  mcp_url: "https://winpod.your-tailnet.ts.net/mcp",
  pairing_code: "482913",
  pairing: { failures: 0, locked_for_ms: 0 },
  clients: [
    {
      client_id: "cl_9f2ka81mzq",
      client_name: "Starfall",
      created_at: daysAgo(9),
      scopes: ["pc:read", "pc:control"],
    },
    {
      client_id: "cl_41bd77x0pw",
      client_name: "Claude Desktop",
      created_at: daysAgo(4),
      scopes: ["pc:read", "pc:control"],
    },
    {
      client_id: "cl_z8m3n5v1rt",
      client_name: "Upsy",
      created_at: daysAgo(2),
      scopes: ["pc:read"],
    },
    {
      client_id: "cl_h6s0d2f9ka",
      client_name: "Cursor (laptop)",
      created_at: daysAgo(0.2),
      scopes: ["pc:read"],
    },
  ],
  client_count: 4,
  token_count: 4,
  registered_count: 6,
  tailscale: { online: true, backend_state: "Running", key_expired: false },
  last_actions: [
    { tool: "pc_screenshot", summary: "Screenshot of the desktop", outcome: "ok", took_ms: 412, ts: minutesAgo(2) },
    { tool: "pc_click", summary: "Clicked “Save” in Notepad", outcome: "ok", took_ms: 96, ts: minutesAgo(3) },
    { tool: "pc_type", summary: "Typed into the focused window", outcome: "ok", took_ms: 58, ts: minutesAgo(3) },
    { tool: "pc_open_app", summary: "Opened File Explorer", outcome: "ok", took_ms: 640, ts: minutesAgo(11) },
    { tool: "pc_click", summary: "Clicked outside the allowed area", outcome: "denied", took_ms: 4, ts: minutesAgo(18) },
    { tool: "pc_status", summary: "Checked PC status", outcome: "ok", took_ms: 12, ts: minutesAgo(24) },
  ],
  update: {
    state: "available",
    current: "0.4.2",
    latest: "0.5.0",
    message: "A newer WinPod is ready. Updating keeps your pairing and clients.",
  },
  sentry: { configured: false, state: "off", message: "Crash reporting is off. Set WINPOD_SENTRY_DSN to opt in." },
  settings: {
    guard_sensitive_apps: true, control_indicator: true, keep_awake: true, update_checks: true,
    network_mode: "funnel", hostname: "winpod", webhook_url: "", webhook_has_secret: false,
    webhook_apps: "", effective_network_mode: "funnel", effective_hostname: "winpod", restart_needed: false,
  },
};

const clone = <T,>(v: T): T => JSON.parse(JSON.stringify(v)) as T;
const delay = (ms: number) => new Promise((r) => setTimeout(r, ms));

async function mockRequest<T>(path: string, init?: RequestInit): Promise<ApiResult<T>> {
  await delay(path === "/api/status" ? 120 : 320);
  const body = init?.body ? (JSON.parse(String(init.body)) as Record<string, unknown>) : {};
  const ok = (data: unknown): ApiResult<T> => ({ ok: true, status: 200, data: data as T, error: null });

  switch (path) {
    case "/api/status":
      return ok(clone(mock));
    case "/api/pause":
      mock = { ...mock, paused: Boolean(body.paused) };
      return ok({ paused: mock.paused });
    case "/api/revoke": {
      const clients = mock.clients.filter((c) => c.client_id !== body.client_id);
      mock = { ...mock, clients, client_count: clients.length, token_count: clients.length };
      return ok({ revoked: body.client_id });
    }
    case "/api/revoke-all":
      mock = { ...mock, clients: [], client_count: 0, token_count: 0 };
      return ok({ revoked: "all" });
    case "/api/rotate":
      mock = {
        ...mock,
        pairing_code: String(Math.floor(100000 + Math.random() * 900000)),
        pairing: { failures: 0, locked_for_ms: 0 },
      };
      return ok({ pairing_code: mock.pairing_code });
    case "/api/unlock":
      mock = { ...mock, pairing: { failures: 0, locked_for_ms: 0 } };
      return ok({ unlocked: true });
    case "/api/update": {
      const action = String(body.action ?? "check");
      if (action === "check") {
        mock = {
          ...mock,
          update: { state: "available", current: mock.version, latest: "0.5.0", message: "A newer WinPod is ready. Updating keeps your pairing and clients." },
        };
      } else if (action === "update") {
        mock = { ...mock, version: "0.5.0", update: { state: "current", current: "0.5.0", latest: "0.5.0", message: "You're on the newest WinPod." } };
      } else if (action === "repair") {
        mock = { ...mock, update: { state: "repaired", current: mock.version, latest: "0.5.0", message: "Checked the install — everything WinPod needs is in place." } };
      } else {
        mock = { ...mock, version: "0.4.1", update: { state: "rolled-back", current: "0.4.1", latest: "0.5.0", message: "Back on the previous version. Pairing and clients kept." } };
      }
      return ok({ update: mock.update });
    }
    case "/api/clear-activity":
      mock = { ...mock, last_actions: [] };
      return ok({ ok: true });
    case "/api/settings": {
      const { webhook_secret, ...rest } = body as Record<string, unknown>;
      mock = { ...mock, settings: { ...mock.settings, ...rest,
        webhook_has_secret: mock.settings.webhook_has_secret || Boolean(webhook_secret) } as WinPodSettings };
      mock.settings.restart_needed =
        mock.settings.network_mode !== mock.settings.effective_network_mode ||
        mock.settings.hostname !== mock.settings.effective_hostname;
      return ok({ ok: true, settings: mock.settings });
    }
    case "/api/webhook/test":
      return mock.settings.webhook_url
        ? ok({ ok: true })
        : { ok: false, status: 502, data: null, error: "No webhook URL saved; add one in Settings first." };
    default:
      return { ok: false, status: 404, data: null, error: "Unknown mock route." };
  }
}
