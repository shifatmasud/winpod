package main

import (
	"bytes"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestNormalizeEndpoint(t *testing.T) {
	for _, tc := range []struct {
		in, want, wantErr string
	}{
		{"winpod.example.ts.net", "https://winpod.example.ts.net", ""},
		{"https://winpod.example.ts.net", "https://winpod.example.ts.net", ""},
		{"https://winpod.example.ts.net/", "https://winpod.example.ts.net", ""},
		{"https://winpod.example.ts.net/mcp", "https://winpod.example.ts.net", ""},
		{"https://winpod.example.ts.net:8443/mcp", "https://winpod.example.ts.net:8443", ""},
		{"http://127.0.0.1:1234/mcp", "http://127.0.0.1:1234", ""},
		{"http://localhost:9", "http://localhost:9", ""},
		{"http://[::1]:9/", "http://[::1]:9", ""},
		{"http://winpod.example.ts.net", "", "https"},
		{"https://winpod.example.ts.net/other", "", "unexpected endpoint path"},
		{"https://user@winpod.example.ts.net", "", "userinfo"},
		{"https://winpod.example.ts.net?x=1", "", "query"},
		{"", "", "empty"},
		{"https://", "", "cannot parse"},
	} {
		got, err := normalizeEndpoint(tc.in)
		if tc.wantErr == "" {
			if err != nil || got != tc.want {
				t.Errorf("normalizeEndpoint(%q) = %q, %v; want %q", tc.in, got, err, tc.want)
			}
		} else if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
			t.Errorf("normalizeEndpoint(%q) err = %v; want it to mention %q", tc.in, err, tc.wantErr)
		}
	}
}

func TestPairingStateRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "pairings.json")
	if err := upsertPairedServer(path, "https://a.example", &pairedServer{
		ClientID: "client_a", AccessToken: "at_a", RefreshToken: "rt_a", ExpiresAt: 42, Scope: scopeFull,
	}); err != nil {
		t.Fatal(err)
	}
	// A second upsert must not lose the first entry.
	if err := upsertPairedServer(path, "https://b.example", &pairedServer{
		ClientID: "client_b", AccessToken: "at_b",
	}); err != nil {
		t.Fatal(err)
	}
	st, err := loadPairingState(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Servers) != 2 || st.Servers["https://a.example"].AccessToken != "at_a" || st.Servers["https://b.example"].AccessToken != "at_b" {
		t.Fatalf("unexpected state: %+v", st.Servers)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	// Windows has no Unix permission bits; Go reports 0666 there whatever
	// the create mode was.
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0600 {
		t.Fatalf("pairing file mode = %o, want 0600", info.Mode().Perm())
	}
	// Replacing one server's entry keeps the other.
	if err := upsertPairedServer(path, "https://a.example", &pairedServer{ClientID: "client_a2", AccessToken: "at_a2"}); err != nil {
		t.Fatal(err)
	}
	st, _ = loadPairingState(path)
	if st.Servers["https://a.example"].ClientID != "client_a2" || st.Servers["https://b.example"] == nil {
		t.Fatalf("upsert lost data: %+v", st.Servers)
	}
}

// lockedBuffer lets the pairing goroutine write while the test reads.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

var userCodeRe = regexp.MustCompile(`Request code: ([A-Z2-7-]+)`)

