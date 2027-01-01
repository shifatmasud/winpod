package main

import (
	"context"
	"fmt"
	"testing"
	"time"
)

// PodLink local-latency benchmarks: pure diff/flatten compute, the
// 10-step local script against the fake desktop/UIA tree, and the
// screencast ack->next-frame pipeline. Real UIA walks and GDI capture
// on Windows add device cost on top; these pin the pod-side overhead.

func benchTree(n int, changed string) *uiRawNode {
	kids := make([]uiRawNode, 0, n)
	for i := 0; i < n; i++ {
		name := fmt.Sprintf("Item %d", i)
		if changed != "" && i == n/2 {
			name = changed
		}
		kids = append(kids, rawNode(name, fmt.Sprintf("item%d", i),
			50007, [4]int{0, i * 10, 200, i*10 + 8}))
	}
	kids = append(kids,
		rawNode("Search", "searchBox", 50004, [4]int{10, 10, 210, 40}),
		rawNode("Go", "goBtn", 50000, [4]int{220, 10, 280, 40}),
		rawNode("3 results", "resultText", 50020, [4]int{10, 60, 300, 90}))
	root := rawNode("Finder", "", 50032, [4]int{0, 0, 800, 600}, kids...)
	return &root
}

func BenchmarkPodLinkFlatten500Nodes(b *testing.B) {
	root := benchTree(497, "")
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		flattenPodSnapshot("t", "Finder", "finder.exe", root)
	}
}

func BenchmarkPodLinkObserveDiff500Nodes(b *testing.B) {
	a := flattenPodSnapshot("t", "Finder", "finder.exe", benchTree(497, ""))
	c := flattenPodSnapshot("t", "Finder", "finder.exe", benchTree(497, "Item changed"))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		plane := newPodStatePlane()
		plane.observe(a, nil)
		one := int64(1)
		plane.observe(c, &one)
	}
}

// BenchmarkPodLinkRun10Steps: tap/type/wait/read/tap/scroll/tap/type/
// wait/read in one pc_run against fakes (zero device cost). Counts the
// UIA tree walks the script pays for; see fakeUIOps.calls in tests.
func BenchmarkPodLinkRun10Steps(b *testing.B) {
	steps := []any{
		map[string]any{"intent": "tap", "target": map[string]any{"name": "Go"}},
		map[string]any{"intent": "type", "target": map[string]any{"name": "Search"}, "text": "query", "submit": true},
		map[string]any{"intent": "wait", "text": "results", "timeout_ms": float64(2000)},
		map[string]any{"intent": "read"},
		map[string]any{"intent": "tap", "target": map[string]any{"name": "Go"}},
		map[string]any{"intent": "scroll", "direction": "down"},
		map[string]any{"intent": "tap", "target": map[string]any{"name": "Go"}},
		map[string]any{"intent": "type", "target": map[string]any{"name": "Search"}, "text": "more", "submit": true},
		map[string]any{"intent": "wait", "text": "results", "timeout_ms": float64(2000)},
		map[string]any{"intent": "read"},
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		app, _ := podlinkTestApp(&testing.T{}, benchTree(50, ""))
		b.StartTimer()
		raw, _, err := app.backendRun(context.Background(),
			map[string]any{"steps": steps}, rpcCaller{})
		if err != nil || len(raw) == 0 {
			b.Fatalf("run: %v", err)
		}
	}
}

// BenchmarkPodLinkScreencastCaptureOnce: queue/ack bookkeeping with a
// zero-cost capture; device JPEG capture is the real cost on Windows.
func BenchmarkPodLinkScreencastCaptureOnce(b *testing.B) {
	capture := func() (map[string]any, error) {
		return map[string]any{"data": "jpeg"}, nil
	}
	s := newPodScreencast(capture, time.Second, time.Second)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		s.captureOnce()
		s.ack(int64(i + 1))
	}
}
