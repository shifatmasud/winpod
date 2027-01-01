//go:build windows

package main

// Agent-presence overlay: a full-screen, click-through, topmost layered
// window showing that a remote agent holds the screen, matching DroidPod:
//   1. Screen border glow on the display outline (Shade Win Focus blue)
//      with a brighter segment travelling around the perimeter.
//   2. Agent cursor arrow whose tip is the real cursor point.
//   3. "Agent controlling" pill above the bottom edge.
// It never takes focus or input (WS_EX_TRANSPARENT|NOACTIVATE), is excluded
// from screen capture where Windows supports it, is hidden while
// pc_screenshot captures, and fades out by lease expiry 10s after the last
// agent action. Rendering is per-pixel alpha via UpdateLayeredWindow; only
// the border band, cursor and pill regions are painted.

import (
	"math"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"
)

var (
	procUpdateLayeredWindow = user32.NewProc("UpdateLayeredWindow")
	procTextOutW            = gdi32.NewProc("TextOutW")
	procSetTextColor        = gdi32.NewProc("SetTextColor")
	procSetBkMode           = gdi32.NewProc("SetBkMode")
	procCreateFontW         = gdi32.NewProc("CreateFontW")
)

const (
	wmAgentOverlayShow = 0x0400 + 201 // WM_APP + 201
	overlayTimerID     = 7
	overlayLeaseMs     = 10_000
	overlayBandPx      = 56
)

type sizeStruct struct{ cx, cy int32 }
type blendFunction struct{ op, flags, alpha, format byte }

var agentOverlay struct {
	mu         sync.Mutex
	started    bool
	hwnd       atomic.Uintptr
	expiryMs   atomic.Int64
	cursorX    atomic.Int64
	cursorY    atomic.Int64
	suppressed atomic.Bool
}

// agentOverlayShow lifts the glow/cursor at a screen point and refreshes the
// 10s lease. Called on every agent input; cheap and non-blocking.
func agentOverlayShow(x, y int) {
	agentOverlay.cursorX.Store(int64(x))
	agentOverlay.cursorY.Store(int64(y))
	agentOverlay.expiryMs.Store(time.Now().UnixMilli() + overlayLeaseMs)
	agentOverlayEnsure()
	if hwnd := agentOverlay.hwnd.Load(); hwnd != 0 {
		procPostMessageW.Call(hwnd, wmAgentOverlayShow, 0, 0)
	}
}

// agentOverlayShowCursor lifts the overlay at the current cursor position
// (typing, keys, app launches have no target point of their own).
func agentOverlayShowCursor() {
	var pt point
	if r, _, _ := procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt))); r != 0 {
		agentOverlayShow(int(pt.X), int(pt.Y))
		return
	}
	w, h := screenSize()
	agentOverlayShow(w/2, h/2)
}

// agentOverlayHide drops the glow/cursor immediately (interrupt, pause,
// revoke): presence must not linger after control ends.
func agentOverlayHide() {
	agentOverlay.expiryMs.Store(0)
	if hwnd := agentOverlay.hwnd.Load(); hwnd != 0 {
		procPostMessageW.Call(hwnd, wmAgentOverlayShow, 0, 0)
	}
}

// agentOverlaySuppress hides the overlay while a screenshot captures, so the
// agent sees the clean desktop (same contract as DroidPod).
func agentOverlaySuppress(suppress bool) {
	agentOverlay.suppressed.Store(suppress)
	if hwnd := agentOverlay.hwnd.Load(); hwnd != 0 {
		procPostMessageW.Call(hwnd, wmAgentOverlayShow, 0, 0)
		if suppress {
			// Give DWM one frame to drop the layer before capture.
			time.Sleep(50 * time.Millisecond)
		}
	}
}

func agentOverlayEnsure() {
	agentOverlay.mu.Lock()
	defer agentOverlay.mu.Unlock()
	if agentOverlay.started {
		return
	}
	agentOverlay.started = true
	go agentOverlayThread()
}

type overlaySurface struct {
	w, h   int
	memDC  uintptr
	bmp    uintptr
	oldBmp uintptr
	bits   []byte
	font   uintptr
}

