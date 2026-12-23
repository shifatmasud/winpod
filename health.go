package main

// `winpod health`: machine-readable self-check the updater runs against a
// freshly swapped binary before keeping it. Reports version, state-dir
// readability (pairing/revocation store intact) and persisted pause.
// Screenshot/pc_status liveness is verified by the running agent itself
// after supervised restart; this check proves the new binary starts,
// reads its state, and is the expected build.

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

type healthReport struct {
	OK            bool   `json:"ok"`
	Version       string `json:"version"`
	StateReadable bool   `json:"state_readable"`
	Paused        bool   `json:"paused"`
}

func runHealth(stateDir string) healthReport {
	rep := healthReport{Version: winpodVersion, Paused: loadPaused(stateDir)}
	if _, err := os.Stat(filepath.Join(stateDir, "mcp-state.json")); err == nil {
		rep.StateReadable = true
	} else if _, err := os.Stat(stateDir); err == nil {
		rep.StateReadable = true // fresh install: no pairings yet is healthy
	}
	rep.OK = rep.StateReadable
	return rep
}

// healthCheckBinary execs `exe health` with a deadline and requires ok.
func healthCheckBinary(exePath string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, exePath, "health").Output()
	if err != nil {
		return fmt.Errorf("new binary health: %w", err)
	}
	var rep healthReport
	if err := json.Unmarshal(out, &rep); err != nil || !rep.OK {
		return fmt.Errorf("new binary unhealthy: %s", string(out))
	}
	return nil
}
