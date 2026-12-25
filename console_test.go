package main

import (
	"bytes"
	"strings"
	"sync"
	"testing"
)

// captureProcessOut diverts emit/log output into a buffer for the duration of
// a test. Console output is the whole user interface here, so tests assert on
// what the owner would see.
func captureProcessOut(t *testing.T) *bytes.Buffer {
	t.Helper()
	buf := &bytes.Buffer{}
	processOut.mu.Lock()
	old := processOut.w
	processOut.w = buf
	processOut.mu.Unlock()
	t.Cleanup(func() {
		processOut.mu.Lock()
		processOut.w = old
		processOut.mu.Unlock()
	})
	return buf
}

func TestReadyBannerDoesNotPrintHiddenCode(t *testing.T) {
	buf := captureProcessOut(t)
	app := newTestOnlyApp(t)
	app.rotatePairingCode("test")
	code, err := app.currentPairingCode()
	if err != nil {
		t.Fatal(err)
	}
	app.publicBase = "https://winpod.example.ts.net"

	consolePairingVisible.Store(true)
	app.printReadyBanner()
	if !strings.Contains(buf.String(), "Pairing code: "+code[:3]) {
		t.Errorf("visible code missing from banner:\n%s", buf.String())
	}

	// After a successful wipe the banner must only print the hint. Printing the
	// code here is what re-exposed it with the capture guard disabled.
	buf.Reset()
	consolePairingVisible.Store(false)
	app.printReadyBanner()
	out := buf.String()
	if strings.Contains(out, code) {
		t.Errorf("banner printed the pairing code while hidden:\n%s", out)
	}
	if !strings.Contains(out, "Pairing code hidden") {
		t.Errorf("banner missing the hidden hint:\n%s", out)
	}
	consolePairingVisible.Store(false)
}

// Reveal, wipe and the startup banner all print or erase the pairing code and
// must stay consistent under concurrency: the race detector covers the data
// races, and a deadlock would simply never finish the test.
func TestPairingConsoleConcurrentAccess(t *testing.T) {
	captureProcessOut(t)
	app := newTestOnlyApp(t)
	app.rotatePairingCode("test")
	var wg sync.WaitGroup
	for i := 0; i < 30; i++ {
		wg.Add(3)
		go func() { defer wg.Done(); app.revealPairingCode() }()
		go func() { defer wg.Done(); app.hidePairingCode("test") }()
		go func() { defer wg.Done(); app.printReadyBanner() }()
	}
	wg.Wait()
	consolePairingVisible.Store(false)
}

// The console wipe erases the scrollback including the Tailscale sign-in link
// a first-run owner may still need. While sign-in is incomplete the reprint
// must bring it back; once the server is up the link is irrelevant.
func TestHideReprintsLoginURLDuringSignin(t *testing.T) {
	buf := captureProcessOut(t)
	lastLoginURL.Store("https://login.tailscale.com/a/testabc")
	t.Cleanup(func() { lastLoginURL.Store("") })

	wipe := wipeConsoleScreen
	wipeConsoleScreen = func() bool { return true }
	t.Cleanup(func() { wipeConsoleScreen = wipe })

	app := newTestOnlyApp(t)
	consolePairingVisible.Store(true)
	app.hidePairingCode("display timeout")
	out := buf.String()
	if !strings.Contains(out, "https://login.tailscale.com/a/testabc") {
		t.Errorf("login link missing after wipe during sign-in:\n%s", out)
	}
	consolePairingVisible.Store(false)

	buf.Reset()
	app.publicBase = "https://winpod.example.ts.net"
	consolePairingVisible.Store(true)
	app.hidePairingCode("pairing complete")
	out = buf.String()
	if strings.Contains(out, "login.tailscale.com") {
		t.Errorf("login link reprinted after sign-in completed:\n%s", out)
	}
	if !strings.Contains(out, "https://winpod.example.ts.net/mcp") {
		t.Errorf("MCP URL missing after wipe:\n%s", out)
	}
	consolePairingVisible.Store(false)
}

// The owner UI must be reachable in production: console "ui" starts the
// loopback server and opens the browser; help names it.
func TestConsoleUICommandOpensOwnerUI(t *testing.T) {
	buf := captureProcessOut(t)
	app := newTestOnlyApp(t)
	var opened string
	old := openBrowserURL
	openBrowserURL = func(u string) error { opened = u; return nil }
	t.Cleanup(func() { openBrowserURL = old; stopUI() })
	if app.handleConsoleCommand([]string{"ui"}) {
		t.Fatal("ui command quit the console")
	}
	if !strings.HasPrefix(opened, "http://127.0.0.1:") || !strings.Contains(opened, "#t=") {
		t.Fatalf("opened %q, want loopback UI URL with fragment token", opened)
	}
	if !strings.Contains(buf.String(), "WinPod UI") {
		t.Fatalf("console did not report UI:\n%s", buf.String())
	}
	buf.Reset()
	app.handleConsoleCommand([]string{"help"})
	if !strings.Contains(buf.String(), "ui") {
		t.Fatalf("help does not name ui command:\n%s", buf.String())
	}
}
