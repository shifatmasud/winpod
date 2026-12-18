package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"
)

// seedTransferToken registers a bearer token directly in app state, so
// tests can pick an arbitrary scope without the OAuth dance.
func seedTransferToken(a *App, tok, scope string) {
	a.state.Tokens[tokenHash(tok)] = TokenRecord{ClientID: "tester", Scope: scope}
}

func filesRequest(t *testing.T, method, rawURL, token string, body []byte) *http.Response {
	t.Helper()
	req, err := http.NewRequest(method, rawURL, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func readJSON(t *testing.T, resp *http.Response) map[string]any {
	t.Helper()
	defer resp.Body.Close()
	var m map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&m); err != nil {
		t.Fatalf("response was not JSON: %v", err)
	}
	return m
}

func TestFilesUploadDownload(t *testing.T) {
	app, _, srv := newTestApp(t)
	seedTransferToken(app, "tok", scopeFull)
	dir := t.TempDir()
	remote := filepath.Join(dir, "sub", "up.bin")
	content := bytes.Repeat([]byte("hello-world-"), 1000)

	put := filesRequest(t, http.MethodPut, srv.URL+"/files?path="+url.QueryEscape(remote), "tok", content)
	m := readJSON(t, put)
	if put.StatusCode != http.StatusOK {
		t.Fatalf("upload status %d, body %v", put.StatusCode, m)
	}
	wantSum := sha256.Sum256(content)
	if m["sha256"] != hex.EncodeToString(wantSum[:]) || m["destination_path"] != remote {
		t.Fatalf("unexpected upload result: %v", m)
	}
	got, err := os.ReadFile(remote)
	if err != nil || !bytes.Equal(got, content) {
		t.Fatalf("uploaded file mismatch: %v", err)
	}

	get := filesRequest(t, http.MethodGet, srv.URL+"/files?path="+url.QueryEscape(remote), "tok", nil)
	defer get.Body.Close()
	if get.StatusCode != http.StatusOK {
		t.Fatalf("download status %d", get.StatusCode)
	}
	var buf bytes.Buffer
	_, _ = buf.ReadFrom(get.Body)
	if !bytes.Equal(buf.Bytes(), content) {
		t.Fatal("downloaded bytes differ")
	}
	if get.ContentLength != int64(len(content)) {
		t.Fatalf("ContentLength %d, want %d", get.ContentLength, len(content))
	}
}

func TestFilesUploadOverwrite(t *testing.T) {
	app, _, srv := newTestApp(t)
	seedTransferToken(app, "tok", scopeFull)
	dir := t.TempDir()
	remote := filepath.Join(dir, "f.txt")
	if err := os.WriteFile(remote, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	q := url.QueryEscape(remote)
	resp := filesRequest(t, http.MethodPut, srv.URL+"/files?path="+q, "tok", []byte("new"))
	readJSON(t, resp)
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("existing destination without overwrite: status %d, want 409", resp.StatusCode)
	}
	resp = filesRequest(t, http.MethodPut, srv.URL+"/files?path="+q+"&overwrite=1", "tok", []byte("new"))
	readJSON(t, resp)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("overwrite upload status %d", resp.StatusCode)
	}
	if got, _ := os.ReadFile(remote); string(got) != "new" {
		t.Fatalf("file not replaced: %q", got)
	}
	// A directory is never replaced, even with overwrite.
	resp = filesRequest(t, http.MethodPut, srv.URL+"/files?path="+url.QueryEscape(dir)+"&overwrite=1", "tok", []byte("x"))
	readJSON(t, resp)
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("upload over a directory: status %d, want 409", resp.StatusCode)
	}
}

func TestFilesScopeEnforcement(t *testing.T) {
	app, _, srv := newTestApp(t)
	seedTransferToken(app, "tok_read", scopeRead)
	dir := t.TempDir()
	remote := filepath.Join(dir, "x")

	resp := filesRequest(t, http.MethodPut, srv.URL+"/files?path="+url.QueryEscape(remote), "tok_read", []byte("x"))
	readJSON(t, resp)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("read-scope upload: status %d, want 403", resp.StatusCode)
	}
	resp = filesRequest(t, http.MethodGet, srv.URL+"/files?path="+url.QueryEscape(remote), "tok_read", nil)
	readJSON(t, resp)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("read-scope download: status %d, want 403", resp.StatusCode)
	}
	resp = filesRequest(t, http.MethodPut, srv.URL+"/files?path="+url.QueryEscape(remote), "", []byte("x"))
	readJSON(t, resp)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated upload: status %d, want 401", resp.StatusCode)
	}
}

