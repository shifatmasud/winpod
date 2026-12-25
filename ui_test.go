package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

const testUIToken = "test-ui-token-0123456789abcdef"

// newUITestApp seeds an App with two paired clients whose stored scopes
// exercise normalization, plus secret-shaped values that must never leak
// into a UI response.
func newUITestApp(t *testing.T) *App {
	t.Helper()
	app := newApp(t.TempDir())
	app.publicBase = "https://winpod.example.ts.net"
	app.codeMu.Lock()
	app.codeValue = "482913"
	app.codeMu.Unlock()
	app.mu.Lock()
	app.state.Clients["c1"] = OAuthClient{
		ClientID:         "c1",
		ClientName:       "Reader Plus",
		ClientSecretHash: "SECRET_HASH_VALUE",
		CreatedAt:        1000,
	}
	app.state.Clients["c2"] = OAuthClient{
		ClientID:   "c2",
		ClientName: "Watcher",
		CreatedAt:  2000,
	}
	app.state.Clients["registered-only"] = OAuthClient{
		ClientID:   "registered-only",
		ClientName: "Never Paired",
		CreatedAt:  3000,
	}
	app.state.Tokens["TOKEN_KEY_SECRET_1"] = TokenRecord{ClientID: "c1", Scope: "pc:read", RefreshHash: "REFRESH_HASH_SECRET"}
	// An unrecognized stored scope now normalizes to read-only (safe
	// default), so c1 ends
	// up aggregated as read+control.
	app.state.Tokens["TOKEN_KEY_SECRET_2"] = TokenRecord{ClientID: "c1", Scope: scopeFull}
	app.state.Tokens["TOKEN_KEY_SECRET_3"] = TokenRecord{ClientID: "c2", Scope: "pc:read"}
	app.pairFailures = 3
	app.pairLastFailure = app.now()
	app.mu.Unlock()
	app.lastMu.Lock()
	app.lastActions = []lastAction{{Tool: "pc_type", Summary: "typed 5 chars", Outcome: outcomeSent}}
	app.lastMu.Unlock()
	return app
}

func uiRequest(t *testing.T, h http.Handler, method, path, body, token string) *httptest.ResponseRecorder {
	t.Helper()
	var rdr io.Reader
	if body != "" {
		rdr = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, rdr)
	req.RemoteAddr = "127.0.0.1:55555"
	req.Host = "127.0.0.1:49152"
	if token != "" {
		req.Header.Set(uiTokenHeader, token)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestUIRejectsNonLoopbackAndBadHost(t *testing.T) {
	h := newUIHandler(newUITestApp(t), testUIToken)

	req := httptest.NewRequest(http.MethodGet, "/api/status", nil)
	req.RemoteAddr = "100.64.0.7:55555" // tailnet address, not loopback
	req.Host = "127.0.0.1:49152"
	req.Header.Set(uiTokenHeader, testUIToken)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Errorf("non-loopback RemoteAddr: status %d, want 403", rec.Code)
	}

	// DNS-rebinding shape: loopback socket, attacker Host.
	req = httptest.NewRequest(http.MethodGet, "/api/status", nil)
	req.RemoteAddr = "127.0.0.1:55555"
	req.Host = "evil.example.com"
	req.Header.Set(uiTokenHeader, testUIToken)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Errorf("non-loopback Host: status %d, want 403", rec.Code)
	}

	// Static files get the same loopback treatment.
	req = httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = "192.168.1.20:55555"
	req.Host = "127.0.0.1:49152"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Errorf("non-loopback static: status %d, want 403", rec.Code)
	}
}

func TestUIRequiresTokenAndSendsNoCORS(t *testing.T) {
	h := newUIHandler(newUITestApp(t), testUIToken)
	for _, token := range []string{"", "wrong-token", testUIToken + "x"} {
		rec := uiRequest(t, h, http.MethodGet, "/api/status", "", token)
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("token %q: status %d, want 401", token, rec.Code)
		}
		if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "" {
			t.Errorf("CORS header present: %q", got)
		}
	}
	rec := uiRequest(t, h, http.MethodOptions, "/api/status", "", testUIToken)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("OPTIONS: status %d, want 405", rec.Code)
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Errorf("CORS header on OPTIONS: %q", got)
	}
}

