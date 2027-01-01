package main

// Owner settings behind the DroidPod-parity UI toggles. Every switch in
// the owner UI is backed here and persisted in mcp-state.json (0600, the
// same file that holds token hashes) — a toggle that only flips local
// UI state would lie to the owner about protection. The webhook secret
// is stored for signing and never returned to the UI; only whether one
// is saved crosses the API.

import (
	"fmt"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// storedOwnerSettings is the persisted form. Pointer bools distinguish
// "never set" (safe default on) from an explicit owner choice.
type storedOwnerSettings struct {
	GuardSensitiveApps *bool  `json:"guard_sensitive_apps,omitempty"`
	ControlIndicator   *bool  `json:"control_indicator,omitempty"`
	KeepAwake          *bool  `json:"keep_awake,omitempty"`
	UpdateChecks       *bool  `json:"update_checks,omitempty"`
	AutoPermission     *bool  `json:"auto_permission,omitempty"`
	AutoPermissionAt   int64  `json:"auto_permission_at,omitempty"`
	NetworkMode        string `json:"network_mode,omitempty"`
	Hostname           string `json:"hostname,omitempty"`
	WebhookURL         string `json:"webhook_url,omitempty"`
	WebhookSecret      string `json:"webhook_secret,omitempty"`
	WebhookApps        string `json:"webhook_apps,omitempty"`
}

// ownerSettings is the UI-facing view: defaults resolved, secret withheld.
type ownerSettings struct {
	GuardSensitiveApps bool   `json:"guard_sensitive_apps"`
	ControlIndicator   bool   `json:"control_indicator"`
	KeepAwake          bool   `json:"keep_awake"`
	UpdateChecks       bool   `json:"update_checks"`
	AutoPermission     bool   `json:"auto_permission"`
	NetworkMode        string `json:"network_mode"`
	Hostname           string `json:"hostname"`
	WebhookURL         string `json:"webhook_url"`
	WebhookHasSecret   bool   `json:"webhook_has_secret"`
	WebhookApps        string `json:"webhook_apps"`
	// Effective values this run is actually serving with; when they differ
	// from the saved ones a restart applies the change.
	EffectiveNetworkMode string `json:"effective_network_mode"`
	EffectiveHostname    string `json:"effective_hostname"`
	RestartNeeded        bool   `json:"restart_needed"`
}

// ownerSettingsUpdate is a partial update; nil fields stay unchanged.
// A blank webhook secret keeps the saved one (the UI never sees it, so
// it cannot send it back); send webhook_url "" to turn the webhook off.
type ownerSettingsUpdate struct {
	GuardSensitiveApps *bool   `json:"guard_sensitive_apps"`
	ControlIndicator   *bool   `json:"control_indicator"`
	KeepAwake          *bool   `json:"keep_awake"`
	UpdateChecks       *bool   `json:"update_checks"`
	AutoPermission     *bool   `json:"auto_permission"`
	NetworkMode        *string `json:"network_mode"`
	Hostname           *string `json:"hostname"`
	WebhookURL         *string `json:"webhook_url"`
	WebhookSecret      *string `json:"webhook_secret"`
	WebhookApps        *string `json:"webhook_apps"`
}

func boolOr(p *bool, def bool) bool {
	if p == nil {
		return def
	}
	return *p
}

// controlIndicatorEnabled gates the tray connected glyph. Package-level
// because the tray controller is; set from settings on load and change.
var controlIndicatorEnabled atomic.Bool

func init() { controlIndicatorEnabled.Store(true) }

// storedSettingsLocked returns the persisted settings, creating the
// record on first use. The caller holds a.mu.
func (a *App) storedSettingsLocked() *storedOwnerSettings {
	if a.state.Settings == nil {
		a.state.Settings = &storedOwnerSettings{}
	}
	return a.state.Settings
}

func (a *App) ownerSettings() ownerSettings {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.ownerSettingsLocked()
}

func (a *App) ownerSettingsLocked() ownerSettings {
	s := a.storedSettingsLocked()
	out := ownerSettings{
		GuardSensitiveApps:   boolOr(s.GuardSensitiveApps, true),
		ControlIndicator:     boolOr(s.ControlIndicator, true),
		KeepAwake:            boolOr(s.KeepAwake, true),
		UpdateChecks:         boolOr(s.UpdateChecks, true),
		AutoPermission:       boolOr(s.AutoPermission, false),
		NetworkMode:          s.NetworkMode,
		Hostname:             s.Hostname,
		WebhookURL:           s.WebhookURL,
		WebhookHasSecret:     s.WebhookSecret != "",
		WebhookApps:          s.WebhookApps,
		EffectiveNetworkMode: a.mode,
		EffectiveHostname:    a.hostname,
	}
	if out.NetworkMode == "" {
		out.NetworkMode = modeFunnel
	}
	if out.Hostname == "" {
		out.Hostname = "winpod"
	}
	if out.EffectiveNetworkMode == "" {
		out.EffectiveNetworkMode = out.NetworkMode
	}
	if out.EffectiveHostname == "" {
		out.EffectiveHostname = out.Hostname
	}
	out.RestartNeeded = out.NetworkMode != out.EffectiveNetworkMode ||
		out.Hostname != out.EffectiveHostname
	return out
}

// webhookConfig returns the delivery config including the secret. It
// never crosses the UI API.
func (a *App) webhookConfig() (url, secret, apps string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	s := a.storedSettingsLocked()
	return s.WebhookURL, s.WebhookSecret, s.WebhookApps
}

func validHostname(h string) bool {
	if len(h) < 1 || len(h) > 63 || h[0] == '-' || h[len(h)-1] == '-' {
		return false
	}
	for _, r := range h {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-') {
			return false
		}
	}
	return true
}

