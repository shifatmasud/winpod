//go:build !windows

package main

// No agent overlay exists off Windows; hiding it is a no-op.
func agentOverlayHide() {}