func TestFilesStateProtected(t *testing.T) {
	app, _, srv := newTestApp(t)
	seedTransferToken(app, "tok", scopeFull)
	remote := filepath.Join(app.stateRoot(), "injected.json")
	resp := filesRequest(t, http.MethodPut, srv.URL+"/files?path="+url.QueryEscape(remote), "tok", []byte("{}"))
	readJSON(t, resp)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("state-dir upload: status %d, want 403", resp.StatusCode)
	}
}

func TestFilesDownloadRangeAndErrors(t *testing.T) {
	app, _, srv := newTestApp(t)
	seedTransferToken(app, "tok", scopeFull)
	dir := t.TempDir()
	remote := filepath.Join(dir, "f.bin")
	if err := os.WriteFile(remote, []byte("0123456789"), 0o644); err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/files?path="+url.QueryEscape(remote), nil)
	req.Header.Set("Authorization", "Bearer tok")
	req.Header.Set("Range", "bytes=2-5")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var buf bytes.Buffer
	_, _ = buf.ReadFrom(resp.Body)
	if resp.StatusCode != http.StatusPartialContent || buf.String() != "2345" {
		t.Fatalf("range request: status %d, body %q", resp.StatusCode, buf.String())
	}

	missing := filesRequest(t, http.MethodGet, srv.URL+"/files?path="+url.QueryEscape(filepath.Join(dir, "nope")), "tok", nil)
	readJSON(t, missing)
	if missing.StatusCode != http.StatusNotFound {
		t.Fatalf("missing file: status %d, want 404", missing.StatusCode)
	}
	d := filesRequest(t, http.MethodGet, srv.URL+"/files?path="+url.QueryEscape(dir), "tok", nil)
	readJSON(t, d)
	if d.StatusCode != http.StatusBadRequest {
		t.Fatalf("directory download: status %d, want 400", d.StatusCode)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(remote, link); err == nil {
		resp := filesRequest(t, http.MethodGet, srv.URL+"/files?path="+url.QueryEscape(link), "tok", nil)
		readJSON(t, resp)
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("symlink download: status %d, want 400", resp.StatusCode)
		}
	}
}

// mintTransferURL calls pc_file_transfer_url over /mcp and returns the
// URL it issued.
func mintTransferURL(t *testing.T, srv *httptest.Server, token, direction, path string, extra map[string]any) (string, map[string]any) {
	t.Helper()
	args := map[string]any{"direction": direction, "path": path}
	for k, v := range extra {
		args[k] = v
	}
	frame := map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "tools/call",
		"params": map[string]any{"name": "pc_file_transfer_url", "arguments": args},
	}
	raw, _ := json.Marshal(frame)
	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/mcp", bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	m := readJSON(t, resp)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("mint status %d, body %v", resp.StatusCode, m)
	}
	result, _ := m["result"].(map[string]any)
	content, _ := result["content"].([]any)
	if len(content) == 0 {
		t.Fatalf("no tool content: %v", m)
	}
	text, _ := content[0].(map[string]any)["text"].(string)
	var inner map[string]any
	if json.Unmarshal([]byte(text), &inner) != nil {
		t.Fatalf("tool text was not JSON: %q", text)
	}
	u, _ := inner["url"].(string)
	return u, inner
}

func TestTicketedTransfer(t *testing.T) {
	app, _, srv := newTestApp(t)
	seedTransferToken(app, "tok", scopeFull)
	app.publicBase = srv.URL // the minted URL must use the test server's scheme
	dir := t.TempDir()
	remote := filepath.Join(dir, "tick.bin")

	ticketURL, inner := mintTransferURL(t, srv, "tok", "upload", remote, nil)
	if ticketURL == "" || inner["method"] != "PUT" {
		t.Fatalf("unexpected mint result: %v", inner)
	}
	// The ticket URL carries no bearer header at all - it IS the credential.
	resp := filesRequest(t, http.MethodPut, ticketURL, "", []byte("payload"))
	readJSON(t, resp)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("ticketed upload: status %d", resp.StatusCode)
	}
	if got, _ := os.ReadFile(remote); string(got) != "payload" {
		t.Fatalf("ticketed upload landed wrong content: %q", got)
	}
	// Single use: the second attempt is refused.
	resp = filesRequest(t, http.MethodPut, ticketURL, "", []byte("again"))
	readJSON(t, resp)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("replayed ticket: status %d, want 401", resp.StatusCode)
	}
	// A download ticket does not authorize an upload - and the failed
	// attempt still consumes it, so the download needs a fresh ticket.
	dl, _ := mintTransferURL(t, srv, "tok", "download", remote, nil)
	resp = filesRequest(t, http.MethodPut, dl, "", []byte("x"))
	readJSON(t, resp)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("wrong-method ticket: status %d, want 401", resp.StatusCode)
	}
	dl, _ = mintTransferURL(t, srv, "tok", "download", remote, nil)
	resp = filesRequest(t, http.MethodGet, dl, "", nil)
	defer resp.Body.Close()
	var buf bytes.Buffer
	_, _ = buf.ReadFrom(resp.Body)
	if resp.StatusCode != http.StatusOK || buf.String() != "payload" {
		t.Fatalf("ticketed download: status %d, body %q", resp.StatusCode, buf.String())
	}
}

