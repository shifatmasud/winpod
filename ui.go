package main

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"embed"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

// Loopback UI: the one deliberate exception to "console-only control", and
// it is built so it cannot widen the trust boundary the console invariant
// protects. The server binds 127.0.0.1 on a random port only — never the
// Funnel or tailnet listener, which keep serving App.ServeHTTP and have no
// /api routes at all. Every request must arrive from a loopback address
// with a loopback Host (the Host check stops DNS rebinding from a web page
// the owner happens to have open), and every /api call must carry the
// per-run token in X-WinPod-UI. The token is generated fresh each run,
// printed only in the console by the `ui` command as a URL fragment
// (fragments are never sent to a server or logged), and compared in
// constant time. There is no CORS: no other origin may read a response,
// and a cross-origin page cannot set the custom header without a preflight
// this server refuses.
//
// The static bundle itself is served without the token — the browser needs
// the HTML before it can read the fragment and start sending the header —
// but it is still loopback+Host gated, and it contains no secrets: every
// byte of state comes from the token-gated API.

//go:embed all:ui/dist
var uiDist embed.FS

const uiTokenHeader = "X-WinPod-UI"

// Integration hooks for the update loop and Sentry reporting, wired by
// their own files at init/startup time. They stay nil in a build without
// those features, and the API says so plainly instead of faking a result.
//
//	uiUpdateStatusHook: returns the object reported as status.update
//	  (nil result also reports null).
//	uiUpdateActionHook: performs an update action ("check", "apply", ...);
//	  its result is returned as {ok:true,result:...}.
//	uiSentryStatusHook: returns (state, message) describing Sentry health;
//	  whether a DSN is configured is always derived here from the
//	  environment, and the DSN value itself is never exposed.
var (
	uiUpdateStatusHook func() any
	uiUpdateActionHook func(action string) (any, error)
	uiSentryStatusHook func() (state, message string)
)

// The running UI server, started lazily by the console `ui` command so a
// run that never opens the UI never opens the port.
var uiServerState struct {
	mu    sync.Mutex
	app   *App
	srv   *http.Server
	url   string
	token string
}

// startUI starts the loopback UI server if it is not running and returns
// the URL to open, token included as a fragment. Calling it again returns
// the same URL; the token is per-run, so a restart invalidates old tabs.
func (a *App) startUI() (string, error) {
	uiServerState.mu.Lock()
	defer uiServerState.mu.Unlock()
	if uiServerState.srv != nil && uiServerState.app == a {
		return uiServerState.url, nil
	}
	if uiServerState.srv != nil {
		_ = uiServerState.srv.Close()
		uiServerState.srv = nil
	}
	tokenBytes := make([]byte, 32)
	if _, err := rand.Read(tokenBytes); err != nil {
		return "", fmt.Errorf("generate UI token: %w", err)
	}
	token := base64.RawURLEncoding.EncodeToString(tokenBytes)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", fmt.Errorf("listen on loopback: %w", err)
	}
	srv := &http.Server{
		Handler:           newUIHandler(a, token),
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	go func() { _ = srv.Serve(ln) }()
	uiServerState.app = a
	uiServerState.srv = srv
	uiServerState.token = token
	uiServerState.url = fmt.Sprintf("http://%s/#t=%s", ln.Addr().String(), token)
	return uiServerState.url, nil
}

// stopUI shuts the UI server down. Production runs it for the life of the
// process; tests use this to leave no listener behind.
func stopUI() {
	uiServerState.mu.Lock()
	defer uiServerState.mu.Unlock()
	if uiServerState.srv != nil {
		_ = uiServerState.srv.Close()
	}
	uiServerState.app = nil
	uiServerState.srv = nil
	uiServerState.url = ""
	uiServerState.token = ""
}

// openBrowserURL opens the owner UI in the default browser. A var so
// tests substitute it; production is the platform shell opener.
var openBrowserURL = platformOpenURL

// openUI starts the loopback UI (once) and opens it in the browser.
// This is the production caller startUI always needed: the console
// "ui" command and the tray menu both land here.
func (a *App) openUI() (string, error) {
	url, err := a.startUI()
	if err != nil {
		return "", err
	}
	if err := openBrowserURL(url); err != nil {
		// The URL is still usable by hand; report it, don't fail the open.
		emit("WinPod UI: %s (could not open a browser automatically: %v)", url, err)
		return url, nil
	}
	emit("WinPod UI opened: %s", url)
	return url, nil
}