func agentOverlayThread() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	className := utf16Ptr("WinPodAgentOverlay")
	var wc wndClassEx
	wc.size = uint32(unsafe.Sizeof(wc))
	wc.wndProc = syscall.NewCallback(agentOverlayWndProc)
	wc.className = className
	if inst, _, _ := procGetModuleHandleW.Call(0); inst != 0 {
		wc.instance = inst
	}
	procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))

	w, h := screenSize()
	if w <= 0 || h <= 0 {
		return
	}
	const (
		wsExLayered     = 0x00080000
		wsExTransparent = 0x00000020
		wsExTopmost     = 0x00000008
		wsExToolWindow  = 0x00000080
		wsExNoActivate  = 0x08000000
		wsPopup         = 0x80000000
	)
	hwnd, _, _ := procCreateWindowExW.Call(
		wsExLayered|wsExTransparent|wsExTopmost|wsExToolWindow|wsExNoActivate,
		uintptr(unsafe.Pointer(className)), 0, wsPopup,
		0, 0, uintptr(w), uintptr(h), 0, 0, wc.instance, 0)
	if hwnd == 0 {
		return
	}
	agentOverlay.hwnd.Store(hwnd)
	// Keep the glow out of captures where the OS supports it (Win10 2004+).
	procSetWindowDisplayAff.Call(hwnd, wdaExcludeFromCapture)
	procSetTimer.Call(hwnd, overlayTimerID, 50, 0)
	agentOverlayRender(hwnd)

	var msg msgStruct
	for {
		r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
	}
}

