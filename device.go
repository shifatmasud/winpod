package main

import (
	"crypto/rand"
	"encoding/base32"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

const (
	deviceGrantType       = "urn:ietf:params:oauth:grant-type:device_code"
	deviceTTL             = 10 * time.Minute
	deviceInterval        = 5 * time.Second
	maxDeviceGrants       = 128
	deviceStartsPerWindow = 3
	deviceStartWindow     = time.Minute
)

// RFC 8628. Only the client sees the device code. The browser can
// approve a request by user code but cannot collect its tokens.
type deviceGrant struct {
	clientID, scope, userCode string
	expires, nextPoll         time.Time
	interval                  time.Duration
	approved, denied          bool
}

func (a *App) expireDevicesLocked(now time.Time) {
	for k, g := range a.devices {
		if !now.Before(g.expires) {
			delete(a.devices, k)
		}
	}
}

// allowDeviceStartLocked is a small fixed-window limiter for new device
// requests. At three starts per minute an attacker can keep at most about
// thirty of the 128 slots occupied before earlier requests expire. The caller
// holds a.mu.
func (a *App) allowDeviceStartLocked(now time.Time) bool {
	if a.deviceWindowStart.IsZero() || now.Before(a.deviceWindowStart) || now.Sub(a.deviceWindowStart) >= deviceStartWindow {
		a.deviceWindowStart = now
		a.deviceWindowCount = 0
	}
	if a.deviceWindowCount >= deviceStartsPerWindow {
		return false
	}
	a.deviceWindowCount++
	return true
}

func (a *App) handleDevice(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		oauthError(w, 405, "method_not_allowed", "")
		return
	}
	raw, err := readBody(w, r, maxTokenBody, a.bodyTimeout)
	if err != nil {
		oauthError(w, bodyErrorStatus(err), "invalid_request", "")
		return
	}
	form, err := url.ParseQuery(string(raw))
	if err != nil || len(form["scope"]) > 1 {
		oauthError(w, 400, "invalid_request", "")
		return
	}
	id, secret, sent := clientCredentials(r, form)
	// The device flow default is read+write full access like DroidPod
	// (owner approves with the pairing code), and it accepts the same scope
	// vocabulary as the browser flow, including the fine-grained capability
	// scopes. Unknown values are rejected rather than silently dropped:
	// a client that thinks it is narrowing its grant must not end up
	// holding a wider one because of a typo.
	scope := scopeFull
	if raw := strings.TrimSpace(form.Get("scope")); raw != "" {
		order := scopeOrder()
		for _, s := range strings.Fields(raw) {
			if _, known := order[s]; !known {
				oauthError(w, 400, "invalid_scope", "")
				return
			}
		}
		scope = normalizeScope(raw)
	}
	a.mu.Lock()
	if a.isPaused() {
		a.mu.Unlock()
		oauthError(w, 503, "temporarily_unavailable", pausedMessage)
		return
	}
	if id == "" || a.clientAuthProblemLocked(id, id, secret, sent) != "" {
		a.mu.Unlock()
		oauthError(w, 401, "invalid_client", "")
		return
	}
	if !slices.Contains(a.state.Clients[id].GrantTypes, deviceGrantType) {
		a.mu.Unlock()
		oauthError(w, 400, "unauthorized_client", "Register for the device grant first.")
		return
	}
	now := a.now()
	a.expireDevicesLocked(now)
	// The rate limiter is checked first because rejecting there has no side
	// effects. The replacement deletion still happens before the count check:
	// a retry is net-neutral on the table, so a client replacing its own
	// pending request must not be turned away just because other requests fill
	// it. Deleting only after the limiter means a rejected retry keeps its
	// earlier request instead of losing it for nothing.
	if !a.allowDeviceStartLocked(now) {
		a.mu.Unlock()
		oauthError(w, 429, "temporarily_unavailable", "Too many new device requests; try again later.")
		return
	}
	// Retrying the flow replaces the client's earlier request instead of
	// occupying another slot.
	for key, grant := range a.devices {
		if grant.clientID == id {
			delete(a.devices, key)
		}
	}
	if len(a.devices) >= maxDeviceGrants {
		a.mu.Unlock()
		oauthError(w, 429, "temporarily_unavailable", "Too many pending requests.")
		return
	}
	code := randomB64(32)
	// 60 random bits, grouped for manual entry.
	var b [8]byte
	rand.Read(b[:])
	s := base32.StdEncoding.EncodeToString(b[:])
	user := s[:4] + "-" + s[4:8] + "-" + s[8:12]
	a.devices[tokenHash(code)] = &deviceGrant{clientID: id, scope: scope, userCode: user,
		expires: now.Add(deviceTTL), interval: deviceInterval, nextPoll: now.Add(deviceInterval)}
	a.mu.Unlock()
	uri := a.baseURL(r) + "/oauth/verify"
	writeJSON(w, 200, map[string]any{
		"device_code":               code,
		"user_code":                 user,
		"verification_uri":          uri,
		"verification_uri_complete": uri + "?user_code=" + user,
		"expires_in":                int(deviceTTL / time.Second),
		"interval":                  int(deviceInterval / time.Second),
	})
}

func devicePage(w http.ResponseWriter, status int, title, body string) {
	writeConsentPage(w, status, consentHead+consentBrandMark+"<h1>"+esc(title)+"</h1></div>"+body, true)
}

