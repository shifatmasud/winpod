package main

import "math"

// Pure geometry for the agent-presence overlay (screen border glow + agent
// cursor), shared by the Windows renderer and unit tests on every platform.
// Colours are the Shade Win Focus pill tokens: #1565C0 core, #64B5F6 highlight.

// glowAlpha is the border-glow alpha at distance d pixels inside the screen
// edge: a bright 2px core line, then an exponential halo falling off inward
// with no hard band edge.
func glowAlpha(d float64) uint8 {
	if d < 0 {
		return 0
	}
	if d < 2 {
		return 235
	}
	a := 150 * math.Exp(-(d-2)/11)
	if a < 1 {
		return 0
	}
	if a > 235 {
		a = 235
	}
	return uint8(a)
}

// pointInPolygon reports whether (x,y) is inside the polygon pts (ray cast).
func pointInPolygon(x, y float64, pts [][2]float64) bool {
	inside := false
	n := len(pts)
	for i, j := 0, n-1; i < n; j = i {
		i++
		xi, yi := pts[i-1][0], pts[i-1][1]
		xj, yj := pts[j][0], pts[j][1]
		if (yi > y) != (yj > y) && x < (xj-xi)*(y-yi)/(yj-yi)+xi {
			inside = !inside
		}
	}
	return inside
}

// agentCursorPolygon is the agent arrow, tip at the origin (the real cursor
// point), matching the DroidPod/BrowserPod pointer shape.
var agentCursorPolygon = [][2]float64{
	{0, 0}, {26, 10}, {15, 13}, {20, 26}, {16, 28}, {11, 16}, {4, 24},
}
