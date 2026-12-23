package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func testManifest(t *testing.T, version string, asset []byte, url string) ([]byte, []byte, ed25519.PublicKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(asset)
	m := releaseManifest{Version: version, Channel: "stable", Assets: []releaseAsset{{
		GOOS: runtime.GOOS, GOARCH: runtime.GOARCH, URL: url,
		SHA256: hex.EncodeToString(sum[:]), Size: int64(len(asset)),
	}}}
	data, _ := json.Marshal(m)
	return data, ed25519.Sign(priv, data), pub
}

func TestVerifyManifestRejectsTamper(t *testing.T) {
	data, sig, pub := testManifest(t, "v0.2.0", []byte("exe"), "https://example.com/winpod.exe")
	if _, err := verifyManifest(data, sig, pub); err != nil {
		t.Fatal(err)
	}
	data[10] ^= 1
	if _, err := verifyManifest(data, sig, pub); err == nil {
		t.Fatal("tampered manifest accepted")
	}
}

func TestApplyUpdatePreservesStateAndRollsBackOnBadHealth(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, "state")
	os.MkdirAll(state, 0o700)
	os.WriteFile(filepath.Join(state, "mcp-state.json"), []byte(`{"tokens":["hashed"]}`), 0o600)
	persistPaused(state, true)
	exe := filepath.Join(dir, "winpod.exe")
	os.WriteFile(exe, []byte("old"), 0o755)

	newExe := []byte("new-binary")
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(newExe) }))
	defer srv.Close()
	data, sig, pub := testManifest(t, "v0.2.0", newExe, srv.URL+"/winpod.exe")
	m, err := verifyManifest(data, sig, pub)
	if err != nil {
		t.Fatal(err)
	}
	u := &updater{exePath: exe, stateDir: state, client: srv.Client(),
		health: func(string) error { return errors.New("pc_status failed") }}
	if err := u.apply(m, false); err == nil {
		t.Fatal("bad health accepted")
	}
	got, _ := os.ReadFile(exe)
	if string(got) != "old" {
		t.Fatalf("rollback failed, exe=%q", got)
	}
	st, _ := os.ReadFile(filepath.Join(state, "mcp-state.json"))
	if !strings.Contains(string(st), "hashed") || !loadPaused(state) {
		t.Fatal("pairing/pause state not preserved")
	}
	// Healthy path swaps in.
	u.health = func(string) error { return nil }
	if err := u.apply(m, false); err != nil {
		t.Fatal(err)
	}
	got, _ = os.ReadFile(exe)
	if string(got) != "new-binary" {
		t.Fatalf("update not applied: %q", got)
	}
}

func TestApplyRejectsChecksumMismatchAndDowngrade(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "winpod.exe")
	os.WriteFile(exe, []byte("old"), 0o755)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("evil")) }))
	defer srv.Close()
	data, sig, pub := testManifest(t, "v0.2.0", []byte("good"), srv.URL+"/x")
	m, _ := verifyManifest(data, sig, pub)
	u := &updater{exePath: exe, client: srv.Client(), health: func(string) error { return nil }}
	if err := u.apply(m, false); err == nil {
		t.Fatal("checksum mismatch accepted")
	}
	old := winpodVersion
	winpodVersion = "v0.3.0"
	defer func() { winpodVersion = old }()
	if err := u.apply(m, false); err == nil || !strings.Contains(err.Error(), "downgrade") {
		t.Fatalf("downgrade not refused: %v", err)
	}
	if err := u.apply(m, true); err == nil || strings.Contains(err.Error(), "downgrade") {
		t.Fatalf("repair should pass version gate, fail later: %v", err)
	}
}
