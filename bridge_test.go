package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestClientCommand(t *testing.T) {
	for _, tc := range []struct {
		args     []string
		wantCmd  string
		wantRest int
	}{
		{nil, "", 0},
		{[]string{"bridge"}, "bridge", 0},
		{[]string{"bridge", "https://x"}, "bridge", 1},
		{[]string{"--bridge", "https://x"}, "bridge", 1},
		{[]string{"pair", "https://x"}, "pair", 1},
		{[]string{"--pair"}, "pair", 0},
		{[]string{"--stdio"}, "", 0},
		// A later word must not switch modes.
		{[]string{"--stdio", "bridge"}, "", 0},
	} {
		cmd, rest := clientCommand(tc.args)
		if cmd != tc.wantCmd || len(rest) != tc.wantRest {
			t.Errorf("clientCommand(%v) = %q, %d rest; want %q, %d", tc.args, cmd, len(rest), tc.wantCmd, tc.wantRest)
		}
	}
}

// testBridgeClient points a bridgeClient at the httptest server.
func testBridgeClient(srv *httptest.Server, token string) *bridgeClient {
	return &bridgeClient{
		base:   srv.URL,
		mcpURL: srv.URL + "/mcp",
		http:   srv.Client(),
		token:  token,
		now:    time.Now,
	}
}

func serveBridgeLines(t *testing.T, c *bridgeClient, input string) []string {
	t.Helper()
	var out bytes.Buffer
	if err := serveBridge(context.Background(), strings.NewReader(input), &out, c); err != nil {
		t.Fatal(err)
	}
	trimmed := strings.TrimSpace(out.String())
	if trimmed == "" {
		return nil
	}
	return strings.Split(trimmed, "\n")
}

// Stdout must stay pure JSON-RPC in every path: every line parses and
// every frame (single or batch) carries jsonrpc 2.0.
func assertJSONRPCLines(t *testing.T, lines []string) {
	t.Helper()
	for _, line := range lines {
		var v any
		if err := json.Unmarshal([]byte(line), &v); err != nil {
			t.Fatalf("non-JSON on bridge stdout: %q", line)
		}
		var frames []any
		if arr, ok := v.([]any); ok {
			frames = arr
		} else {
			frames = []any{v}
		}
		for _, f := range frames {
			m, _ := f.(map[string]any)
			if m["jsonrpc"] != "2.0" {
				t.Fatalf("non-JSON-RPC frame on bridge stdout: %q", line)
			}
		}
	}
}

func TestServeBridgeForwards(t *testing.T) {
	_, _, srv := newTestApp(t)
	clientID := registerClient(t, srv, testRedirect)
	access, _ := issueToken(t, srv, clientID)
	c := testBridgeClient(srv, access)

	lines := serveBridgeLines(t, c, strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","capabilities":{},"clientInfo":{"name":"t","version":"0"}}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`,
		`[{"jsonrpc":"2.0","id":3,"method":"ping"},{"jsonrpc":"2.0","id":4,"method":"ping"}]`,
		`{`,
		``,
	}, "\n"))
	if len(lines) != 4 {
		t.Fatalf("want 4 frames (init, tools, batch, parse error), got %d: %v", len(lines), lines)
	}
	assertJSONRPCLines(t, lines)
	var init map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &init); err != nil {
		t.Fatal(err)
	}
	if result, _ := init["result"].(map[string]any); result["protocolVersion"] != mcpProtocolVersion {
		t.Fatalf("initialize result = %v", init)
	}
	if !strings.Contains(lines[1], `"pc_status"`) {
		t.Fatalf("tools/list missing tools: %s", lines[1])
	}
	var batch []map[string]any
	if err := json.Unmarshal([]byte(lines[2]), &batch); err != nil || len(batch) != 2 {
		t.Fatalf("batch response is not one array of two: %s", lines[2])
	}
	if !strings.Contains(lines[3], `-32700`) {
		t.Fatalf("bad JSON should come back as a parse error: %s", lines[3])
	}
}

// A notification-only batch (upstream 202) produces no output line.
func TestServeBridgeNotificationOnlyBatch(t *testing.T) {
	_, _, srv := newTestApp(t)
	clientID := registerClient(t, srv, testRedirect)
	access, _ := issueToken(t, srv, clientID)
	c := testBridgeClient(srv, access)

	lines := serveBridgeLines(t, c, `[{"jsonrpc":"2.0","method":"notifications/initialized"},{"jsonrpc":"2.0","method":"ping"}]`+"\n")
	if len(lines) != 0 {
		t.Fatalf("notification-only batch should produce no frame, got: %v", lines)
	}
}

