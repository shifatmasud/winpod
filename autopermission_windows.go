//go:build windows

package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// refreshAutostartIfInstalled re-registers the at-logon task against the
// current install path, but only when the owner already installed
// autostart. It never creates the task unasked and never starts it.
func refreshAutostartIfInstalled() error {
	principal, err := currentUserPrincipal()
	if err != nil {
		return err
	}
	name := taskName(principal)
	if err := schtasks("/query", "/tn", name); err != nil {
		return nil // not installed: nothing the owner asked to resume
	}
	target, err := installPath()
	if err != nil {
		return err
	}
	if err := copySelf(target); err != nil {
		return err
	}
	xmlBytes, err := buildTaskXML(principal, target, filepath.Dir(target))
	if err != nil {
		return err
	}
	xmlFile, err := os.CreateTemp("", "winpod-task-*.xml")
	if err != nil {
		return err
	}
	xmlPath := xmlFile.Name()
	defer os.Remove(xmlPath)
	if _, err := xmlFile.Write(xmlBytes); err != nil {
		xmlFile.Close()
		return err
	}
	if err := xmlFile.Close(); err != nil {
		return err
	}
	return schtasks("/create", "/tn", name, "/xml", xmlPath, "/f")
}

// ensureFirewallRule adds an inbound allow rule for the current exe so a
// moved/updated binary does not re-trigger the Windows Firewall prompt.
// netsh needs admin rights to add rules; unelevated this returns an
// error and Windows asks the owner once, as before. Never elevates.
func ensureFirewallRule() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	show := exec.Command("netsh", "advfirewall", "firewall", "show", "rule", "name=WinPod")
	out, _ := show.CombinedOutput()
	if strings.Contains(strings.ToLower(string(out)), strings.ToLower(exe)) {
		return nil
	}
	add := exec.Command("netsh", "advfirewall", "firewall", "add", "rule",
		"name=WinPod", "dir=in", "action=allow", "program="+exe, "enable=yes", "profile=private")
	if out, err := add.CombinedOutput(); err != nil {
		return fmt.Errorf("netsh add rule: %v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}
