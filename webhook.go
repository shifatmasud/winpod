package main

// Notification webhook (DroidPod parity): each mutating agent action is
// pushed as JSON to the owner's endpoint, HMAC-SHA256 signed when a
// secret is saved. The payload is allowlisted — tool, outcome, app
// process name, time. Typed text, summaries, window titles, file paths
// and clipboard content never leave in it. Pausing stops agent events;
// the owner's own Send Test still works while paused.

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

type webhookEvent struct {
	Type    string `json:"type"` // "agent_action" | "test"
	Tool    string `json:"tool,omitempty"`
	Outcome string `json:"outcome,omitempty"`
	App     string `json:"app,omitempty"`
	TS      int64  `json:"ts"`
}

var errWebhookNotConfigured = errors.New("no webhook URL saved; add one in Settings first")

var webhookClient = &http.Client{
	Timeout: 5 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

func webhookAppAllowed(apps, app string) bool {
	if strings.TrimSpace(apps) == "" {
		return true
	}
	app = strings.ToLower(app)
	for _, want := range strings.Split(apps, ",") {
		want = strings.ToLower(strings.TrimSpace(want))
		if want != "" && (app == want || strings.Contains(app, want)) {
			return true
		}
	}
	return false
}

// deliverWebhook sends one event and reports delivery honestly. Agent
// events are dropped (nil) while paused or filtered out by the apps
// list; a test event always attempts delivery so the owner can verify.
func (a *App) deliverWebhook(ev webhookEvent) error {
	rawURL, secret, apps := a.webhookConfig()
	if rawURL == "" {
		return errWebhookNotConfigured
	}
	if ev.Type == "agent_action" {
		if a.isPaused() || !webhookAppAllowed(apps, ev.App) {
			return nil
		}
	}
	if ev.TS == 0 {
		ev.TS = a.now().UnixMilli()
	}
	body, err := json.Marshal(ev)
	if err != nil {
		return err
	}
	req, err := http.NewRequest(http.MethodPost, rawURL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "WinPod/"+winpodVersion)
	if secret != "" {
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write(body)
		req.Header.Set("X-WinPod-Signature", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	}
	resp, err := webhookClient.Do(req)
	if err != nil {
		return fmt.Errorf("webhook delivery failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("webhook endpoint answered %s", resp.Status)
	}
	return nil
}

// notifyAgentEvent fires the webhook for one mutating action, off the
// tool path: a slow endpoint must never slow the agent down.
func (a *App) notifyAgentEvent(tool, outcome string) {
	if rawURL, _, _ := a.webhookConfig(); rawURL == "" {
		return
	}
	app := ""
	if fg := a.desktop.status().Foreground; fg != nil {
		app = fg.Process
	}
	go func() {
		_ = a.deliverWebhook(webhookEvent{Type: "agent_action", Tool: tool, Outcome: outcome, App: app})
	}()
}