// When the upstream is down, every request id gets its own JSON-RPC error
// instead of hanging; notifications still get none.
func TestServeBridgeUpstreamDown(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	srv.Close() // immediately unreachable
	c := testBridgeClient(srv, "at_anything")

	lines := serveBridgeLines(t, c, strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`[{"jsonrpc":"2.0","id":2,"method":"ping"},{"jsonrpc":"2.0","method":"ping"},{"jsonrpc":"2.0","id":3,"method":"ping"}]`,
		``,
	}, "\n"))
	if len(lines) != 2 {
		t.Fatalf("want 2 frames (one error, one error batch), got %d: %v", len(lines), lines)
	}
	assertJSONRPCLines(t, lines)
	var single map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &single); err != nil {
		t.Fatal(err)
	}
	errObj, _ := single["error"].(map[string]any)
	if single["id"] != float64(1) || errObj["code"] != float64(-32000) {
		t.Fatalf("single error response = %s", lines[0])
	}
	var batch []map[string]any
	if err := json.Unmarshal([]byte(lines[1]), &batch); err != nil || len(batch) != 2 {
		t.Fatalf("batch error response is not one array of two: %s", lines[1])
	}
	for i, id := range []float64{2, 3} {
		if batch[i]["id"] != id {
			t.Fatalf("batch error %d id = %v, want %v", i, batch[i]["id"], id)
		}
	}
}

// A dead token with no refresh path must surface as an error frame, not a
// hang.
func TestServeBridgeUnauthorizedNoRefresh(t *testing.T) {
	_, _, srv := newTestApp(t)
	c := testBridgeClient(srv, "at_bogus")

	lines := serveBridgeLines(t, c, `{"jsonrpc":"2.0","id":9,"method":"tools/list"}`+"\n")
	assertJSONRPCLines(t, lines)
	if len(lines) != 1 || !strings.Contains(lines[0], `-32000`) || !strings.Contains(lines[0], "rejected") {
		t.Fatalf("want a -32000 rejection error, got: %v", lines)
	}
}

// An expired access token is transparently refreshed through the stored
// refresh token, and the rotated pair is persisted back to the pairing
// file.
func TestServeBridgeRefreshesOnExpiry(t *testing.T) {
	_, clock, srv := newTestApp(t)
	clientID := registerClient(t, srv, testRedirect)
	access, refresh := issueToken(t, srv, clientID)

	statePath := filepath.Join(t.TempDir(), "pairings.json")
	entry := &pairedServer{
		ClientID:     clientID,
		AccessToken:  access,
		RefreshToken: refresh,
		ExpiresAt:    clock.t.Add(accessTokenTTL).UnixMilli(),
		Scope:        scopeFull,
	}
	if err := upsertPairedServer(statePath, srv.URL, entry); err != nil {
		t.Fatal(err)
	}
	// Age the access token past its 30-day life; the refresh token (90d)
	// is still good.
	clock.t = clock.t.Add(31 * 24 * time.Hour)
	if got := mcpStatus(t, srv, access); got != http.StatusUnauthorized {
		t.Fatalf("old access token still accepted: %d", got)
	}

	c := testBridgeClient(srv, access)
	c.paired = entry
	c.pairPath = statePath
	lines := serveBridgeLines(t, c, `{"jsonrpc":"2.0","id":1,"method":"ping"}`+"\n")
	assertJSONRPCLines(t, lines)
	if len(lines) != 1 || !strings.Contains(lines[0], `"result"`) {
		t.Fatalf("want a successful ping after refresh, got: %v", lines)
	}
	if c.token == access {
		t.Fatal("bridge did not switch to the refreshed token")
	}
	st, err := loadPairingState(statePath)
	if err != nil {
		t.Fatal(err)
	}
	stored := st.Servers[srv.URL]
	if stored.AccessToken != c.token || stored.RefreshToken == refresh {
		t.Fatalf("rotated tokens were not persisted: %+v", stored)
	}
	if got := mcpStatus(t, srv, stored.AccessToken); got != 200 {
		t.Fatalf("refreshed token: /mcp status %d, want 200", got)
	}
}

// A 400 that carries a real JSON-RPC error body is relayed verbatim.
func TestServeBridgeRelaysRPCErrorBody(t *testing.T) {
	_, _, srv := newTestApp(t)
	clientID := registerClient(t, srv, testRedirect)
	access, _ := issueToken(t, srv, clientID)
	c := testBridgeClient(srv, access)

	lines := serveBridgeLines(t, c, `not json`+"\n")
	if len(lines) != 1 || !strings.Contains(lines[0], `-32700`) {
		t.Fatalf("want the upstream parse error relayed, got: %v", lines)
	}
	assertJSONRPCLines(t, lines)
}

// A non-RPC error body (server paused) is summarized, not relayed raw.
func TestServeBridgeNonRPCErrorBody(t *testing.T) {
	app, _, srv := newTestApp(t)
	clientID := registerClient(t, srv, testRedirect)
	access, _ := issueToken(t, srv, clientID)
	app.setPaused(true)
	c := testBridgeClient(srv, access)

	lines := serveBridgeLines(t, c, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`+"\n")
	assertJSONRPCLines(t, lines)
	if len(lines) != 1 || !strings.Contains(lines[0], "-32000") || !strings.Contains(lines[0], "server_paused") {
		t.Fatalf("want a -32000 pause error naming the reason, got: %v", lines)
	}
}