func (a *App) handleVerify(w http.ResponseWriter, r *http.Request) {
	if a.isPaused() {
		devicePage(w, 503, "Pairing paused", pausedPageMessage)
		return
	}
	var form url.Values
	switch r.Method {
	case http.MethodGet:
		form = r.URL.Query()
		if form.Get("user_code") == "" {
			devicePage(w, 200, "Connect to WinPod", `<form method="get" action="/oauth/verify"><label for="request">Request code from your agent</label><input type="text" id="request" name="user_code" required pattern="[A-Za-z2-7]{4}-?[A-Za-z2-7]{4}-?[A-Za-z2-7]{4}" maxlength="14" style="font-size:16px;letter-spacing:.08em" placeholder="XXXX-XXXX-XXXX"><button>Review request</button></form>`)
			return
		}
	case http.MethodPost:
		raw, err := readBody(w, r, maxAuthorizeBody, a.bodyTimeout)
		if err != nil {
			devicePage(w, bodyErrorStatus(err), "Cannot read request", "Try again.")
			return
		}
		form, err = url.ParseQuery(string(raw))
		if err != nil {
			devicePage(w, 400, "Invalid request", "Try again.")
			return
		}
	default:
		oauthError(w, 405, "method_not_allowed", "")
		return
	}
	user := strings.ToUpper(strings.TrimSpace(form.Get("user_code")))
	if len(user) == 12 {
		user = user[:4] + "-" + user[4:8] + "-" + user[8:]
	}
	invalid := func() {
		devicePage(w, 400, "Request unavailable", "Check the request code or start a new connection in your agent.")
	}
	a.mu.Lock()
	a.expireDevicesLocked(a.now())
	var key string
	var d consentData
	for k, g := range a.devices {
		if g.userCode == user && !g.approved && !g.denied {
			key = k
			d = consentData{ClientID: g.clientID, ClientName: a.state.Clients[g.clientID].ClientName, Scope: g.scope, UserCode: g.userCode}
			break
		}
	}
	a.mu.Unlock()
	if key == "" {
		invalid()
		return
	}
	if r.Method == http.MethodGet {
		renderConsent(w, 200, d)
		return
	}
	// Validate the request before the pairing code is checked: approval
	// consumes and rotates the code, and none of that should happen for a
	// request that is already expired or decided.
	a.mu.Lock()
	g := a.devices[key]
	valid := g != nil && !g.approved && !g.denied && a.now().Before(g.expires) && !a.isPaused()
	a.mu.Unlock()
	if !valid {
		invalid()
		return
	}

	deny := form.Get("deny") == "1"
	if len(form["grant_scope"]) > 1 {
		devicePage(w, 400, "Request unavailable", "Check the request code or start a new connection in your agent.")
		return
	}
	grantedScope := d.Scope
	if !deny {
		gs, ok := resolveGrantedScope(d.Scope, form.Get("grant_scope"))
		if !ok {
			devicePage(w, 400, "Request unavailable", "That permission choice is not available for this request.")
			return
		}
		grantedScope = gs
		d.Scope = gs
	}
	if !deny && !a.approvePairing(w, d, form.Get("pairing_code")) {
		return
	}

	// The approval overlaps expiry, revocation or another decision, so the
	// request state is checked again before marking it.
	a.mu.Lock()
	g = a.devices[key]
	if g == nil || g.approved || g.denied || !a.now().Before(g.expires) || a.isPaused() {
		a.mu.Unlock()
		invalid()
		return
	}
	g.approved, g.denied = !deny, deny
	if !deny {
		g.scope = grantedScope
	}
	a.mu.Unlock()
	if deny {
		devicePage(w, 200, "Request declined", "You can close this page.")
		return
	}
	devicePage(w, 200, "Request approved", "Return to your agent to confirm the connection. You can close this page.")
}

func (a *App) exchangeDevice(w http.ResponseWriter, r *http.Request, form url.Values) {
	w.Header().Set("Cache-Control", "no-store")
	id, secret, sent := clientCredentials(r, form)
	if id == "" || len(form["device_code"]) != 1 || form.Get("device_code") == "" {
		oauthError(w, 400, "invalid_request", "")
		return
	}
	key := tokenHash(form.Get("device_code"))
	a.mu.Lock()
	grant := a.devices[key]
	now := a.now()
	var problem string
	switch {
	case a.isPaused():
		problem = "temporarily_unavailable"
	case a.clientAuthProblemLocked(id, id, secret, sent) != "":
		problem = "invalid_client"
	case grant == nil:
		problem = "expired_token"
	case grant.clientID != id:
		problem = "invalid_grant"
	case !now.Before(grant.expires):
		delete(a.devices, key)
		problem = "expired_token"
	case grant.denied:
		delete(a.devices, key)
		problem = "access_denied"
	case now.Before(grant.nextPoll):
		grant.interval += 5 * time.Second
		grant.nextPoll = now.Add(grant.interval)
		problem = "slow_down"
	case !grant.approved:
		grant.nextPoll = now.Add(grant.interval)
		problem = "authorization_pending"
	default:
		delete(a.devices, key)
		access, refresh := a.issueTokensLocked(id, grant.scope, now)
		_ = a.saveStateLocked()
		a.mu.Unlock()
		writeTokens(w, access, refresh, grant.scope)
		return
	}
	a.mu.Unlock()
	oauthError(w, 400, problem, "")
}
