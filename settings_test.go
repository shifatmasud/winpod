package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Owner settings default to the safe DroidPod-parity state and persist.
func TestOwnerSettingsDefaultsPersistAndValidate(t *testing.T) {
	dir := t.TempDir()
	app := newApp(dir)
	s := app.ownerSettings()
	if !s.GuardSensitiveApps || !s.ControlIndicator || !s.KeepAwake || !s.UpdateChecks {
		t.Fatalf("defaults = %+v, want guard/indicator/keep-awake/update-checks on", s)
	}
	if s.NetworkMode != modeFunnel || s.Hostname != "winpod" || s.WebhookURL != "" || s.WebhookHasSecret {
		t.Fatalf("default network/webhook = %+v", s)
	}
	off := false
	upd := ownerSettingsUpdate{
		GuardSensitiveApps: &off,
		NetworkMode:        strPtr(modeTailnet),
		Hostname:           strPtr("my-pc"),
		WebhookURL:         strPtr("https://example.com/hook"),
		WebhookSecret:      strPtr("whsec-test"),
		WebhookApps:        strPtr("notepad.exe, chrome.exe"),
	}
	got, err := app.updateOwnerSettings(upd)
	if err != nil {
		t.Fatal(err)
	}
	if got.GuardSensitiveApps || got.NetworkMode != modeTailnet || got.Hostname != "my-pc" || !got.WebhookHasSecret {
		t.Fatalf("updated = %+v", got)
	}
	// Secret is stored for signing but never handed back to the UI shape.
	if strings.Contains(got.WebhookURL+got.WebhookApps, "whsec-test") {
		t.Fatal("secret leaked into settings view")
	}
	reloaded := newApp(dir)
	if s := reloaded.ownerSettings(); s.GuardSensitiveApps || s.NetworkMode != modeTailnet || s.Hostname != "my-pc" || !s.WebhookHasSecret {
		t.Fatalf("reloaded = %+v, settings did not persist", s)
	}
	// Blank secret on a later save keeps the saved secret.
	if _, err := reloaded.updateOwnerSettings(ownerSettingsUpdate{WebhookURL: strPtr("https://example.com/other")}); err != nil {
		t.Fatal(err)
	}
	if !reloaded.ownerSettings().WebhookHasSecret {
		t.Fatal("blank secret cleared the saved secret")
	}
	for name, bad := range map[string]ownerSettingsUpdate{
		"mode":     {NetworkMode: strPtr("public")},
		"hostname": {Hostname: strPtr("-bad host!")},
		"webhook":  {WebhookURL: strPtr("ftp://example.com/hook")},
		"userinfo": {WebhookURL: strPtr("https://user:pass@example.com/hook")},
	} {
		if _, err := app.updateOwnerSettings(bad); err == nil {
			t.Errorf("%s: invalid update accepted", name)
		}
	}
}

func strPtr(s string) *string { return &s }

// Saved network settings apply on the next start; explicit env wins.
func TestResolveNetworkSettingsPrecedence(t *testing.T) {
	saved := ownerSettings{NetworkMode: modeTailnet, Hostname: "saved-pc"}
	mode, host := resolveNetworkSettings("", "", saved)
	if mode != modeTailnet || host != "saved-pc" {
		t.Errorf("saved: %s/%s", mode, host)
	}
	mode, host = resolveNetworkSettings(modeFunnel, "env-pc", saved)
	if mode != modeFunnel || host != "env-pc" {
		t.Errorf("env must win: %s/%s", mode, host)
	}
	mode, host = resolveNetworkSettings("", "", ownerSettings{})
	if mode != modeFunnel || host != "winpod" {
		t.Errorf("defaults: %s/%s", mode, host)
	}
}

// The sensitive-app guard is backend-real: foreground banking/2FA/password
// windows refuse input and capture while it is on, and pass while off.
func TestSensitiveAppGuardBlocksForeground(t *testing.T) {
	for _, proc := range []string{"1Password.exe", "Bitwarden.exe", "Authy Desktop.exe", "Ledger Live.exe", "KeePassXC.exe"} {
		if !isSensitiveApp(windowInfo{Process: proc, Title: "Vault"}) {
			t.Errorf("%s not classified sensitive", proc)
		}
	}
	if isSensitiveApp(windowInfo{Process: "notepad.exe", Title: "notes.txt - Notepad"}) {
		t.Error("notepad classified sensitive")
	}
	info := pcInfo{Foreground: &windowInfo{Process: "1Password.exe", Title: "1Password", Bounds: [4]int{0, 0, 800, 600}}}
	if err := checkSensitiveGuard(info, true); err == nil {
		t.Error("guard on: sensitive foreground allowed")
	}
	if err := checkSensitiveGuard(info, false); err != nil {
		t.Errorf("guard off: %v", err)
	}
}

