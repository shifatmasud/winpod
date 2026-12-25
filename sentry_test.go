package main

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestSentryDisabledWithoutDSN(t *testing.T) {
	if newSentryReporter("") != nil {
		t.Fatal("reporter must be nil without opt-in DSN")
	}
}

func TestSentryScrubsSecretsAndTypedText(t *testing.T) {
	var body string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		body = string(b)
	}))
	defer srv.Close()
	dsn := strings.Replace(srv.URL, "http://", "http://publickey@", 1) + "/42"
	r := newSentryReporter(dsn)
	if r == nil {
		t.Fatal("nil reporter")
	}
	r.captureToolError("pc_type", errors.New("failed typing hunter2 token=abc123 Bearer xyz"), 12*time.Millisecond)
	for _, leak := range []string{"hunter2", "abc123", "xyz"} {
		// error message is dropped entirely; only class/tool/tags ship
		if strings.Contains(body, leak) {
			t.Fatalf("leaked %q in %s", leak, body)
		}
	}
	if !strings.Contains(body, "pc_type") || !strings.Contains(body, "winpod") {
		t.Fatalf("missing allowlisted fields: %s", body)
	}
}

// UI status must read the same env var the reporter uses, and only an
// allowlisted tool name may ship — never a caller-shaped pc_* string.
func TestSentryUIStatusUsesWinPodDSNAndAllowlist(t *testing.T) {
	t.Setenv("SENTRY_DSN", "https://publickey@o0.ingest.sentry.io/0")
	t.Setenv("WINPOD_SENTRY_DSN", "")
	if st := uiSentry(); st.Configured {
		t.Fatalf("SENTRY_DSN alone configured Sentry: %+v", st)
	}
	t.Setenv("WINPOD_SENTRY_DSN", "not a dsn")
	if st := uiSentry(); st.Configured || st.State != "invalid" {
		t.Fatalf("invalid DSN status = %+v", st)
	}
	t.Setenv("WINPOD_SENTRY_DSN", "https://publickey@o0.ingest.sentry.io/42")
	st := uiSentry()
	if !st.Configured || st.State != "on" || strings.Contains(st.Message, "publickey") {
		t.Fatalf("valid DSN status = %+v", st)
	}
	if got := sentryToolName("pc_click"); got != "pc_click" {
		t.Errorf("allowlisted tool = %q", got)
	}
	for _, bad := range []string{"pc_click_hunter2", "pc_type;token=abc", ""} {
		if got := sentryToolName(bad); got != "unknown" {
			t.Errorf("sentryToolName(%q) = %q, want unknown", bad, got)
		}
	}
	// Internal action names map to their public tool name.
	if got := sentryToolName("click"); got != "pc_click" {
		t.Errorf("internal action mapped to %q, want pc_click", got)
	}
}