func validWebhookURL(raw string) error {
	if raw == "" {
		return nil // empty turns the webhook off
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return fmt.Errorf("webhook URL must be an http(s) URL")
	}
	if u.User != nil {
		return fmt.Errorf("webhook URL must not contain credentials; use the signing secret")
	}
	return nil
}

// updateOwnerSettings validates the whole update before applying any of
// it, persists, then applies the live side effects (indicator, keep-awake).
// Network mode/hostname apply on the next start — the UI says so.
func (a *App) updateOwnerSettings(upd ownerSettingsUpdate) (ownerSettings, error) {
	if upd.NetworkMode != nil {
		if _, err := parseMode(*upd.NetworkMode); err != nil || *upd.NetworkMode == "" {
			return ownerSettings{}, fmt.Errorf("network_mode must be %q or %q", modeFunnel, modeTailnet)
		}
	}
	if upd.Hostname != nil && !validHostname(strings.ToLower(strings.TrimSpace(*upd.Hostname))) {
		return ownerSettings{}, fmt.Errorf("hostname must be one DNS label (a-z, 0-9, -)")
	}
	if upd.WebhookURL != nil {
		if err := validWebhookURL(strings.TrimSpace(*upd.WebhookURL)); err != nil {
			return ownerSettings{}, err
		}
	}
	a.mu.Lock()
	before := *a.storedSettingsLocked()
	s := a.storedSettingsLocked()
	if upd.GuardSensitiveApps != nil {
		s.GuardSensitiveApps = upd.GuardSensitiveApps
	}
	if upd.ControlIndicator != nil {
		s.ControlIndicator = upd.ControlIndicator
	}
	if upd.KeepAwake != nil {
		s.KeepAwake = upd.KeepAwake
	}
	if upd.UpdateChecks != nil {
		s.UpdateChecks = upd.UpdateChecks
	}
	if upd.AutoPermission != nil {
		s.AutoPermission = upd.AutoPermission
	}
	if upd.NetworkMode != nil {
		s.NetworkMode = *upd.NetworkMode
	}
	if upd.Hostname != nil {
		s.Hostname = strings.ToLower(strings.TrimSpace(*upd.Hostname))
	}
	if upd.WebhookURL != nil {
		s.WebhookURL = strings.TrimSpace(*upd.WebhookURL)
	}
	if upd.WebhookSecret != nil && *upd.WebhookSecret != "" {
		s.WebhookSecret = *upd.WebhookSecret
	}
	if upd.WebhookApps != nil {
		s.WebhookApps = strings.TrimSpace(*upd.WebhookApps)
	}
	if err := a.saveStateLocked(); err != nil {
		*a.storedSettingsLocked() = before
		a.mu.Unlock()
		return ownerSettings{}, err
	}
	out := a.ownerSettingsLocked()
	a.mu.Unlock()
	controlIndicatorEnabled.Store(out.ControlIndicator)
	applyKeepAwake(a)
	if upd.AutoPermission != nil && out.AutoPermission {
		go a.maybeAutoResumePermissions()
	}
	return out, nil
}

// resolveNetworkSettings picks the mode/hostname for this run: explicit
// environment wins, then the owner's saved UI choice, then defaults.
func resolveNetworkSettings(envMode, envHostname string, saved ownerSettings) (mode, hostname string) {
	mode, hostname = saved.NetworkMode, saved.Hostname
	if envMode != "" {
		mode = envMode
	}
	if envHostname != "" {
		hostname = envHostname
	}
	if mode == "" {
		mode = modeFunnel
	}
	if hostname == "" {
		hostname = "winpod"
	}
	return mode, hostname
}

// desiredKeepAwake: only while the owner enabled it, WinPod is not
// paused, and a client actually holds the screen lease. Mere
// connection, pairing, channel warmth or recent activity never keep
// the PC awake; pause/revoke/interrupt/lease-expiry release at once.
func desiredKeepAwake(enabled, paused, leaseActive bool) bool {
	return enabled && !paused && leaseActive
}

// keepAwakeApp is the running app lease changes re-evaluate against.
var keepAwakeApp atomic.Pointer[App]

// keepAwakeExpiryTimer releases keep-awake at lease expiry without
// waiting for the tray timer tick.
var (
	keepAwakeTimerMu sync.Mutex
	keepAwakeTimer   *time.Timer
)

func applyKeepAwake(a *App) {
	if a == nil {
		return
	}
	keepAwakeApp.Store(a)
	leaseActive := a.lease.active()
	setKeepAwakePlatform(desiredKeepAwake(a.ownerSettings().KeepAwake, a.isPaused(), leaseActive))
	// Schedule the release for the moment the idle lease expires.
	keepAwakeTimerMu.Lock()
	if keepAwakeTimer != nil {
		keepAwakeTimer.Stop()
		keepAwakeTimer = nil
	}
	if leaseActive {
		if d := a.lease.expiresIn(); d > 0 {
			keepAwakeTimer = time.AfterFunc(d+50*time.Millisecond, applyKeepAwakeGlobal)
		}
	}
	keepAwakeTimerMu.Unlock()
}

func applyKeepAwakeGlobal() {
	if a := keepAwakeApp.Load(); a != nil {
		applyKeepAwake(a)
	}
}
