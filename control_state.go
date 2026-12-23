package main

// Pause must survive updates and restarts: a paused WinPod that silently
// resumes after an update breaks the kill-switch promise. Persisted next
// to mcp-state.json in the state dir, which the updater never touches.

import (
	"encoding/json"
	"os"
	"path/filepath"
)

func pausedStatePath(stateDir string) string {
	return filepath.Join(stateDir, "control.json")
}

func persistPaused(stateDir string, paused bool) {
	data, _ := json.Marshal(map[string]bool{"paused": paused})
	tmp := pausedStatePath(stateDir) + ".tmp"
	if os.WriteFile(tmp, data, 0o600) == nil {
		os.Rename(tmp, pausedStatePath(stateDir))
	}
}

func loadPaused(stateDir string) bool {
	data, err := os.ReadFile(pausedStatePath(stateDir))
	if err != nil {
		return false
	}
	var v map[string]bool
	return json.Unmarshal(data, &v) == nil && v["paused"]
}