// openUIFromTray is the tray-menu entry; errors land in the console.
func (a *App) openUIFromTray() {
	if _, err := a.openUI(); err != nil {
		emit("Could not start the WinPod UI: %v", err)
	}
}

type uiHandler struct {
	app   *App
	token string
	files http.Handler
}

func newUIHandler(app *App, token string) http.Handler {
	dist, err := fs.Sub(uiDist, "ui/dist")
	if err != nil {
		// The embed path is fixed at compile time; failing here means the
		// build is broken, and serving nothing is safer than guessing.
		panic(err)
	}
	return &uiHandler{app: app, token: token, files: http.FileServerFS(dist)}
}

func (h *uiHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cache-Control", "no-store")
	if !isLoopbackAddr(r.RemoteAddr) || !uiLoopbackHostHeader(r.Host) {
		writeUIError(w, http.StatusForbidden, "loopback_only",
			"WinPod UI is only available from this PC.")
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/") {
		if !h.tokenOK(r.Header.Get(uiTokenHeader)) {
			writeUIError(w, http.StatusUnauthorized, "bad_token",
				"Missing or wrong UI token. Run \"ui\" in the WinPod console and open the link it prints.")
			return
		}
		h.serveAPI(w, r)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeUIError(w, http.StatusMethodNotAllowed, "method_not_allowed", "Method not allowed.")
		return
	}
	h.serveStatic(w, r)
}

// tokenOK compares in constant time over hashes, so neither the token's
// length nor a matching prefix leaks through timing.
func (h *uiHandler) tokenOK(got string) bool {
	wantHash := sha256.Sum256([]byte(h.token))
	gotHash := sha256.Sum256([]byte(got))
	return got != "" && subtle.ConstantTimeCompare(wantHash[:], gotHash[:]) == 1
}

// isLoopbackAddr reports whether a RemoteAddr ("ip:port") is loopback.
// Anything unparsable is refused: this gate fails closed.
func isLoopbackAddr(remoteAddr string) bool {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		host = remoteAddr
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return ip != nil && ip.IsLoopback()
}

