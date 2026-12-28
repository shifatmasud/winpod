package main

import "testing"

func TestGlowAlphaCoreAndFalloff(t *testing.T) {
	if glowAlpha(0) != 235 || glowAlpha(1.9) != 235 {
		t.Fatal("core line must be bright")
	}
	prev := glowAlpha(2)
	for d := 4.0; d < 80; d += 4 {
		a := glowAlpha(d)
		if a > prev {
			t.Fatalf("halo must fall off inward: d=%v alpha %d > %d", d, a, prev)
		}
		prev = a
	}
	if glowAlpha(200) != 0 {
		t.Fatal("halo must end, no hard band")
	}
}

func TestAgentCursorPolygon(t *testing.T) {
	if !pointInPolygon(10, 10, agentCursorPolygon) {
		t.Fatal("point inside arrow must hit")
	}
	if pointInPolygon(60, 60, agentCursorPolygon) {
		t.Fatal("point outside arrow must miss")
	}
	if agentCursorPolygon[0] != [2]float64{0, 0} {
		t.Fatal("cursor tip must be the origin")
	}
}