func agentOverlayWndProc(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	switch msg {
	case wmAgentOverlayShow, wmTimer:
		agentOverlayRender(hwnd)
		return 0
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
	return r
}

var overlaySurf overlaySurface

func agentOverlayRender(hwnd uintptr) {
	now := time.Now().UnixMilli()
	if agentOverlay.suppressed.Load() || now > agentOverlay.expiryMs.Load() {
		procShowWindowAsync.Call(hwnd, 0) // SW_HIDE
		return
	}
	w, h := screenSize()
	if w <= 0 || h <= 0 {
		return
	}
	s := &overlaySurf
	if s.w != w || s.h != h || s.memDC == 0 {
		if s.memDC != 0 {
			procSelectObject.Call(s.memDC, s.oldBmp)
			procDeleteObject.Call(s.bmp)
			procDeleteDC.Call(s.memDC)
		}
		screenDC, _, _ := procGetDC.Call(0)
		if screenDC == 0 {
			return
		}
		memDC, _, _ := procCreateCompatibleDC.Call(screenDC)
		var bmi [40]byte
		*(*uint32)(unsafe.Pointer(&bmi[0])) = 40
		*(*int32)(unsafe.Pointer(&bmi[4])) = int32(w)
		*(*int32)(unsafe.Pointer(&bmi[8])) = int32(-h)
		*(*uint16)(unsafe.Pointer(&bmi[12])) = 1
		*(*uint16)(unsafe.Pointer(&bmi[14])) = 32
		var bits unsafe.Pointer
		bmp, _, _ := procCreateDIBSection.Call(memDC, uintptr(unsafe.Pointer(&bmi[0])), 0,
			uintptr(unsafe.Pointer(&bits)), 0, 0)
		procReleaseDC.Call(0, screenDC)
		if memDC == 0 || bmp == 0 || bits == nil {
			return
		}
		old, _, _ := procSelectObject.Call(memDC, bmp)
		*s = overlaySurface{w: w, h: h, memDC: memDC, bmp: bmp, oldBmp: old,
			bits: unsafe.Slice((*byte)(bits), w*h*4)}
		face, _ := syscall.UTF16PtrFromString("Segoe UI")
		s.font, _, _ = procCreateFontW.Call(^uintptr(15), 0, 0, 0, 500, 0, 0, 0, 0, 0, 0, 0, 0,
			uintptr(unsafe.Pointer(face)))
	}
	for i := range s.bits {
		s.bits[i] = 0
	}
	paintBorderGlow(s, now)
	paintAgentCursor(s, int(agentOverlay.cursorX.Load()), int(agentOverlay.cursorY.Load()))
	paintAgentLabel(s)

	screenDC, _, _ := procGetDC.Call(0)
	if screenDC == 0 {
		return
	}
	defer procReleaseDC.Call(0, screenDC)
	dst := pointStruct{0, 0}
	size := sizeStruct{int32(w), int32(h)}
	src := pointStruct{0, 0}
	blend := blendFunction{op: 0, flags: 0, alpha: 255, format: 1} // AC_SRC_OVER, AC_SRC_ALPHA
	procUpdateLayeredWindow.Call(hwnd, screenDC, uintptr(unsafe.Pointer(&dst)),
		uintptr(unsafe.Pointer(&size)), s.memDC, uintptr(unsafe.Pointer(&src)),
		0, uintptr(unsafe.Pointer(&blend)), 2) // ULW_ALPHA
	const swShowNoActivate = 4
	procShowWindowAsync.Call(hwnd, swShowNoActivate)
	// HWND_TOPMOST, SWP_NOSIZE|SWP_NOMOVE|SWP_NOACTIVATE
	procSetWindowPos.Call(hwnd, ^uintptr(0), 0, 0, 0, 0, 0x0001|0x0002|0x0010)
}

// putPixel writes one premultiplied BGRA pixel.
func (s *overlaySurface) putPixel(x, y int, r, g, b, a uint8) {
	if x < 0 || y < 0 || x >= s.w || y >= s.h || a == 0 {
		return
	}
	i := (y*s.w + x) * 4
	af := float64(a) / 255
	s.bits[i] = uint8(float64(b) * af)
	s.bits[i+1] = uint8(float64(g) * af)
	s.bits[i+2] = uint8(float64(r) * af)
	s.bits[i+3] = a
}

func paintBorderGlow(s *overlaySurface, nowMs int64) {
	w, h := s.w, s.h
	perimeter := float64(2 * (w + h))
	head := math.Mod(float64(nowMs)/9000.0, 1.0) * perimeter // one lap / 9s
	span := perimeter * 0.60
	paint := func(x, y int, dist, along float64) {
		a := glowAlpha(dist)
		if a == 0 {
			return
		}
		// Travelling highlight: distance behind the head, seamless modulo.
		c := math.Mod(head-along, perimeter) / span
		hl := 0.0
		if c > 0 && c < 1 {
			hl = math.Sin(math.Pi * math.Min(1, c*1.4))
		}
		// Shade Win Focus #1565C0 -> highlight #64B5F6.
		r := uint8(0x15 + hl*(0x64-0x15))
		g := uint8(0x65 + hl*(0xB5-0x65))
		b := uint8(0xC0 + hl*(0xF6-0xC0))
		alpha := float64(a) * (0.75 + 0.25*hl)
		if alpha > 255 {
			alpha = 255
		}
		s.putPixel(x, y, r, g, b, uint8(alpha))
	}
	band := overlayBandPx
	if band > h/2 {
		band = h / 2
	}
	for y := 0; y < band; y++ {
		for x := 0; x < w; x++ {
			paint(x, y, float64(y), float64(x))             // top, left->right
			paint(x, h-1-y, float64(y), float64(w+h+(w-x))) // bottom, right->left
		}
	}
	for x := 0; x < band; x++ {
		for y := band; y < h-band; y++ {
			paint(x, y, float64(x), float64(2*w+h+(h-y))) // left, bottom->top
			paint(w-1-x, y, float64(x), float64(w+y))     // right, top->bottom
		}
	}
}

func paintAgentCursor(s *overlaySurface, cx, cy int) {
	// Soft glow disc under the tip.
	for dy := -20; dy <= 20; dy++ {
		for dx := -20; dx <= 20; dx++ {
			d := math.Hypot(float64(dx), float64(dy))
			if d < 20 {
				a := uint8(90 * (1 - d/20))
				s.putPixel(cx+dx, cy+dy, 0x64, 0xB5, 0xF6, a)
			}
		}
	}
	for y := 0; y < 30; y++ {
		for x := 0; x < 28; x++ {
			if pointInPolygon(float64(x)+0.5, float64(y)+0.5, agentCursorPolygon) {
				s.putPixel(cx+x, cy+y, 0xEA, 0xF3, 0xFF, 240)
			}
		}
	}
}

func paintAgentLabel(s *overlaySurface) {
	const lw, lh = 196, 34
	x0 := (s.w - lw) / 2
	y0 := s.h - lh - 28
	if y0 < 0 {
		return
	}
	for y := 0; y < lh; y++ {
		for x := 0; x < lw; x++ {
			// Rounded pill: skip corners outside the radius.
			r := float64(lh) / 2
			dx := math.Max(math.Abs(float64(x)-r), math.Abs(float64(x)-(float64(lw)-r)))
			_ = dx
			cx := math.Min(math.Max(float64(x), r), float64(lw)-r)
			if math.Hypot(float64(x)-cx, float64(y)-r) > r {
				continue
			}
			s.putPixel(x0+x, y0+y, 0x1E, 0x1E, 0x1E, 235)
		}
	}
	for dy := -4; dy <= 4; dy++ {
		for dx := -4; dx <= 4; dx++ {
			if math.Hypot(float64(dx), float64(dy)) <= 4 {
				s.putPixel(x0+20+dx, y0+lh/2+dy, 0x64, 0xB5, 0xF6, 255)
			}
		}
	}
	if s.font != 0 {
		old, _, _ := procSelectObject.Call(s.memDC, s.font)
		procSetBkMode.Call(s.memDC, 1) // TRANSPARENT
		procSetTextColor.Call(s.memDC, 0x00E0E0E0)
		text, _ := syscall.UTF16FromString("Agent controlling")
		procTextOutW.Call(s.memDC, uintptr(x0+34), uintptr(y0+8),
			uintptr(unsafe.Pointer(&text[0])), uintptr(len(text)-1))
		procSelectObject.Call(s.memDC, old)
	}
}
