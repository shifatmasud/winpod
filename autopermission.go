package main

// Auto-permission (owner opt-in, default off): after an update or restart
// the owner should not have to re-grant what Windows lets us restore
// ourselves. Pairing tokens and the persisted pause already survive in
// the state directory; the prompts that repeat are the Windows Firewall
// allow prompt (keyed to the exe path, so a moved/updated binary asks
// again) and a stale at-logon autostart task pointing at an old path.
//
// What this does, only when the owner turned it on, the pod is not
// paused, and at least one client is paired:
//   - refreshes the existing autostart task to the current install path
//     (never installs autostart the owner did not ask for), and
//   - ensures a firewall allow rule for the current exe.
//
// Hard limits: it never elevates and never answers UAC/SmartScreen —
// those stay the owner's tap, by Windows design. Adding a firewall rule
// needs admin rights, so unelevated it fails quietly and is logged once;
// attempts are rate-limited to once a day so nothing can prompt-loop.
// Pause blocks it; revoke-all turns the setting itself off.

import (
	"log"
	"time"
)

const autoPermissionRetryAfter = 24 * time.Hour

func shouldAutoResumePermissions(enabled, paused bool, pairedClients int, lastAttempt, now time.Time) bool {
	if !enabled || paused || pairedClients == 0 {
		return false
	}
	return lastAttempt.IsZero() || now.Sub(lastAttempt) >= autoPermissionRetryAfter
}

// maybeAutoResumePermissions runs the rate-limited auto-resume once.
// Safe to call on every start and when the owner toggles the setting on.
func (a *App) maybeAutoResumePermissions() {
	a.mu.Lock()
	s := a.storedSettingsLocked()
	enabled := boolOr(s.AutoPermission, false)
	var last time.Time
	if s.AutoPermissionAt > 0 {
		last = time.Unix(s.AutoPermissionAt, 0)
	}
	clients := len(a.state.Clients)
	a.mu.Unlock()
	if !shouldAutoResumePermissions(enabled, a.isPaused(), clients, last, time.Now()) {
		return
	}
	// Stamp the attempt first: even a hard failure waits a day, so a
	// broken environment can never turn into a prompt loop.
	a.mu.Lock()
	a.storedSettingsLocked().AutoPermissionAt = time.Now().Unix()
	_ = a.saveStateLocked()
	a.mu.Unlock()
	if err := refreshAutostartIfInstalled(); err != nil {
		log.Printf("[AutoPermission] autostart refresh: %v", err)
	}
	if err := ensureFirewallRule(); err != nil {
		log.Printf("[AutoPermission] firewall rule not added (needs admin; Windows will ask once): %v", err)
	}
}
