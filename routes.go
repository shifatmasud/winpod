package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"time"
)

// The public routes, one function each. ServeHTTP in main.go only picks one.

// handleHealth answers "/" and "/health". Without a valid token it says only
// that the service is up; the PC's status is for paired clients.
func (a *App) handleHealth(w http.ResponseWriter, r *http.Request) {
	if !a.checkBearer(r) {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":      true,
			"service": "winpod",
		})
		return
	}
	if a.isPaused() {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":      true,
			"service": "winpod",
			"paused":  true,
		})
		return
	}
	st, err := a.callBackend(r.Context(), "status", nil, rpcCaller{})
	out := map[string]any{
		"ok":         true,
		"standalone": true,
		"mcpUrl":     a.baseURL(r) + "/mcp",
	}
	if err != nil {
		out["backendReady"] = false
		out["backendError"] = err.Error()
	} else {
		out["backendReady"] = true
		var parsed any
		_ = json.Unmarshal(st, &parsed)
		out["pc"] = parsed
	}
	writeJSON(w, http.StatusOK, out)
}

// handleResourceMetadata is the OAuth protected-resource document (RFC 9728).
func (a *App) handleResourceMetadata(w http.ResponseWriter, r *http.Request) {
	base := a.baseURL(r)
	writeJSON(w, http.StatusOK, map[string]any{
		"resource":                 base + "/mcp",
		"authorization_servers":    []string{base},
		"bearer_methods_supported": []string{"header"},
		"scopes_supported":         append([]string{scopeRead, scopeControl}, capabilityScopes...),
	})
}

// handleServerMetadata is the OAuth authorization-server document (RFC 8414).
func (a *App) handleServerMetadata(w http.ResponseWriter, r *http.Request) {
	base := a.baseURL(r)
	writeJSON(w, http.StatusOK, map[string]any{
		"issuer":                                base,
		"device_authorization_endpoint":         base + "/oauth/device",
		"authorization_endpoint":                base + "/oauth/authorize",
		"token_endpoint":                        base + "/oauth/token",
		"registration_endpoint":                 base + "/oauth/register",
		"response_types_supported":              []string{"code"},
		"grant_types_supported":                 []string{"authorization_code", "refresh_token", deviceGrantType},
		"token_endpoint_auth_methods_supported": []string{"none", "client_secret_post", "client_secret_basic"},
		"code_challenge_methods_supported":      []string{"S256"},
		"scopes_supported":                      append([]string{scopeRead, scopeControl}, capabilityScopes...),
	})
}

// allowRegisterLocked enforces the global dynamic-registration rate limit.
// The limiter is deliberately not per remote address: behind Funnel the server
// cannot see a useful client address, and the resource being protected is the
// synchronized state-file write performed for each accepted registration.
// The caller holds a.mu.
func (a *App) allowRegisterLocked(now time.Time) bool {
	if a.registerWindowStart.IsZero() || now.Before(a.registerWindowStart) || now.Sub(a.registerWindowStart) >= time.Hour {
		a.registerWindowStart = now
		a.registerWindowCount = 0
	}
	limit := a.registrationsPerHour
	if limit <= 0 {
		limit = defaultRegistrationsPerHour
	}
	if a.registerWindowCount >= limit {
		return false
	}
	a.registerWindowCount++
	return true
}

// handleRegister is dynamic client registration (RFC 7591). Anyone can call
// it, so a registration is worth nothing until it is paired, and unpaired
// ones are capped.
func (a *App) handleRegister(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method_not_allowed"})
		return
	}
	raw, err := readBody(w, r, maxRegisterBody, a.bodyTimeout)
	if err != nil {
		writeJSON(w, bodyErrorStatus(err), map[string]any{"error": "invalid_request", "error_description": "registration body must be one JSON object"})
		return
	}
	var body map[string]any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&body); err != nil || body == nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_request", "error_description": "registration body must be one JSON object"})
		return
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_request", "error_description": "registration body must be one JSON object"})
		return
	}
	clientID := "client_" + randomB64(12)
	authMethod, _ := body["token_endpoint_auth_method"].(string)
	if authMethod == "" {
		authMethod = "none"
	}
	clientSecret := ""
	if authMethod != "none" {
		clientSecret = randomB64(24)
	}
	clientName, _ := body["client_name"].(string)
	if clientName == "" {
		clientName = "MCP Client"
	}
	var redirects []string
	if rawRedirects, ok := body["redirect_uris"].([]any); ok {
		for _, v := range rawRedirects {
			if s, ok := v.(string); ok {
				redirects = append(redirects, s)
			}
		}
	}
	// A device-only client has no browser callback.
	grants := []string{"authorization_code", "refresh_token"}
	responses := []string{"code"}
	if requested, ok := body["grant_types"].([]any); ok {
		device, code := false, false
		for _, g := range requested {
			device = device || g == deviceGrantType
			code = code || g == "authorization_code"
		}
		if device {
			if !code {
				grants = []string{"refresh_token"}
				responses = []string{}
				redirects = []string{}
			}
			grants = append(grants, deviceGrantType)
		}
	}
	if len(redirects) == 0 && len(responses) > 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_redirect_uri", "error_description": "redirect_uris is required"})
		return
	}
	for _, ru := range redirects {
		if !validRedirectURI(ru) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_redirect_uri", "error_description": "unsupported redirect_uri: " + ru})
			return
		}
	}
	rec := OAuthClient{
		ClientID:                clientID,
		SecretRequired:          clientSecret != "",
		ClientName:              clientName,
		RedirectURIs:            redirects,
		GrantTypes:              grants,
		ResponseTypes:           responses,
		TokenEndpointAuthMethod: authMethod,
		CreatedAt:               a.now().Unix(),
	}
	if clientSecret != "" {
		rec.ClientSecretHash = tokenHash(clientSecret)
	}
	a.mu.Lock()
	if !a.allowRegisterLocked(a.now()) {
		a.mu.Unlock()
		writeJSON(w, http.StatusTooManyRequests, map[string]any{"error": "temporarily_unavailable", "error_description": "too many client registrations; try again later"})
		return
	}
	a.state.Clients[clientID] = rec
	pruned := a.pruneUnlinkedLocked(clientID)
	_ = a.saveStateLocked()
	a.mu.Unlock()
	// The answer is the only place the secret itself appears.
	rec.ClientSecret, rec.ClientSecretHash, rec.SecretRequired = clientSecret, "", false
	log.Printf("[OAuth] Registered client %s (%q)", clientID, clientName)
	if pruned > 0 {
		log.Printf("[OAuth] Dropped %d unpaired registration(s) over the limit of %d", pruned, maxUnlinkedClients)
	}
	writeJSON(w, http.StatusCreated, rec)
}