func TestUIStatusShapeAndNoSecrets(t *testing.T) {
	t.Setenv("WINPOD_SENTRY_DSN", "https://publickey@o0.ingest.sentry.io/42")
	app := newUITestApp(t)
	h := newUIHandler(app, testUIToken)

	rec := uiRequest(t, h, http.MethodGet, "/api/status", "", testUIToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, secret := range []string{
		"SECRET_HASH_VALUE", "TOKEN_KEY_SECRET", "REFRESH_HASH_SECRET",
		"publickey", "ingest.sentry.io",
	} {
		if strings.Contains(body, secret) {
			t.Errorf("status body leaks %q", secret)
		}
	}
	var st map[string]any
	if err := json.Unmarshal([]byte(body), &st); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{
		"version", "paused", "mcp_url", "pairing_code", "pairing",
		"clients", "client_count", "token_count", "registered_count",
		"tailscale", "last_actions", "update", "sentry",
	} {
		if _, ok := st[key]; !ok {
			t.Errorf("status missing key %q", key)
		}
	}
	if st["version"] != serverVersion {
		t.Errorf("version = %v, want %v", st["version"], serverVersion)
	}
	if st["mcp_url"] != "https://winpod.example.ts.net/mcp" {
		t.Errorf("mcp_url = %v", st["mcp_url"])
	}
	if st["pairing_code"] != "482913" {
		t.Errorf("pairing_code = %v", st["pairing_code"])
	}
	if st["client_count"] != float64(2) || st["token_count"] != float64(3) || st["registered_count"] != float64(3) {
		t.Errorf("counts = %v/%v/%v, want 2/3/3",
			st["client_count"], st["token_count"], st["registered_count"])
	}
	if st["update"] == nil {
		t.Errorf("update = nil, want wired update status object")
	}
	if st["settings"] == nil {
		t.Errorf("settings missing from status")
	}
	pairing, _ := st["pairing"].(map[string]any)
	if pairing["failures"] != float64(3) {
		t.Errorf("pairing.failures = %v, want 3", pairing["failures"])
	}
	sentry, _ := st["sentry"].(map[string]any)
	if sentry["configured"] != true || sentry["state"] == "" || sentry["message"] == "" {
		t.Errorf("sentry = %v, want configured with state/message", sentry)
	}
	clients, _ := st["clients"].([]any)
	if len(clients) != 2 {
		t.Fatalf("clients = %v, want 2 paired clients", clients)
	}
	first, _ := clients[0].(map[string]any)
	if first["client_id"] != "c1" || first["client_name"] != "Reader Plus" || first["created_at"] != float64(1000) {
		t.Errorf("clients[0] = %v", first)
	}
	scopes, _ := first["scopes"].([]any)
	if len(scopes) != 2 || scopes[0] != scopeRead || scopes[1] != scopeControl {
		t.Errorf("c1 scopes = %v, want [%s %s] aggregated+normalized", scopes, scopeRead, scopeControl)
	}
	second, _ := clients[1].(map[string]any)
	scopes, _ = second["scopes"].([]any)
	if len(scopes) != 1 || scopes[0] != scopeRead {
		t.Errorf("c2 scopes = %v, want [%s]", scopes, scopeRead)
	}
	actions, _ := st["last_actions"].([]any)
	if len(actions) != 1 {
		t.Errorf("last_actions = %v, want 1 entry", actions)
	}
}

func TestUIPauseRevokeRotateUnlock(t *testing.T) {
	app := newUITestApp(t)
	h := newUIHandler(app, testUIToken)

	rec := uiRequest(t, h, http.MethodPost, "/api/pause", `{"paused":true}`, testUIToken)
	if rec.Code != http.StatusOK || !app.isPaused() {
		t.Fatalf("pause: status %d paused=%v", rec.Code, app.isPaused())
	}
	rec = uiRequest(t, h, http.MethodPost, "/api/pause", `{"paused":false}`, testUIToken)
	if rec.Code != http.StatusOK || app.isPaused() {
		t.Fatalf("resume: status %d paused=%v", rec.Code, app.isPaused())
	}
	rec = uiRequest(t, h, http.MethodPost, "/api/pause", `{}`, testUIToken)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("pause without field: status %d, want 400", rec.Code)
	}
	rec = uiRequest(t, h, http.MethodGet, "/api/pause", "", testUIToken)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET pause: status %d, want 405", rec.Code)
	}

	rec = uiRequest(t, h, http.MethodPost, "/api/revoke", `{"client_id":"c1"}`, testUIToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("revoke: status %d: %s", rec.Code, rec.Body.String())
	}
	if st := app.controlStatus(); st.ClientCount != 1 || st.TokenCount != 1 {
		t.Errorf("after revoke c1: clients=%d tokens=%d, want 1/1", st.ClientCount, st.TokenCount)
	}

	rec = uiRequest(t, h, http.MethodPost, "/api/unlock", `{}`, testUIToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("unlock: status %d", rec.Code)
	}
	if got := app.controlStatus().Pairing.Failures; got != 0 {
		t.Errorf("after unlock failures=%d, want 0", got)
	}

	rec = uiRequest(t, h, http.MethodPost, "/api/rotate", `{}`, testUIToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("rotate: status %d", rec.Code)
	}
	var rotated struct {
		PairingCode string `json:"pairing_code"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &rotated); err != nil {
		t.Fatal(err)
	}
	current, err := app.currentPairingCode()
	if err != nil || rotated.PairingCode != current || !isSixDigits(rotated.PairingCode) {
		t.Errorf("rotate returned %q, current %q (err %v)", rotated.PairingCode, current, err)
	}

	rec = uiRequest(t, h, http.MethodPost, "/api/revoke-all", `{}`, testUIToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("revoke-all: status %d", rec.Code)
	}
	if st := app.controlStatus(); st.ClientCount != 0 || st.TokenCount != 0 || st.RegisteredCount != 0 {
		t.Errorf("after revoke-all: %+v, want all zero", st)
	}
}

func TestUIUpdateUnavailableWithoutHook(t *testing.T) {
	savedAction, savedStatus := uiUpdateActionHook, uiUpdateStatusHook
	uiUpdateActionHook, uiUpdateStatusHook = nil, nil
	t.Cleanup(func() { uiUpdateActionHook, uiUpdateStatusHook = savedAction, savedStatus })

	h := newUIHandler(newUITestApp(t), testUIToken)
	rec := uiRequest(t, h, http.MethodPost, "/api/update", `{"action":"check"}`, testUIToken)
	if rec.Code != http.StatusNotImplemented {
		t.Fatalf("update: status %d, want 501: %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Error   string `json:"error"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Error == "" || out.Message != "Update loop not available in this build" {
		t.Errorf("update body = %+v", out)
	}
}