func TestTicketExpiryAndOverwriteFlag(t *testing.T) {
	app, clock, srv := newTestApp(t)
	seedTransferToken(app, "tok", scopeFull)
	app.publicBase = srv.URL
	dir := t.TempDir()
	remote := filepath.Join(dir, "f")
	if err := os.WriteFile(remote, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Minting an upload URL for an existing file without overwrite fails early.
	_, inner := mintTransferURL(t, srv, "tok", "upload", remote, nil)
	if inner["error_code"] != "destination_exists" {
		t.Fatalf("mint over existing file: %v", inner)
	}
	u, _ := mintTransferURL(t, srv, "tok", "upload", remote, map[string]any{"overwrite": true})
	if u == "" {
		t.Fatalf("mint with overwrite failed: %v", inner)
	}
	// Expired tickets are refused.
	clock.t = clock.t.Add(2 * transferTicketTTL)
	resp := filesRequest(t, http.MethodPut, u, "", []byte("x"))
	readJSON(t, resp)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expired ticket: status %d, want 401", resp.StatusCode)
	}
}

func TestTransferURLNeedsBase(t *testing.T) {
	app := newTestOnlyApp(t)
	// Neither a request base nor publicBase is resolvable in this ctx:
	// minting must fail rather than invent a URL that cannot work.
	resp := app.handleRPC(t.Context(), map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "tools/call",
		"params": map[string]any{
			"name":      "pc_file_transfer_url",
			"arguments": map[string]any{"direction": "upload", "path": filepath.Join(t.TempDir(), "x")},
		},
	})
	// Round-trip through JSON: the in-process response uses
	// []map[string]any, not the wire-decoded []any.
	raw, _ := json.Marshal(resp)
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		t.Fatalf("response was not JSON: %v", m)
	}
	result, _ := m["result"].(map[string]any)
	if isErr, _ := result["isError"].(bool); !isErr {
		t.Fatalf("expected an error result, got %v", m)
	}
}

func TestTransferCLI(t *testing.T) {
	app, _, srv := newTestApp(t)
	seedTransferToken(app, "tok", scopeFull)
	t.Setenv("WINPOD_PAIRING_FILE", filepath.Join(t.TempDir(), "pairings.json"))
	srcDir, dstDir := t.TempDir(), t.TempDir()
	local := filepath.Join(srcDir, "payload.bin")
	remote := filepath.Join(dstDir, "deep", "payload.bin")
	content := bytes.Repeat([]byte("cli-"), 2000)
	if err := os.WriteFile(local, content, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := runTransfer([]string{"--url", srv.URL, "--token", "tok", local, remote}, true); err != nil {
		t.Fatalf("upload: %v", err)
	}
	if got, _ := os.ReadFile(remote); !bytes.Equal(got, content) {
		t.Fatal("uploaded content differs")
	}
	back := filepath.Join(dstDir, "back.bin")
	if err := runTransfer([]string{"--url", srv.URL, "--token", "tok", remote, back}, false); err != nil {
		t.Fatalf("download: %v", err)
	}
	if got, _ := os.ReadFile(back); !bytes.Equal(got, content) {
		t.Fatal("downloaded content differs")
	}
	// Local overwrite protection.
	if err := runTransfer([]string{"--url", srv.URL, "--token", "tok", remote, back}, false); err == nil {
		t.Fatal("expected an error when the local file exists and --overwrite is absent")
	}
}

func TestPausedRefusesTransfers(t *testing.T) {
	app, _, srv := newTestApp(t)
	seedTransferToken(app, "tok", scopeFull)
	app.paused.Store(true)
	resp := filesRequest(t, http.MethodPut, srv.URL+"/files?path="+url.QueryEscape(filepath.Join(t.TempDir(), "x")), "tok", []byte("x"))
	readJSON(t, resp)
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("paused upload: status %d, want 503", resp.StatusCode)
	}
}
