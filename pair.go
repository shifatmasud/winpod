package main

// Client-side pairing - the "pairing state" half of the stdio bridge
// (issue #1). `winpod pair <endpoint>` runs the OAuth device flow from the
// machine the MCP client runs on and writes the issued tokens to the
// pairing file; `winpod bridge` reads the same file and refreshes the
// access token when it lapses.
//
// Unlike the server state, the pairing file must hold the tokens
// themselves - the client proves itself by presenting them. It is written
// 0600 under the user's config dir and never leaves the machine.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	// pairHTTPTimeout bounds each OAuth call of `winpod pair`. They are all
	// quick form posts; nothing here is a long-running tool call.
	pairHTTPTimeout = 30 * time.Second
	// defaultPollInterval applies when the device answer omits one.
	defaultPollInterval = 5 * time.Second
	// refreshAhead is how long before its stored expiry an access token is
	// treated as stale, so it does not die mid-request.
	refreshAhead = time.Minute
)

// pairedServer is one endpoint's credentials in the pairing file. ExpiresAt
// is Unix milliseconds, matching the server state file's convention.
type pairedServer struct {
	ClientID     string `json:"client_id"`
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token,omitempty"`
	ExpiresAt    int64  `json:"expires_at"`
	Scope        string `json:"scope"`
}

type pairingStateFile struct {
	Servers map[string]*pairedServer `json:"servers"`
}

// pairingPath is where pairings live: WINPOD_PAIRING_FILE wins, else a
// pairings.json inside the same per-user directory the server state uses
// (%APPDATA%\WinPod on Windows, the platform config dir elsewhere).
func pairingPath() string {
	if p := os.Getenv("WINPOD_PAIRING_FILE"); p != "" {
		return p
	}
	return filepath.Join(stateDirFor(), "pairings.json")
}

func loadPairingState(path string) (*pairingStateFile, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return &pairingStateFile{Servers: map[string]*pairedServer{}}, nil
	}
	if err != nil {
		return nil, err
	}
	st := &pairingStateFile{Servers: map[string]*pairedServer{}}
	if len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, st); err != nil {
			return nil, fmt.Errorf("cannot parse pairing file %s: %w", path, err)
		}
	}
	if st.Servers == nil {
		st.Servers = map[string]*pairedServer{}
	}
	return st, nil
}

// savePairingState writes through a temporary file like the server state
// writer, so an interrupted save cannot leave a half-written pairing file.
func savePairingState(path string, st *pairingStateFile) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0600)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	if dir, err := os.Open(filepath.Dir(path)); err == nil {
		_ = dir.Sync()
		_ = dir.Close()
	}
	return nil
}

// upsertPairedServer re-reads the file before writing so a pairing finished
// elsewhere (or a refresh in another bridge process) is not lost.
func upsertPairedServer(path, base string, entry *pairedServer) error {
	st, err := loadPairingState(path)
	if err != nil {
		return err
	}
	st.Servers[base] = entry
	return savePairingState(path, st)
}

// normalizeEndpoint accepts "host", "https://host" or either with the /mcp
// suffix, and returns the base URL the endpoints hang off. Plain http is
// refused except to loopback, which the test suite uses; a remote http
// endpoint would send tokens unencrypted.
func normalizeEndpoint(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", errors.New("empty endpoint")
	}
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("cannot parse endpoint %q", raw)
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("endpoint must be a plain base URL (no userinfo, query or fragment): %q", raw)
	}
	if u.Scheme != "https" && !(u.Scheme == "http" && isLoopback(u.Hostname())) {
		return "", fmt.Errorf("endpoint must use https (http is only allowed to a loopback host): %q", raw)
	}
	switch p := strings.TrimSuffix(u.Path, "/"); p {
	case "", "/mcp":
	default:
		return "", fmt.Errorf("unexpected endpoint path %q - give the base URL or the /mcp URL", u.Path)
	}
	// Host is lowercased so differently-cased spellings of the same
	// endpoint do not fork the pairing file into separate entries.
	return u.Scheme + "://" + strings.ToLower(u.Host), nil
}

func isLoopback(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip, err := netip.ParseAddr(host)
	return err == nil && ip.IsLoopback()
}