func TestUIStaticAndRealLoopbackServer(t *testing.T) {
	app := newUITestApp(t)
	h := newUIHandler(app, testUIToken)
	rec := uiRequest(t, h, http.MethodGet, "/", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("static /: status %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "text/html") {
		t.Errorf("static / content-type %q", ct)
	}

	rawURL, err := app.startUI()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(stopUI)
	u, err := url.Parse(rawURL)
	if err != nil {
		t.Fatal(err)
	}
	if u.Scheme != "http" || u.Hostname() != "127.0.0.1" || u.Port() == "" || u.Port() == "0" {
		t.Fatalf("ui URL %q is not http://127.0.0.1:<random-port>/...", rawURL)
	}
	token := strings.TrimPrefix(u.Fragment, "t=")
	if len(token) < 32 {
		t.Fatalf("ui token in fragment too short: %q", u.Fragment)
	}
	// Second call returns the same running server, not a new port/token.
	again, err := app.startUI()
	if err != nil || again != rawURL {
		t.Errorf("second startUI = %q, %v; want %q", again, err, rawURL)
	}

	req, _ := http.NewRequest(http.MethodGet, "http://"+u.Host+"/api/status", nil)
	req.Header.Set(uiTokenHeader, token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("real loopback status: %d", resp.StatusCode)
	}
}

// Debug console "Clear activity" (DroidPod parity) empties last_actions.
func TestUIClearActivity(t *testing.T) {
	app := newUITestApp(t)
	h := newUIHandler(app, testUIToken)
	if got := len(app.lastActionsSnapshot()); got != 1 {
		t.Fatalf("seeded last_actions = %d, want 1", got)
	}
	rec := uiRequest(t, h, http.MethodPost, "/api/clear-activity", "{}", testUIToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("clear-activity status = %d, body %s", rec.Code, rec.Body)
	}
	if got := len(app.lastActionsSnapshot()); got != 0 {
		t.Fatalf("last_actions after clear = %d, want 0", got)
	}
	if rec := uiRequest(t, h, http.MethodGet, "/api/clear-activity", "", testUIToken); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET clear-activity status = %d, want 405", rec.Code)
	}
}
