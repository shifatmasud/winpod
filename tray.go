package main

// Tray icon with connection-state visibility (issue #32). The console window
// is WinPod's UI, but a permanently installed agent should not occupy the
// taskbar forever - and a permanently visible console is a permanently
// visible pairing-code surface. The tray icon answers both: the console can
// hide, and the icon itself becomes the passive "you are being controlled
// right now" signal that the trust model wants.
//
// Visibility state machine (deliberately small; see the maintainer's scoping
// in #32):
//
//   - the user override is a tri-state: auto (the state machine decides),
//     explicitly shown, explicitly hidden. The tray click toggles between
//     the latter two based on what is currently visible, and the periodic
//     sync never undoes them - a click is a decision, not a suggestion.
//   - an active pairing request beats every kind of hiding, including an
//     explicit user hide, because hiding must never conceal a consent
//     decision. Consent episodes have no reliable completion hook - an
//     abandoned page is indistinguishable from a slow user - so attention
//     decays after a window, and approval clears it immediately. A hide
//     demanded during attention is remembered and takes effect when the
//     episode ends.
//   - automatic control only ever hides supervised agents, after the
//     startup grace (long enough for the owner to see the agent came up),
//     and never while no client has ever been paired - the first pairing
//     cannot happen without reading the console. Never-paired only gates
//     the automatic hide; a user who deliberately hides the console knows
//     where the tray icon is.
//   - manual starts never auto-hide at all - if you launched it in a
//     console, you asked to see it - but a manual-mode user hide sticks
//     exactly like a supervised one.
//
// The icon is the stylized dark app icon (outside opened UI); a blue dot
// marks active connection, no dot while idle. "Connected" is recent authenticated activity -
// MCP here is stateless POST-per-call, and an active agent is chatty, so a
// short activity window separates use from mere pairing.

import (
	"bytes"
	_ "embed"
	"image/png"
	"sync"
	"sync/atomic"
	"time"
)

// trayConnectedWindow is how long after the last authenticated request an
// agent still counts as connected. Active agents poll or call tools far more
// often than this; an idle-but-paired client correctly reads as idle.
const trayConnectedWindow = 90 * time.Second

// trayStartupGrace is how long the console stays visible after startup
// before the supervised auto-hide kicks in - long enough for the owner to
// see that the agent came up at all.
const trayStartupGrace = 15 * time.Second

// trayPairingAttention is how long a pairing request keeps the console in
// the attention state. Long enough for a slow user, short enough that an
// abandoned consent page does not pin the console open forever.
const trayPairingAttention = 5 * time.Minute

// trayPlatform is the seam the Windows implementation fills and tests fake.
type trayPlatform interface {
	setConsoleHidden(hidden bool)
	setTrayConnected(connected bool)
}

// trayController holds the state machine. The platform calls happen outside
// the mutex.
// trayOverride is the user's explicit visibility decision. overrideAuto
// leaves control to the state machine; the two others are set by tray clicks
// and stick until the next click.
type trayOverride int

const (
	overrideAuto trayOverride = iota
	overrideShown
	overrideHidden
)

type trayController struct {
	mu            sync.Mutex
	platform      trayPlatform
	supervised    bool
	neverPaired   func() bool // no client has ever been paired
	isPaused      func() bool // control plane currently paused
	setPaused     func(bool)  // owner-initiated pause toggle
	openUI        func()      // tray menu "Open WinPod UI"
	hidden        bool
	override      trayOverride
	pairingUntil  time.Time
	connectedHint atomic.Int64 // unix nano of last authenticated request
	startupDone   bool
	now           func() time.Time
}

func newTrayController(platform trayPlatform, supervised bool, neverPaired func() bool, isPaused func() bool, setPaused func(bool)) *trayController {
	if isPaused == nil {
		isPaused = func() bool { return false }
	}
	if setPaused == nil {
		setPaused = func(bool) {}
	}
	return &trayController{
		platform:    platform,
		supervised:  supervised,
		neverPaired: neverPaired,
		isPaused:    isPaused,
		setPaused:   setPaused,
		now:         time.Now,
	}
}

// pairingActiveLocked reports whether a live pairing episode is forcing
// the console visible right now. This is the one non-negotiable in the
// machine: it beats even an explicit user hide.
func (c *trayController) pairingActiveLocked() bool {
	return c.now().Before(c.pairingUntil)
}

// noteClientActivity records an authenticated request. Called from the
// bearer-auth chokepoint, so it covers every tool call, poll and file
// transfer of every paired client.
func (c *trayController) noteClientActivity() {
	c.connectedHint.Store(c.now().UnixNano())
}

// trayConnected reports whether an agent is currently active.
func (c *trayController) trayConnected() bool {
	last := c.connectedHint.Load()
	return last != 0 && c.now().Sub(time.Unix(0, last)) < trayConnectedWindow
}

// desiredHidden is the pure heart of the state machine.
func desiredHidden(supervised, pairingActive, neverPaired, startupDone bool, override trayOverride) bool {
	if pairingActive {
		return false
	}
	switch override {
	case overrideShown:
		return false
	case overrideHidden:
		return true
	}
	if !supervised || !startupDone || neverPaired {
		return false
	}
	return true
}