// uiLoopbackHostHeader reports whether a Host header names this machine:
// "localhost", a loopback IP, with or without a port.
func uiLoopbackHostHeader(hostHeader string) bool {
	host := strings.TrimSpace(hostHeader)
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.Trim(strings.ToLower(host), "[]")
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func (h *uiHandler) serveStatic(w http.ResponseWriter, r *http.Request) {
	// SPA fallback: unknown extensionless paths are client-side routes and
	// get the app shell; real files (and 404s for missing assets) pass
	// through untouched.
	if r.URL.Path != "/" {
		if dist, err := fs.Sub(uiDist, "ui/dist"); err == nil {
			if _, err := fs.Stat(dist, strings.TrimPrefix(r.URL.Path, "/")); err != nil &&
				!strings.Contains(r.URL.Path, ".") {
				r = r.Clone(r.Context())
				r.URL.Path = "/"
			}
		}
	}
	h.files.ServeHTTP(w, r)
}

func (h *uiHandler) serveAPI(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/api/status":
		if r.Method != http.MethodGet {
			methodNotAllowed(w)
			return
		}
		writeUIJSON(w, http.StatusOK, h.app.uiStatus())
	case "/api/pause":
		var body struct {
			Paused *bool `json:"paused"`
		}
		if !decodeUIPost(w, r, &body) {
			return
		}
		if body.Paused == nil {
			writeUIError(w, http.StatusBadRequest, "bad_request", "Field \"paused\" (true/false) is required.")
			return
		}
		h.app.setPaused(*body.Paused)
		writeUIJSON(w, http.StatusOK, map[string]any{"ok": true, "paused": h.app.isPaused()})
	case "/api/revoke":
		var body struct {
			ClientID string `json:"client_id"`
		}
		if !decodeUIPost(w, r, &body) {
			return
		}
		if strings.TrimSpace(body.ClientID) == "" {
			writeUIError(w, http.StatusBadRequest, "bad_request", "Field \"client_id\" is required.")
			return
		}
		found, tokens, err := h.app.revokeClient(body.ClientID)
		if err != nil {
			writeUIError(w, http.StatusInternalServerError, "save_failed", err.Error())
			return
		}
		writeUIJSON(w, http.StatusOK, map[string]any{
			"ok": true, "found": found, "tokens_revoked": tokens,
		})
	case "/api/revoke-all":
		if !decodeUIPost(w, r, nil) {
			return
		}
		clients, tokens, err := h.app.revokeAll()
		if err != nil {
			writeUIError(w, http.StatusInternalServerError, "save_failed", err.Error())
			return
		}
		writeUIJSON(w, http.StatusOK, map[string]any{
			"ok": true, "clients_revoked": clients, "tokens_revoked": tokens,
		})
	case "/api/rotate":
		if !decodeUIPost(w, r, nil) {
			return
		}
		h.app.rotatePairingCode("rotated from UI")
		code, _ := h.app.currentPairingCode()
		writeUIJSON(w, http.StatusOK, map[string]any{"ok": true, "pairing_code": code})
	case "/api/unlock":
		if !decodeUIPost(w, r, nil) {
			return
		}
		writeUIJSON(w, http.StatusOK, map[string]any{
			"ok": true, "cleared": h.app.unlockPairing(),
		})
	case "/api/clear-activity":
		if !decodeUIPost(w, r, nil) {
			return
		}
		h.app.clearLastActions()
		writeUIJSON(w, http.StatusOK, map[string]any{"ok": true})
	case "/api/settings":
		var body ownerSettingsUpdate
		if !decodeUIPost(w, r, &body) {
			return
		}
		settings, err := h.app.updateOwnerSettings(body)
		if err != nil {
			writeUIError(w, http.StatusBadRequest, "bad_settings", err.Error())
			return
		}
		writeUIJSON(w, http.StatusOK, map[string]any{"ok": true, "settings": settings})
	case "/api/webhook/test":
		if !decodeUIPost(w, r, nil) {
			return
		}
		if err := h.app.deliverWebhook(webhookEvent{Type: "test"}); err != nil {
			writeUIError(w, http.StatusBadGateway, "webhook_failed", err.Error())
			return
		}
		writeUIJSON(w, http.StatusOK, map[string]any{"ok": true})
	case "/api/update":
		if r.Method != http.MethodPost {
			methodNotAllowed(w)
			return
		}
		if uiUpdateActionHook == nil {
			writeUIError(w, http.StatusNotImplemented, "update_unavailable",
				"Update loop not available in this build")
			return
		}
		var body struct {
			Action string `json:"action"`
		}
		if !decodeUIPost(w, r, &body) {
			return
		}
		if strings.TrimSpace(body.Action) == "" {
			writeUIError(w, http.StatusBadRequest, "bad_request", "Field \"action\" is required.")
			return
		}
		result, err := uiUpdateActionHook(body.Action)
		if err != nil {
			// The result carries the honest status (state/message);
			// include it so the UI shows the reason, not just a code.
			writeUIJSON(w, http.StatusInternalServerError, map[string]any{
				"error": "update_failed", "message": err.Error(), "result": result,
			})
			return
		}
		writeUIJSON(w, http.StatusOK, map[string]any{"ok": true, "result": result})
	default:
		writeUIError(w, http.StatusNotFound, "not_found", "Unknown UI API endpoint.")
	}
}

// decodeUIPost enforces POST and, when dst is non-nil, decodes a bounded
// JSON body into it. It writes the error itself and reports false.
func decodeUIPost(w http.ResponseWriter, r *http.Request, dst any) bool {
	if r.Method != http.MethodPost {
		methodNotAllowed(w)
		return false
	}
	if dst == nil {
		return true
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10))
	if err := dec.Decode(dst); err != nil {
		writeUIError(w, http.StatusBadRequest, "bad_request", "Body must be a JSON object.")
		return false
	}
	return true
}

func methodNotAllowed(w http.ResponseWriter) {
	writeUIError(w, http.StatusMethodNotAllowed, "method_not_allowed", "Method not allowed.")
}

// writeUIJSON deliberately does not reuse writeJSON: that helper sets CORS
// headers for the public OAuth/MCP surface, which the UI must never send.
func writeUIJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeUIError(w http.ResponseWriter, status int, code, message string) {
	writeUIJSON(w, status, map[string]any{"error": code, "message": message})
}

type uiClient struct {
	ClientID   string   `json:"client_id"`
	ClientName string   `json:"client_name"`
	CreatedAt  int64    `json:"created_at"`
	Scopes     []string `json:"scopes"`
}

type uiSentryStatus struct {
	Configured bool   `json:"configured"`
	State      string `json:"state"`
	Message    string `json:"message"`
}

