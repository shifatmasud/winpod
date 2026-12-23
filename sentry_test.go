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
