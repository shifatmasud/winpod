package main

// Self-update loop: signed release manifest -> verified download -> atomic
// binary swap -> health check -> rollback on failure.
//
// Trust rules (fail closed):
//   - The manifest must carry a valid Ed25519 signature from the release
//     key whose public half is embedded at build time
//     (-ldflags -X main.updatePublicKeyB64=...). No key, no update.
//   - The asset must match the manifest SHA-256 and size exactly.
//   - Asset and manifest URLs must be https.
//   - Downgrades are refused; `winpod update --repair` reinstalls the
//     same-or-older signed build only when the owner explicitly asks.
//   - The state directory (pairing tokens, revocations, Tailscale node,
//     persisted pause) is never touched: only the binary is swapped, so
//     pairing/pause/revoke survive every update and rollback. The
//     launcher already re-invokes the binary by path, so a swapped binary
//     is picked up on the next supervised restart.

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// winpodVersion is stamped by the release workflow (-X main.winpodVersion).
var winpodVersion = "dev"

// updatePublicKeyB64 is the base64 Ed25519 release public key, stamped by
// the release workflow. Empty in dev builds: updates refuse to run.
var updatePublicKeyB64 = ""

const (
	updateManifestURL = "https://github.com/shifatmasud/winpod/releases/latest/download/manifest.json"
	maxManifestBytes  = 64 << 10
	maxAssetBytes     = 128 << 20
)

