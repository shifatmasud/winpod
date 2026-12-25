//go:build !windows

package main

// No desktop to keep awake off Windows; the setting still persists and
// the decision logic (desiredKeepAwake) is shared and tested.
func setKeepAwakePlatform(bool) {}