// pairPost and pairPostForm are the two body shapes the OAuth endpoints
// take: JSON for registration, a form for device and token requests.
func pairPost(client *http.Client, ctx context.Context, endpoint, contentType string, body io.Reader) (int, map[string]any, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, body)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxTokenBody))
	if err != nil {
		return resp.StatusCode, nil, err
	}
	var m map[string]any
	if len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, &m); err != nil {
			return resp.StatusCode, nil, fmt.Errorf("endpoint answered %d with a non-JSON body", resp.StatusCode)
		}
	}
	return resp.StatusCode, m, nil
}

func pairPostForm(client *http.Client, ctx context.Context, endpoint string, form url.Values) (int, map[string]any, error) {
	return pairPost(client, ctx, endpoint, "application/x-www-form-urlencoded", strings.NewReader(form.Encode()))
}

// oauthProblem renders an OAuth error body for a CLI message.
func oauthProblem(status int, m map[string]any) string {
	code, _ := m["error"].(string)
	desc, _ := m["error_description"].(string)
	switch {
	case code != "" && desc != "":
		return fmt.Sprintf("HTTP %d (%s: %s)", status, code, desc)
	case code != "":
		return fmt.Sprintf("HTTP %d (%s)", status, code)
	}
	return fmt.Sprintf("HTTP %d", status)
}

// jsonSeconds reads a JSON number field as a duration.
func jsonSeconds(v any, def time.Duration) time.Duration {
	switch n := v.(type) {
	case float64:
		if n > 0 {
			return time.Duration(n * float64(time.Second))
		}
	case json.Number:
		if f, err := n.Float64(); err == nil && f > 0 {
			return time.Duration(f * float64(time.Second))
		}
	}
	return def
}

// pairConfig carries the run settings so tests can substitute the clock,
// the sleeper and the HTTP client.
type pairConfig struct {
	base      string
	scope     string
	name      string
	statePath string
	http      *http.Client
	sleep     func(time.Duration)
	out       io.Writer
	now       func() time.Time
}

func runPair(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("pair", flag.ContinueOnError)
	fs.SetOutput(out)
	urlFlag := fs.String("url", "", "WinPod endpoint, e.g. https://winpod.<tailnet>.ts.net (positional argument or WINPOD_ENDPOINT also work)")
	scope := fs.String("scope", scopeFull, "OAuth scope to request")
	name := fs.String("name", "WinPod bridge", "client name shown on the consent page")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() > 1 {
		return fmt.Errorf("unexpected extra arguments: %s", strings.Join(fs.Args()[1:], " "))
	}
	if fs.NArg() == 1 && *urlFlag != "" {
		return errors.New("endpoint given both as --url and as an argument")
	}
	raw := *urlFlag
	if raw == "" && fs.NArg() > 0 {
		raw = fs.Arg(0)
	}
	if raw == "" {
		raw = os.Getenv("WINPOD_ENDPOINT")
	}
	if raw == "" {
		return errors.New(`usage: winpod pair [--scope "pc:read pc:control"] <endpoint-url>`)
	}
	base, err := normalizeEndpoint(raw)
	if err != nil {
		return err
	}
	return runPairFlow(&pairConfig{
		base:      base,
		scope:     *scope,
		name:      *name,
		statePath: pairingPath(),
		http:      &http.Client{Timeout: pairHTTPTimeout},
		sleep:     time.Sleep,
		out:       out,
		now:       time.Now,
	})
}

// registerBridgeClient posts a dynamic registration for a public
// (secretless) device-flow client and returns the new client_id.
func registerBridgeClient(c *pairConfig, ctx context.Context) (string, error) {
	regBody, _ := json.Marshal(map[string]any{
		"client_name":                c.name,
		"grant_types":                []string{"refresh_token", deviceGrantType},
		"token_endpoint_auth_method": "none",
	})
	status, m, err := pairPost(c.http, ctx, c.base+"/oauth/register", "application/json", bytes.NewReader(regBody))
	if err != nil {
		return "", fmt.Errorf("register: %w", err)
	}
	if status != http.StatusCreated {
		return "", fmt.Errorf("register: %s", oauthProblem(status, m))
	}
	clientID, _ := m["client_id"].(string)
	if clientID == "" {
		return "", errors.New("register: the answer carried no client_id")
	}
	return clientID, nil
}