type releaseAsset struct {
	GOOS   string `json:"goos"`
	GOARCH string `json:"goarch"`
	URL    string `json:"url"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

type releaseManifest struct {
	Version string         `json:"version"`
	Channel string         `json:"channel"`
	Assets  []releaseAsset `json:"assets"`
}

func verifyManifest(data, sig []byte, pub ed25519.PublicKey) (*releaseManifest, error) {
	if len(pub) != ed25519.PublicKeySize || !ed25519.Verify(pub, data, sig) {
		return nil, fmt.Errorf("release manifest signature invalid")
	}
	var m releaseManifest
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("release manifest: %w", err)
	}
	if m.Version == "" || len(m.Assets) == 0 {
		return nil, fmt.Errorf("release manifest incomplete")
	}
	return &m, nil
}

// compareVersions compares vX.Y.Z tags; returns -1, 0 or 1.
func compareVersions(a, b string) int {
	parse := func(s string) [3]int {
		var out [3]int
		for i, p := range strings.SplitN(strings.TrimPrefix(s, "v"), ".", 3) {
			if i > 2 {
				break
			}
			out[i], _ = strconv.Atoi(strings.SplitN(p, "-", 2)[0])
		}
		return out
	}
	pa, pb := parse(a), parse(b)
	for i := 0; i < 3; i++ {
		if pa[i] != pb[i] {
			if pa[i] < pb[i] {
				return -1
			}
			return 1
		}
	}
	return 0
}

type updater struct {
	exePath  string
	stateDir string // never written; kept to prove/document preservation
	client   *http.Client
	// health verifies the swapped-in binary (pc_status/screenshot seam in
	// production: `winpod health`). Failure triggers rollback.
	health func(exePath string) error
}

func (u *updater) assetFor(m *releaseManifest) (*releaseAsset, error) {
	for i := range m.Assets {
		if m.Assets[i].GOOS == runtime.GOOS && m.Assets[i].GOARCH == runtime.GOARCH {
			return &m.Assets[i], nil
		}
	}
	return nil, fmt.Errorf("no %s/%s asset in release %s", runtime.GOOS, runtime.GOARCH, m.Version)
}

// download fetches the asset to dst, resuming a partial file left by an
// interrupted run with a Range request instead of restarting from zero.
// The partial is only trusted after the whole-file SHA-256 and size
// match the signed manifest; a checksum mismatch deletes it so a
// corrupt partial can never poison the next attempt. A server that
// ignores Range (200 instead of 206) restarts the file cleanly.
func (u *updater) download(a *releaseAsset, dst string) error {
	if !strings.HasPrefix(a.URL, "https://") {
		return fmt.Errorf("refusing non-https asset URL")
	}
	client := u.client
	if client == nil {
		client = &http.Client{Timeout: 5 * time.Minute}
	}
	var have int64
	if info, err := os.Stat(dst); err == nil {
		have = info.Size()
		if have > a.Size {
			os.Remove(dst)
			have = 0
		}
	}
	if have < a.Size {
		req, err := http.NewRequest(http.MethodGet, a.URL, nil)
		if err != nil {
			return err
		}
		if have > 0 {
			req.Header.Set("Range", fmt.Sprintf("bytes=%d-", have))
		}
		resp, err := client.Do(req)
		if err != nil {
			return err // partial kept: next attempt resumes
		}
		defer resp.Body.Close()
		appendMode := have > 0 && resp.StatusCode == http.StatusPartialContent
		if resp.StatusCode != http.StatusOK && !appendMode {
			return fmt.Errorf("download: %s", resp.Status)
		}
		flags := os.O_CREATE | os.O_WRONLY
		if appendMode {
			flags |= os.O_APPEND
		} else {
			flags |= os.O_TRUNC
			have = 0
		}
		f, err := os.OpenFile(dst, flags, 0o755)
		if err != nil {
			return err
		}
		n, err := io.Copy(f, io.LimitReader(resp.Body, a.Size-have+1))
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return err // partial kept for resume
		}
		have += n
	}
	if have != a.Size {
		return fmt.Errorf("asset size mismatch (got %d bytes, want %d); partial kept for resume", have, a.Size)
	}
	f, err := os.Open(dst)
	if err != nil {
		return err
	}
	h := sha256.New()
	_, err = io.Copy(h, f)
	f.Close()
	if err != nil {
		return err
	}
	if hex.EncodeToString(h.Sum(nil)) != strings.ToLower(a.SHA256) {
		os.Remove(dst)
		return fmt.Errorf("asset checksum mismatch (got %d bytes); partial discarded", have)
	}
	return nil
}

// apply swaps in the manifest's asset for this platform. repair=true is the
// owner's explicit same/older reinstall; otherwise downgrades refuse.
func (u *updater) apply(m *releaseManifest, repair bool) error {
	if !repair && winpodVersion != "dev" && compareVersions(m.Version, winpodVersion) <= 0 {
		return fmt.Errorf("refusing downgrade/no-op: %s is not newer than %s (use --repair to reinstall)", m.Version, winpodVersion)
	}
	a, err := u.assetFor(m)
	if err != nil {
		return err
	}
	dir := filepath.Dir(u.exePath)
	tmp := filepath.Join(dir, ".winpod-update.tmp")
	backup := u.exePath + ".bak"
	if err := u.download(a, tmp); err != nil {
		return err
	}
	// Windows allows renaming a running exe; it does not allow overwriting
	// one. Rename current -> .bak, new -> current, health-check, and put
	// .bak back on any failure. State dir is untouched throughout.
	os.Remove(backup)
	if err := os.Rename(u.exePath, backup); err != nil {
		return fmt.Errorf("backup current binary: %w", err)
	}
	if err := os.Rename(tmp, u.exePath); err != nil {
		os.Rename(backup, u.exePath)
		return fmt.Errorf("install new binary: %w", err)
	}
	if u.health != nil {
		if err := u.health(u.exePath); err != nil {
			os.Remove(u.exePath)
			if rerr := os.Rename(backup, u.exePath); rerr != nil {
				return fmt.Errorf("health check failed (%v) and rollback failed: %w", err, rerr)
			}
			return fmt.Errorf("health check failed, rolled back: %w", err)
		}
	}
	return nil // .bak kept: `winpod update --rollback` restores it manually.
}

// rollback restores the .bak binary kept by the last successful update.
func (u *updater) rollback() error {
	backup := u.exePath + ".bak"
	if _, err := os.Stat(backup); err != nil {
		return fmt.Errorf("no backup binary to roll back to")
	}
	failed := u.exePath + ".failed"
	os.Remove(failed)
	if err := os.Rename(u.exePath, failed); err != nil {
		return err
	}
	if err := os.Rename(backup, u.exePath); err != nil {
		os.Rename(failed, u.exePath)
		return err
	}
	return nil
}

func fetchManifest(client *http.Client) (*releaseManifest, error) {
	pub, err := base64.StdEncoding.DecodeString(updatePublicKeyB64)
	if err != nil || len(pub) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("this build has no embedded release key; updates are disabled")
	}
	return fetchManifestFrom(client, updateManifestURL, ed25519.PublicKey(pub))
}

// fetchManifestFrom always makes a fresh check: no-cache headers so a
// CDN or intermediary cache can never answer "latest" with a stale
// manifest, and the signature is verified before anything is trusted.
func fetchManifestFrom(client *http.Client, manifestURL string, pub ed25519.PublicKey) (*releaseManifest, error) {
	if client == nil {
		client = &http.Client{Timeout: time.Minute}
	}
	get := func(url string, cap int64) ([]byte, error) {
		req, err := http.NewRequest(http.MethodGet, url, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Cache-Control", "no-cache")
		req.Header.Set("Pragma", "no-cache")
		resp, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("%s: %s", url, resp.Status)
		}
		return io.ReadAll(io.LimitReader(resp.Body, cap))
	}
	data, err := get(manifestURL, maxManifestBytes)
	if err != nil {
		return nil, err
	}
	sigB64, err := get(manifestURL+".sig", 4096)
	if err != nil {
		return nil, err
	}
	sig, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(sigB64)))
	if err != nil {
		return nil, fmt.Errorf("manifest signature encoding: %w", err)
	}
	return verifyManifest(data, sig, pub)
}

// Owner-UI update hooks (ui.go): the PC card's Check/Repair/Roll back
// buttons run the same signed-manifest loop as `winpod update`, never a
// fake result. Status is the last check this run; before any check it
// says so plainly.
var updateUIState struct {
	sync.Mutex
	status map[string]any
}

// updateRunMu serializes update actions: a double-click (or auto-check
// racing a manual update) is refused with the reason, never raced
// against the binary swap or silently swallowed.
var updateRunMu sync.Mutex

func init() {
	uiUpdateStatusHook = func() any {
		updateUIState.Lock()
		defer updateUIState.Unlock()
		if updateUIState.status == nil {
			return map[string]any{
				"state": "unknown", "current": winpodVersion, "latest": "",
				"message": "Not checked yet this run.",
			}
		}
		return updateUIState.status
	}
	uiUpdateActionHook = func(action string) (any, error) {
		setStatus := func(state, latest, message string) map[string]any {
			st := map[string]any{"state": state, "current": winpodVersion,
				"latest": latest, "message": message,
				"checked_at": time.Now().UnixMilli()}
			updateUIState.Lock()
			updateUIState.status = st
			updateUIState.Unlock()
			return st
		}
		if !updateRunMu.TryLock() {
			err := fmt.Errorf("an update action is already running; wait for it to finish, then check again")
			return setStatus("busy", "", "Update already running — "+err.Error()), err
		}
		defer updateRunMu.Unlock()
		exePath, err := os.Executable()
		if err != nil {
			return setStatus("error", "", err.Error()), err
		}
		u := &updater{exePath: exePath, stateDir: stateDirFor(), health: healthCheckBinary}
		switch action {
		case "check":
			setStatus("checking", "", "Checking for a newer WinPod…")
			m, err := fetchManifest(nil)
			if err != nil {
				return setStatus("error", "", "Update check failed: "+err.Error()), err
			}
			if winpodVersion != "dev" && compareVersions(m.Version, winpodVersion) <= 0 {
				return setStatus("current", m.Version, "You're on the newest WinPod ("+m.Version+")."), nil
			}
			return setStatus("available", m.Version, "WinPod "+m.Version+" is ready. Updating keeps your pairing and clients."), nil
		case "update", "repair":
			setStatus("working", "", "Downloading and verifying the signed update…")
			m, err := fetchManifest(nil)
			if err != nil {
				return setStatus("error", "", "Update failed: "+err.Error()), err
			}
			if err := u.apply(m, action == "repair"); err != nil {
				return setStatus("error", m.Version, "Update failed: "+err.Error()+" Nothing was changed; tap again to resume the download."), err
			}
			return setStatus("updated", m.Version, "Updated to "+m.Version+". Restart WinPod to run the new version; pairing and clients kept."), nil
		case "rollback":
			if err := u.rollback(); err != nil {
				return setStatus("error", "", "Roll back failed: "+err.Error()), err
			}
			return setStatus("rolled-back", "", "Back on the previous version. Restart WinPod; pairing and clients kept."), nil
		}
		err = fmt.Errorf("unknown update action %q", action)
		return setStatus("error", "", err.Error()), err
	}
}