// handleMCP serves the MCP endpoint to a paired client: POST carries JSON-RPC,
// GET opens the server-to-client event stream, DELETE ends a session. It
// reports false for any other method, which the caller answers as not found.
func (a *App) handleMCP(w http.ResponseWriter, r *http.Request) bool {
	caller, ok := a.authenticateBearer(r)
	if !ok {
		setCORS(w)
		w.Header().Set("WWW-Authenticate", fmt.Sprintf(`Bearer resource_metadata="%s/.well-known/oauth-protected-resource"`, a.baseURL(r)))
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthorized"})
		return true
	}
	if a.isPaused() {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{
			"error":   "server_paused",
			"message": pausedMessage,
		})
		return true
	}
	if r.Method == http.MethodDelete {
		setCORS(w)
		w.WriteHeader(http.StatusOK)
		return true
	}
	switch r.Method {
	case http.MethodGet:
		a.serveMCPStream(w, r)
		return true
	case http.MethodPost:
		a.serveMCPPost(w, r, caller)
		return true
	}
	return false
}

// serveMCPStream keeps the event stream open until the client goes away.
// WinPod has nothing to push on it; the pings keep proxies from closing it.
func (a *App) serveMCPStream(w http.ResponseWriter, r *http.Request) {
	setCORS(w)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	flusher, _ := w.(http.Flusher)
	_, _ = w.Write([]byte(": connected\n\n"))
	if flusher != nil {
		flusher.Flush()
	}
	ticker := time.NewTicker(25 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
			_, _ = w.Write([]byte(": ping\n\n"))
			if flusher != nil {
				flusher.Flush()
			}
		}
	}
}

// serveMCPPost answers one JSON-RPC message or a batch of them.
func (a *App) serveMCPPost(w http.ResponseWriter, r *http.Request, caller rpcCaller) {
	raw, err := readBody(w, r, maxMCPBody, a.bodyTimeout)
	if err != nil {
		code := -32700
		if errors.Is(err, errBodyTooLarge) || errors.Is(err, errBodyTimeout) {
			code = -32600
		}
		writeJSON(w, bodyErrorStatus(err), map[string]any{"jsonrpc": "2.0", "id": nil, "error": map[string]any{"code": code, "message": err.Error()}})
		return
	}
	ctx := withRequestBase(withCaller(r.Context(), caller), a.baseURL(r))
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) > 0 && trimmed[0] == '[' {
		responses, asArray := handleRPCBatch(ctx, trimmed, a.handleRPC)
		if len(responses) == 0 {
			setCORS(w)
			w.WriteHeader(http.StatusAccepted)
		} else if !asArray {
			writeJSON(w, http.StatusBadRequest, responses[0])
		} else {
			writeJSON(w, http.StatusOK, responses)
		}
		return
	}
	if !json.Valid(trimmed) {
		writeJSON(w, http.StatusBadRequest, parseError())
		return
	}
	var single map[string]any
	if err := json.Unmarshal(trimmed, &single); err != nil || single == nil {
		writeJSON(w, http.StatusBadRequest, invalidRPCRequest(nil))
		return
	}
	resp := a.handleRPC(ctx, single)
	if resp == nil {
		setCORS(w)
		w.WriteHeader(http.StatusAccepted)
	} else {
		writeJSON(w, http.StatusOK, resp)
	}
}