type uiStatus struct {
	Version         string           `json:"version"`
	Paused          bool             `json:"paused"`
	MCPURL          string           `json:"mcp_url"`
	PairingCode     string           `json:"pairing_code"`
	Pairing         controlPairing   `json:"pairing"`
	Clients         []uiClient       `json:"clients"`
	ClientCount     int              `json:"client_count"`
	TokenCount      int              `json:"token_count"`
	RegisteredCount int              `json:"registered_count"`
	Tailscale       *tailscaleHealth `json:"tailscale"`
	LastActions     []lastAction     `json:"last_actions"`
	Update          any              `json:"update"`
	Sentry          uiSentryStatus   `json:"sentry"`
	Settings        ownerSettings    `json:"settings"`
}

// uiStatus assembles everything the UI shows from the same sources the
// console uses. It carries no token material, no client secrets and no
// typed text (lastAction never holds any — see backend.go).
func (a *App) uiStatus() uiStatus {
	st := a.controlStatus()
	scopes := a.clientScopes()
	clients := make([]uiClient, 0, len(st.Clients))
	for _, c := range st.Clients {
		s := scopes[c.ClientID]
		if s == nil {
			s = []string{}
		}
		clients = append(clients, uiClient{
			ClientID: c.ClientID, ClientName: c.ClientName,
			CreatedAt: c.CreatedAt, Scopes: s,
		})
	}
	mcpURL := ""
	if a.publicBase != "" {
		mcpURL = a.publicBase + "/mcp"
	}
	code := ""
	if a.pairingCode != nil {
		code, _ = a.pairingCode()
	}
	actions := a.lastActionsSnapshot()
	if actions == nil {
		actions = []lastAction{}
	}
	var update any
	if uiUpdateStatusHook != nil {
		update = uiUpdateStatusHook()
	}
	return uiStatus{
		Version:         serverVersion,
		Paused:          st.Paused,
		MCPURL:          mcpURL,
		PairingCode:     code,
		Pairing:         st.Pairing,
		Clients:         clients,
		ClientCount:     st.ClientCount,
		TokenCount:      st.TokenCount,
		RegisteredCount: st.RegisteredCount,
		Tailscale:       st.Tailscale,
		LastActions:     actions,
		Update:          update,
		Sentry:          uiSentry(),
		Settings:        a.ownerSettings(),
	}
}

// clientScopes aggregates each paired client's scopes across its tokens,
// normalized the same way issuance normalizes them, in canonical
// read-then-control order.
func (a *App) clientScopes() map[string][]string {
	a.mu.Lock()
	defer a.mu.Unlock()
	sets := make(map[string]map[string]bool)
	for _, rec := range a.state.Tokens {
		set := sets[rec.ClientID]
		if set == nil {
			set = make(map[string]bool)
			sets[rec.ClientID] = set
		}
		for _, s := range strings.Fields(normalizeScope(rec.Scope)) {
			set[s] = true
		}
	}
	out := make(map[string][]string, len(sets))
	for id, set := range sets {
		scopes := make([]string, 0, len(set))
		for _, s := range []string{scopeRead, scopeControl} {
			if set[s] {
				scopes = append(scopes, s)
			}
		}
		out[id] = scopes
	}
	return out
}

// uiSentry reports Sentry state from the same WINPOD_SENTRY_DSN the
// reporter reads — never its value. Off by default; a set-but-invalid
// DSN says so instead of claiming reporting is on.
func uiSentry() uiSentryStatus {
	dsn := strings.TrimSpace(os.Getenv(sentryDSNEnv))
	if uiSentryStatusHook != nil {
		state, message := uiSentryStatusHook()
		return uiSentryStatus{Configured: newSentryReporter(dsn) != nil, State: state, Message: message}
	}
	switch {
	case dsn == "":
		return uiSentryStatus{
			Configured: false,
			State:      "off",
			Message:    "Crash reporting is off. Set WINPOD_SENTRY_DSN to opt in; only tool name, error type, version and duration are ever sent.",
		}
	case newSentryReporter(dsn) == nil:
		return uiSentryStatus{
			Configured: false,
			State:      "invalid",
			Message:    "WINPOD_SENTRY_DSN is set but is not a valid Sentry DSN; crash reporting is off.",
		}
	default:
		return uiSentryStatus{
			Configured: true,
			State:      "on",
			Message:    "Crash reporting is on (opt-in via WINPOD_SENTRY_DSN). Only tool name, error type, version and duration are sent — never typed text, clipboard, files, titles or tokens.",
		}
	}
}
