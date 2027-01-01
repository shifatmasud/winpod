/**
 * WinPod owner-UI API contract (Go side, loopback-only).
 *
 * Auth: the Go binary opens this page with `#t=<token>` in the URL hash.
 * We move it into sessionStorage and scrub the hash immediately, then send
 * it as `X-WinPod-UI` on every call. It never touches localStorage, the
 * network beyond loopback, or any log.
 *
 * Real state only: no mock/demo mode. A 501 from /api/update is
 * surfaced honestly to the owner.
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
  auto_permission: boolean;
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
  auto_permission: boolean;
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
  update: { state: string; current: string; latest: string; message: string; checked_at?: number } | null;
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
        // Human message first: parsed.error is a machine code
        // ("update_failed") and showing it swallows the real reason.
        if (!res.ok && typeof parsed.message === "string") error = parsed.message;
        if (!res.ok && !error && typeof parsed.error === "string") error = parsed.error;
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