// Keep-awake is desired only while enabled, unpaused and an agent is active.
func TestDesiredKeepAwake(t *testing.T) {
	cases := []struct{ enabled, paused, connected, want bool }{
		{true, false, true, true},
		{true, true, true, false}, // pause releases immediately
		{true, false, false, false},
		{false, false, true, false},
	}
	for _, c := range cases {
		if got := desiredKeepAwake(c.enabled, c.paused, c.connected); got != c.want {
			t.Errorf("desiredKeepAwake(%v,%v,%v)=%v want %v", c.enabled, c.paused, c.connected, got, c.want)
		}
	}
}

// Webhook deliveries are signed, carry no typed text/summary, and honour
// the apps filter.
func TestWebhookDeliverySignedAndFiltered(t *testing.T) {
	var body, sig string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		body, sig = string(b), r.Header.Get("X-WinPod-Signature")
	}))
	defer srv.Close()
	app := newApp(t.TempDir())
	if _, err := app.updateOwnerSettings(ownerSettingsUpdate{
		WebhookURL: strPtr(srv.URL), WebhookSecret: strPtr("whsec-test"),
	}); err != nil {
		t.Fatal(err)
	}
	if err := app.deliverWebhook(webhookEvent{Type: "agent_action", Tool: "pc_click", Outcome: "sent", App: "notepad.exe"}); err != nil {
		t.Fatal(err)
	}
	mac := hmac.New(sha256.New, []byte("whsec-test"))
	mac.Write([]byte(body))
	if want := "sha256=" + hex.EncodeToString(mac.Sum(nil)); sig != want {
		t.Errorf("signature = %q want %q", sig, want)
	}
	if !strings.Contains(body, `"tool":"pc_click"`) || strings.Contains(body, "summary") {
		t.Errorf("body = %s", body)
	}
	if _, err := app.updateOwnerSettings(ownerSettingsUpdate{WebhookApps: strPtr("chrome.exe")}); err != nil {
		t.Fatal(err)
	}
	body = ""
	if err := app.deliverWebhook(webhookEvent{Type: "agent_action", Tool: "pc_click", Outcome: "sent", App: "notepad.exe"}); err != nil {
		t.Fatal(err)
	}
	if body != "" {
		t.Errorf("apps filter let notepad through: %s", body)
	}
	// Paused: no agent events leave the PC.
	app.setPaused(true)
	if err := app.deliverWebhook(webhookEvent{Type: "agent_action", Tool: "pc_click", Outcome: "sent", App: "chrome.exe"}); err != nil {
		t.Fatal(err)
	}
	if body != "" {
		t.Errorf("paused webhook delivered: %s", body)
	}
}

// UI settings endpoint round-trips through the backend and the status
// shape carries settings without the webhook secret.
func TestUISettingsEndpoint(t *testing.T) {
	app := newUITestApp(t)
	h := newUIHandler(app, testUIToken)
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer hook.Close()
	rec := uiRequest(t, h, http.MethodPost, "/api/settings",
		`{"guard_sensitive_apps":false,"keep_awake":false,"network_mode":"tailnet","hostname":"my-pc","webhook_url":"`+hook.URL+`","webhook_secret":"whsec-ui","webhook_apps":"chrome.exe"}`, testUIToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("settings POST %d: %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "whsec-ui") {
		t.Fatal("settings response leaks webhook secret")
	}
	s := app.ownerSettings()
	if s.GuardSensitiveApps || s.KeepAwake || s.NetworkMode != modeTailnet || s.Hostname != "my-pc" || !s.WebhookHasSecret {
		t.Fatalf("backend settings = %+v", s)
	}
	rec = uiRequest(t, h, http.MethodGet, "/api/status", "", testUIToken)
	if !strings.Contains(rec.Body.String(), `"settings"`) || strings.Contains(rec.Body.String(), "whsec-ui") {
		t.Fatalf("status settings missing or leaking: %s", rec.Body.String())
	}
	rec = uiRequest(t, h, http.MethodPost, "/api/settings", `{"network_mode":"bogus"}`, testUIToken)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bogus mode status %d want 400", rec.Code)
	}
	rec = uiRequest(t, h, http.MethodPost, "/api/webhook/test", `{}`, testUIToken)
	if rec.Code == http.StatusNotFound {
		t.Fatal("webhook test endpoint missing")
	}
}