// runPairFlow registers (reusing a stored client id when there is one),
// starts the device flow, prints the approval instructions and polls the
// token endpoint until the owner approves, declines or the request expires.
func runPairFlow(c *pairConfig) error {
	ctx := context.Background()
	clientID, reused := "", false
	if st, err := loadPairingState(c.statePath); err == nil {
		if prev := st.Servers[c.base]; prev != nil && prev.ClientID != "" {
			clientID, reused = prev.ClientID, true
		}
	}
	if clientID == "" {
		var err error
		if clientID, err = registerBridgeClient(c, ctx); err != nil {
			return err
		}
	}
	status, d, err := pairPostForm(c.http, ctx, c.base+"/oauth/device", url.Values{
		"client_id": {clientID},
		"scope":     {c.scope},
	})
	// A stored client id the server no longer knows (pruned registration,
	// reset state) is dead weight: drop it and register once more instead
	// of failing every pair attempt with invalid_client.
	if status == http.StatusUnauthorized && reused {
		if clientID, err = registerBridgeClient(c, ctx); err == nil {
			status, d, err = pairPostForm(c.http, ctx, c.base+"/oauth/device", url.Values{
				"client_id": {clientID},
				"scope":     {c.scope},
			})
		}
	}
	if err != nil {
		return fmt.Errorf("device request: %w", err)
	}
	if status != http.StatusOK {
		return fmt.Errorf("device request: %s", oauthProblem(status, d))
	}
	code, _ := d["device_code"].(string)
	userCode, _ := d["user_code"].(string)
	verify, _ := d["verification_uri_complete"].(string)
	if verify == "" {
		verify, _ = d["verification_uri"].(string)
	}
	interval := jsonSeconds(d["interval"], defaultPollInterval)
	expires := jsonSeconds(d["expires_in"], deviceTTL)
	if code == "" || verify == "" {
		return errors.New("device request: the answer carried no verification instructions")
	}
	fmt.Fprintf(c.out, "Approve this pairing on the PC:\n")
	fmt.Fprintf(c.out, "  %s\n", verify)
	fmt.Fprintf(c.out, "Request code: %s\n", userCode)
	fmt.Fprintf(c.out, "Then enter the 6-digit code shown in the WinPod console. Waiting (up to %s) ...\n", expires.Round(time.Second))

	deadline := c.now().Add(expires)
	form := url.Values{
		"grant_type":  {deviceGrantType},
		"device_code": {code},
		"client_id":   {clientID},
	}
	consecErr := 0
	for c.now().Before(deadline) {
		// Never sleep past the request's expiry: an approval made just
		// before the deadline must still get one deciding poll.
		if rem := deadline.Sub(c.now()); rem < interval {
			c.sleep(rem)
		} else {
			c.sleep(interval)
		}
		status, m, err := pairPostForm(c.http, ctx, c.base+"/oauth/token", form)
		if err != nil {
			// A transient network error is not a reason to give up a
			// request the owner may already be approving, but a
			// persistently unreachable endpoint is not worth ten
			// minutes of retry spam either.
			consecErr++
			if consecErr >= 10 {
				return fmt.Errorf("the endpoint keeps refusing connections: %w", err)
			}
			fmt.Fprintf(c.out, "poll failed (%v); retrying...\n", err)
			continue
		}
		consecErr = 0
		if status == http.StatusOK {
			access, _ := m["access_token"].(string)
			if access == "" {
				return errors.New("token endpoint answered 200 without an access_token")
			}
			entry := &pairedServer{
				ClientID:     clientID,
				AccessToken:  access,
				RefreshToken: stringField(m, "refresh_token"),
				ExpiresAt:    c.now().Add(jsonSeconds(m["expires_in"], accessTokenTTL)).UnixMilli(),
				Scope:        stringField(m, "scope"),
			}
			if err := upsertPairedServer(c.statePath, c.base, entry); err != nil {
				return fmt.Errorf("paired, but could not save the tokens: %w", err)
			}
			fmt.Fprintf(c.out, "Paired %s (scope %q); tokens stored in %s\n", c.base, entry.Scope, c.statePath)
			return nil
		}
		switch e, _ := m["error"].(string); e {
		case "authorization_pending":
		case "slow_down":
			interval += 5 * time.Second
		case "access_denied":
			return errors.New("pairing was declined on the PC")
		case "expired_token":
			return errors.New("the pairing request expired - run winpod pair again")
		default:
			return fmt.Errorf("token request: %s", oauthProblem(status, m))
		}
	}
	return errors.New("timed out waiting for approval - run winpod pair again")
}

func stringField(m map[string]any, key string) string {
	s, _ := m[key].(string)
	return s
}