// waitForText polls the buffer until re matches, or fails the test.
func waitForText(t *testing.T, b *lockedBuffer, re *regexp.Regexp) string {
	t.Helper()
	for i := 0; i < 2000; i++ {
		if m := re.FindStringSubmatch(b.String()); m != nil {
			return m[1]
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %q in pair output:\n%s", re, b.String())
	return ""
}

var pairedRe = regexp.MustCompile(`Paired .*scope`)

// advanceClockUntil bumps the fake clock in 30-second steps until cond
// reports true or the 10-minute device request would have expired. Pending
// polls hit slow_down, which moves nextPoll ahead of the frozen clock, so
// one jump can undershoot; bounded stepping always catches up.
func advanceClockUntil(t *testing.T, clock *fakeClock, cond func() bool) {
	t.Helper()
	for i := 0; i < 18; i++ {
		if cond() {
			return
		}
		clock.t = clock.t.Add(30 * time.Second)
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("condition not reached within the device request TTL")
}

// TestPairFlowEndToEnd runs register -> device -> approve -> token issue ->
// store against a real App, then checks the stored token works on /mcp.
func TestPairFlowEndToEnd(t *testing.T) {
	_, clock, srv := newTestApp(t)
	statePath := filepath.Join(t.TempDir(), "pairings.json")
	out := &lockedBuffer{}
	done := make(chan error, 1)
	go func() {
		done <- runPairFlow(&pairConfig{
			base:      srv.URL,
			scope:     scopeFull,
			name:      "Test bridge",
			statePath: statePath,
			http:      srv.Client(),
			// No real sleeping in tests; the polls still hit the
			// server's nextPoll gate, so the fake clock is advanced
			// below after approval.
			sleep: func(time.Duration) { time.Sleep(time.Millisecond) },
			out:   out,
			now:   time.Now,
		})
	}()
	userCode := waitForText(t, out, userCodeRe)
	verifyDevice(t, srv, url.Values{
		"user_code":    {userCode},
		"pairing_code": {testCode},
		"grant_scope":  {scopeFull}, // owner actively approves control
	}, true, 200)
	advanceClockUntil(t, clock, func() bool { return pairedRe.MatchString(out.String()) })
	if err := <-done; err != nil {
		t.Fatalf("runPairFlow: %v", err)
	}
	st, err := loadPairingState(statePath)
	if err != nil {
		t.Fatal(err)
	}
	entry := st.Servers[srv.URL]
	if entry == nil || entry.AccessToken == "" || entry.RefreshToken == "" || entry.ClientID == "" {
		t.Fatalf("pairing state missing tokens: %+v", st.Servers)
	}
	if entry.Scope != scopeFull {
		t.Fatalf("scope = %q, want %q", entry.Scope, scopeFull)
	}
	if entry.ExpiresAt <= time.Now().UnixMilli() {
		t.Fatalf("expires_at = %d, want a future time", entry.ExpiresAt)
	}
	// And the token the flow stored must actually open /mcp.
	if got := mcpStatus(t, srv, entry.AccessToken); got != 200 {
		t.Fatalf("stored token: /mcp status %d, want 200", got)
	}
	if got := entry.ClientID; !strings.HasPrefix(got, "client_") {
		t.Fatalf("client_id = %q", got)
	}
}

func TestPairFlowDeclined(t *testing.T) {
	_, clock, srv := newTestApp(t)
	out := &lockedBuffer{}
	done := make(chan error, 1)
	go func() {
		done <- runPairFlow(&pairConfig{
			base:      srv.URL,
			scope:     scopeRead,
			name:      "Test bridge",
			statePath: filepath.Join(t.TempDir(), "pairings.json"),
			http:      srv.Client(),
			sleep:     func(time.Duration) { time.Sleep(time.Millisecond) },
			out:       out,
			now:       time.Now,
		})
	}()
	userCode := waitForText(t, out, userCodeRe)
	verifyDevice(t, srv, url.Values{
		"user_code": {userCode},
		"deny":      {"1"},
	}, true, 200)
	var pairErr error
	advanceClockUntil(t, clock, func() bool {
		select {
		case pairErr = <-done:
			return true
		default:
			return false
		}
	})
	if pairErr == nil || !strings.Contains(pairErr.Error(), "declined") {
		t.Fatalf("runPairFlow err = %v, want a declined error", pairErr)
	}
}

// A stored client id the server has forgotten (pruned registration, reset
// state) is dead: pair must register a fresh one instead of failing every
// run with invalid_client.
func TestPairFlowReregistersOnUnknownClient(t *testing.T) {
	a, clock, srv := newTestApp(t)
	statePath := filepath.Join(t.TempDir(), "pairings.json")
	if err := upsertPairedServer(statePath, srv.URL, &pairedServer{ClientID: "client_deadbeef"}); err != nil {
		t.Fatal(err)
	}
	out := &lockedBuffer{}
	done := make(chan error, 1)
	go func() {
		done <- runPairFlow(&pairConfig{
			base:      srv.URL,
			scope:     scopeRead,
			name:      "Test bridge",
			statePath: statePath,
			http:      srv.Client(),
			sleep:     func(time.Duration) { time.Sleep(time.Millisecond) },
			out:       out,
			now:       time.Now,
		})
	}()
	userCode := waitForText(t, out, userCodeRe)
	verifyDevice(t, srv, url.Values{
		"user_code":    {userCode},
		"pairing_code": {testCode},
	}, true, 200)
	advanceClockUntil(t, clock, func() bool { return pairedRe.MatchString(out.String()) })
	if err := <-done; err != nil {
		t.Fatalf("runPairFlow: %v", err)
	}
	st, err := loadPairingState(statePath)
	if err != nil {
		t.Fatal(err)
	}
	entry := st.Servers[srv.URL]
	if entry == nil || entry.ClientID == "client_deadbeef" || entry.AccessToken == "" {
		t.Fatalf("dead client id was not replaced: %+v", entry)
	}
	a.mu.Lock()
	_, known := a.state.Clients[entry.ClientID]
	a.mu.Unlock()
	if !known {
		t.Fatalf("new client_id %q is not registered server-side", entry.ClientID)
	}
}

// A stored client id is reused on a second pair, so the server does not
// collect one abandoned registration per pairing attempt.
func TestPairFlowReusesRegistration(t *testing.T) {
	a, clock, srv := newTestApp(t)
	a.mu.Lock()
	a.state.Clients["client_keepme"] = OAuthClient{
		ClientID:   "client_keepme",
		ClientName: "Earlier bridge",
		GrantTypes: []string{"refresh_token", deviceGrantType},
		CreatedAt:  a.now().Unix(),
	}
	a.mu.Unlock()
	statePath := filepath.Join(t.TempDir(), "pairings.json")
	if err := upsertPairedServer(statePath, srv.URL, &pairedServer{ClientID: "client_keepme"}); err != nil {
		t.Fatal(err)
	}
	out := &lockedBuffer{}
	done := make(chan error, 1)
	go func() {
		done <- runPairFlow(&pairConfig{
			base:      srv.URL,
			statePath: statePath,
			http:      srv.Client(),
			sleep:     func(time.Duration) { time.Sleep(time.Millisecond) },
			out:       out,
			now:       time.Now,
		})
	}()
	waitForText(t, out, userCodeRe)
	a.mu.Lock()
	own := 0
	for _, g := range a.devices {
		if g.clientID == "client_keepme" {
			own++
		}
	}
	a.mu.Unlock()
	if own != 1 {
		t.Fatalf("device grants for the stored client = %d, want 1", own)
	}
	// Let the goroutine exit: decline the request.
	a.mu.Lock()
	for _, g := range a.devices {
		if g.clientID == "client_keepme" {
			g.denied = true
		}
	}
	a.mu.Unlock()
	var pairErr error
	advanceClockUntil(t, clock, func() bool {
		select {
		case pairErr = <-done:
			return true
		default:
			return false
		}
	})
	if pairErr == nil {
		t.Fatal("expected a declined error")
	}
}
