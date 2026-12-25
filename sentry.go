package main

// Opt-in Sentry reporting, stdlib only (no SDK dependency in the single
// exe). Disabled unless the owner sets WINPOD_SENTRY_DSN. Privacy contract:
// only allowlisted fields ever leave the PC — tool name, error class,
// version, OS/arch, duration bucket. Error messages, typed text, clipboard,
// screenshots, window titles, file paths and secrets are never sent: the
// message is dropped entirely rather than scrubbed-and-hoped.

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"runtime"
	"strings"
	"time"
)

type sentryReporter struct {
	endpoint  string // https://host/api/<project>/envelope/
	publicKey string
	client    *http.Client
	release   string
}

func newSentryReporter(dsn string) *sentryReporter {
	dsn = strings.TrimSpace(dsn)
	if dsn == "" {
		return nil
	}
	u, err := url.Parse(dsn)
	if err != nil || u.User == nil || u.Host == "" {
		return nil
	}
	if u.Scheme != "https" && !(u.Scheme == "http" && isLoopbackHost(u.Hostname())) {
		return nil
	}
	project := strings.Trim(u.Path, "/")
	if project == "" {
		return nil
	}
	return &sentryReporter{
		endpoint:  fmt.Sprintf("%s://%s/api/%s/envelope/", u.Scheme, u.Host, project),
		publicKey: u.User.Username(),
		client:    &http.Client{Timeout: 5 * time.Second},
		release:   winpodVersion,
	}
}

func durationBucket(d time.Duration) string {
	switch {
	case d < 100*time.Millisecond:
		return "<100ms"
	case d < time.Second:
		return "<1s"
	case d < 5*time.Second:
		return "<5s"
	default:
		return ">=5s"
	}
}

// sentryToolName allowlists the tool tag: a public pc_* name, or an
// internal action mapped to its public name. Anything else — including
// caller-shaped pc_* strings — becomes "unknown", so no typed text,
// path, title or token can ride out in the tag.
func sentryToolName(tool string) string {
	if _, ok := toolActions[tool]; ok {
		return tool
	}
	for name, spec := range toolActions {
		if spec.action == tool {
			return name
		}
	}
	return "unknown"
}

// sentryDSNEnv is the one env var both the reporter and the UI read.
const sentryDSNEnv = "WINPOD_SENTRY_DSN"

// captureToolError reports a tool failure. err's message is intentionally
// not included — only its type.
func (r *sentryReporter) captureToolError(tool string, err error, d time.Duration) {
	if r == nil || err == nil {
		return
	}
	tool = sentryToolName(tool)
	id := make([]byte, 16)
	rand.Read(id)
	event := map[string]any{
		"event_id": hex.EncodeToString(id),
		"platform": "go",
		"level":    "error",
		"release":  r.release,
		"logger":   "winpod",
		"exception": map[string]any{"values": []map[string]any{{
			"type":  fmt.Sprintf("%T", err),
			"value": "tool failure (details withheld by design)",
		}}},
		"tags": map[string]string{
			"tool": tool, "goos": runtime.GOOS, "goarch": runtime.GOARCH,
			"duration": durationBucket(d),
		},
	}
	eventJSON, _ := json.Marshal(event)
	header, _ := json.Marshal(map[string]any{
		"event_id": hex.EncodeToString(id), "sent_at": time.Now().UTC().Format(time.RFC3339),
		"dsn": "https://" + r.publicKey + "@" + strings.SplitN(strings.TrimPrefix(strings.TrimPrefix(r.endpoint, "https://"), "http://"), "/", 2)[0] + "/",
	})
	var buf bytes.Buffer
	buf.Write(header)
	buf.WriteByte('\n')
	buf.WriteString(fmt.Sprintf(`{"type":"event","length":%d}`, len(eventJSON)))
	buf.WriteByte('\n')
	buf.Write(eventJSON)
	buf.WriteByte('\n')
	req, err := http.NewRequest(http.MethodPost, r.endpoint, &buf)
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/x-sentry-envelope")
	req.Header.Set("X-Sentry-Auth", fmt.Sprintf(
		"Sentry sentry_version=7, sentry_client=winpod/%s, sentry_key=%s", r.release, r.publicKey))
	resp, err := r.client.Do(req)
	if err == nil {
		resp.Body.Close()
	}
}

// capturePanic is deferred in tool dispatch: reports and re-panics so the
// launcher's restart semantics stay exactly as they are.
func (r *sentryReporter) capturePanic(tool string) {
	if rec := recover(); rec != nil {
		r.captureToolError(tool, fmt.Errorf("panic: %T", rec), 0)
		panic(rec)
	}
}
