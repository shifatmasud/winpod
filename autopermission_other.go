//go:build !windows

package main

func refreshAutostartIfInstalled() error { return nil }
func ensureFirewallRule() error          { return nil }