// apply recomputes visibility and drives the platform on change.
func (c *trayController) apply() {
	c.mu.Lock()
	hidden := desiredHidden(c.supervised, c.pairingActiveLocked(), c.neverPaired(), c.startupDone, c.override)
	changed := hidden != c.hidden
	c.hidden = hidden
	c.mu.Unlock()
	if changed {
		c.platform.setConsoleHidden(hidden)
	}
}

// pairingRequest arrives from the OAuth entry points when a real pairing
// request comes in. It starts the attention window; the user override is
// never touched: attention forces visibility regardless, and dropping the user's
// explicit choice here would re-hide a console they opened once the pairing
// resolves.
func (c *trayController) pairingRequest() {
	c.mu.Lock()
	c.pairingUntil = c.now().Add(trayPairingAttention)
	c.mu.Unlock()
	c.apply()
}

// pairingDone arrives when the pairing resolves. The attention window
// closes immediately rather than decaying.
func (c *trayController) pairingDone() {
	c.mu.Lock()
	c.pairingUntil = time.Time{}
	c.mu.Unlock()
	c.apply()
}

// userToggle implements the tray click. The demand keys off what is
// visible right now: a visible console means the user wants it gone, a
// hidden one means they want it back. While a pairing episode suppresses
// hiding the click cannot take effect immediately, but it is still recorded
// - repeated clicks simply repeat the same demand - and it takes effect the
// moment the episode ends.
func (c *trayController) userToggle() {
	c.mu.Lock()
	if c.hidden {
		c.override = overrideShown
	} else {
		c.override = overrideHidden
	}
	c.mu.Unlock()
	c.apply()
}

// userPauseToggle flips the control plane pause state. It is the tray menu
// equivalent of the console "pause"/"resume" commands: while paused the
// agent refuses /mcp, new authorizations and token requests - the owner can
// freeze remote control without killing the service.
func (c *trayController) userPauseToggle() {
	c.setPaused(!c.isPaused())
}

// userOpenUI opens the owner UI from the tray menu.
func (c *trayController) userOpenUI() {
	if c.openUI != nil {
		c.openUI()
	}
}

// paused reports the current pause state for menu labels and the tooltip.
func (c *trayController) paused() bool {
	return c.isPaused()
}

// startupComplete is called once after the grace period.
func (c *trayController) startupComplete() {
	c.mu.Lock()
	if c.startupDone {
		c.mu.Unlock()
		return
	}
	c.startupDone = true
	c.mu.Unlock()
	c.apply()
}

// syncIcon is called periodically: the connected glyph follows activity,
// and visibility is re-evaluated so a decayed attention window re-hides.
func (c *trayController) syncIcon() {
	// Control indicator setting gates the connected glyph.
	// Keep-awake follows the screen lease (applyKeepAwakeGlobal is
	// only the expiry backstop; lease changes apply immediately).
	c.platform.setTrayConnected(c.trayConnected() && controlIndicatorEnabled.Load())
	c.apply()
	applyKeepAwakeGlobal()
}

// Locking discipline: callers may invoke the hooks while holding app.mu
// (the bearer-auth path does), so nothing holding trayCtlMu may ever acquire
// app.mu. The hooks therefore copy the controller under the mutex and invoke
// it after releasing - keep it that way.
var (
	trayCtlMu sync.Mutex
	trayCtl   *trayController
)

// trayNoteClientActivity is the package-level hook for the auth path.
func trayNoteClientActivity() {
	trayCtlMu.Lock()
	c := trayCtl
	trayCtlMu.Unlock()
	if c != nil {
		c.noteClientActivity()
	}
}

// trayNotePairingRequest is the hook for the OAuth pairing entries.
func trayNotePairingRequest() {
	trayCtlMu.Lock()
	c := trayCtl
	trayCtlMu.Unlock()
	if c != nil {
		c.pairingRequest()
	}
}

// trayNotePairingDone is the hook for pairing completion.
func trayNotePairingDone() {
	trayCtlMu.Lock()
	c := trayCtl
	trayCtlMu.Unlock()
	if c != nil {
		c.pairingDone()
	}
}

func registerTrayController(c *trayController) {
	trayCtlMu.Lock()
	trayCtl = c
	trayCtlMu.Unlock()
}

//go:embed tray-icon.png
var trayIconPNG []byte

// renderIconPixels returns the stylized dark app icon as BGRA, with a blue
// status dot bottom-right while an agent is active.
func renderIconPixels(connected bool, size int) []byte {
	out := make([]byte, size*size*4)
	img, err := png.Decode(bytes.NewReader(trayIconPNG))
	if err != nil {
		return out
	}
	b := img.Bounds()
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			sx := b.Min.X + x*b.Dx()/size
			sy := b.Min.Y + y*b.Dy()/size
			r, g, bl, a := img.At(sx, sy).RGBA()
			i := (y*size + x) * 4
			out[i+0] = uint8(bl >> 8)
			out[i+1] = uint8(g >> 8)
			out[i+2] = uint8(r >> 8)
			out[i+3] = uint8(a >> 8)
		}
	}
	if connected {
		cx, cy, rad := size*3/4, size*3/4, size/6
		for y := 0; y < size; y++ {
			for x := 0; x < size; x++ {
				dx, dy := x-cx, y-cy
				if dx*dx+dy*dy <= rad*rad {
					i := (y*size + x) * 4
					out[i+0], out[i+1], out[i+2], out[i+3] = 0xF2, 0x76, 0x24, 0xFF
				}
			}
		}
	}
	return out
}
