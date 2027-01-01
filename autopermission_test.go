package main

import (
	"testing"
	"time"
)

func TestShouldAutoResumePermissions(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	cases := []struct {
		name    string
		enabled bool
		paused  bool
		clients int
		last    time.Time
		want    bool
	}{
		{"opted in, paired, never tried", true, false, 1, time.Time{}, true},
		{"not opted in", false, false, 1, time.Time{}, false},
		{"paused stops it", true, true, 1, time.Time{}, false},
		{"no pairing yet (revoked/none)", true, false, 0, time.Time{}, false},
		{"rate limited within a day", true, false, 1, now.Add(-time.Hour), false},
		{"a day later retries", true, false, 1, now.Add(-25 * time.Hour), true},
	}
	for _, c := range cases {
		if got := shouldAutoResumePermissions(c.enabled, c.paused, c.clients, c.last, now); got != c.want {
			t.Errorf("%s: got %v want %v", c.name, got, c.want)
		}
	}
}

func TestRevokeAllTurnsOffAutoPermission(t *testing.T) {
	a := newApp(t.TempDir())
	on := true
	if _, err := a.updateOwnerSettings(ownerSettingsUpdate{AutoPermission: &on}); err != nil {
		t.Fatal(err)
	}
	if !a.ownerSettings().AutoPermission {
		t.Fatal("auto_permission did not turn on")
	}
	if _, _, err := a.revokeAll(); err != nil {
		t.Fatal(err)
	}
	if a.ownerSettings().AutoPermission {
		t.Fatal("revoke-all must turn auto-permission off")
	}
}

func TestAutoPermissionDefaultsOff(t *testing.T) {
	a := newApp(t.TempDir())
	if a.ownerSettings().AutoPermission {
		t.Fatal("auto-permission must be owner opt-in, default off")
	}
}
