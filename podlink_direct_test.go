package main

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

// directFakeOps adds the semantic-invoke and UIA-event seams to the
// scripted tree fake, so tests prove which path a step took.
type directFakeOps struct {
	*fakeUIOps
	invokeMethod string
	invoked      bool
	invokeErr    error
	invokeCalls  []uiInvokeTarget
	events       chan struct{}
	subscribeErr error
}

func (f *directFakeOps) Invoke(hwnd uintptr, target uiInvokeTarget) (string, bool, error) {
	f.invokeCalls = append(f.invokeCalls, target)
	return f.invokeMethod, f.invoked, f.invokeErr
}

type fakeSubscription struct{ events chan struct{} }

func (s *fakeSubscription) Events() <-chan struct{} { return s.events }
func (s *fakeSubscription) Close()                  {}

func (f *directFakeOps) SubscribeUIEvents(hwnd uintptr) (uiEventSubscription, error) {
	if f.subscribeErr != nil {
		return nil, f.subscribeErr
	}
	return &fakeSubscription{events: f.events}, nil
}

func directTestApp(t *testing.T, ops *directFakeOps) (*App, *fakeDesktop) {
	t.Helper()
	app, fake := podlinkTestApp(t, ops.trees...)
	app.uiOps = ops
	return app, fake
}

func runSteps(t *testing.T, app *App, steps []any) map[string]any {
	t.Helper()
	raw, _, err := app.backendRun(context.Background(),
		map[string]any{"steps": steps}, rpcCaller{})
	if err != nil {
		t.Fatalf("backendRun: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func stepResult(t *testing.T, res map[string]any, i int) map[string]any {
	t.Helper()
	results, _ := res["results"].([]any)
	if i >= len(results) {
		t.Fatalf("results = %v, want step %d", res, i)
	}
	m, _ := results[i].(map[string]any)
	return m
}

// Semantic first: a tap with an InvokePattern never touches
// coordinate input (no cursor settle, no SendInput).
func TestPodLinkTapSemanticInvokeFirst(t *testing.T) {
	ops := &directFakeOps{
		fakeUIOps:    &fakeUIOps{trees: []*uiRawNode{searchTree("")}},
		invokeMethod: "invoke", invoked: true,
		events: make(chan struct{}, 1),
	}
	app, fake := directTestApp(t, ops)
	res := runSteps(t, app, []any{
		map[string]any{"intent": "tap", "target": map[string]any{"name": "Go"}},
	})
	if res["ok"] != true {
		t.Fatalf("run = %v", res)
	}
	if got := stepResult(t, res, 0)["via"]; got != "invoke" {
		t.Fatalf("via = %v, want invoke", got)
	}
	if len(ops.invokeCalls) != 1 || ops.invokeCalls[0].AutomationID != "goBtn" {
		t.Fatalf("invoke calls = %+v, want one goBtn", ops.invokeCalls)
	}
	for _, c := range fake.calls {
		if c == "click" {
			t.Fatal("coordinate click delivered despite semantic invoke")
		}
	}
}

// No pattern available: coordinate fallback, named in the result.
func TestPodLinkTapCoordinateFallback(t *testing.T) {
	ops := &directFakeOps{
		fakeUIOps: &fakeUIOps{trees: []*uiRawNode{searchTree("")}},
		invoked:   false,
		events:    make(chan struct{}, 1),
	}
	app, fake := directTestApp(t, ops)
	res := runSteps(t, app, []any{
		map[string]any{"intent": "tap", "target": map[string]any{"name": "Go"}},
	})
	if got := stepResult(t, res, 0)["via"]; got != "coordinates" {
		t.Fatalf("via = %v, want coordinates", got)
	}
	clicks := 0
	for _, c := range fake.calls {
		if c == "click" {
			clicks++
		}
	}
	if clicks != 1 {
		t.Fatalf("coordinate clicks = %d, want 1", clicks)
	}
}

// A pattern call that fails is never blind-retried as a click.
func TestPodLinkTapInvokeFailureNotRetried(t *testing.T) {
	ops := &directFakeOps{
		fakeUIOps: &fakeUIOps{trees: []*uiRawNode{searchTree("")}},
		invokeErr: &backendError{Outcome: outcomeUnknown, Code: "invoke_failed", Msg: "boom"},
		events:    make(chan struct{}, 1),
	}
	app, fake := directTestApp(t, ops)
	res := runSteps(t, app, []any{
		map[string]any{"intent": "tap", "target": map[string]any{"name": "Go"}},
	})
	if res["ok"] != false || res["error_code"] != "invoke_failed" {
		t.Fatalf("run = %v, want invoke_failed", res)
	}
	for _, c := range fake.calls {
		if c == "click" {
			t.Fatal("coordinate click retried after invoke failure")
		}
	}
}

// Event-driven wait: one check, one UIA event, second check finds
// it — no polling cadence in between.
func TestPodLinkWaitEventDriven(t *testing.T) {
	ops := &directFakeOps{
		fakeUIOps: &fakeUIOps{trees: []*uiRawNode{searchTree(""), searchTree("3 results")}},
		events:    make(chan struct{}, 1),
	}
	app, _ := directTestApp(t, ops)
	go func() {
		time.Sleep(30 * time.Millisecond)
		ops.events <- struct{}{}
	}()
	started := time.Now()
	res := runSteps(t, app, []any{
		map[string]any{"intent": "wait", "text": "results", "timeout_ms": float64(5000)},
	})
	elapsed := time.Since(started)
	step := stepResult(t, res, 0)
	if step["wait"] != "event" || step["checks"] != float64(2) {
		t.Fatalf("wait step = %v, want event with 2 checks", step)
	}
	if elapsed > 900*time.Millisecond {
		t.Fatalf("event wait took %v; it slept instead of waking on the event", elapsed)
	}
	t.Logf("event wait woke and matched in %v with %v tree checks", elapsed, step["checks"])
}

// Without an event source the wait still works, on the named
// fallback recheck, and says so.
func TestPodLinkWaitFallbackNamed(t *testing.T) {
	app, _ := podlinkTestApp(t, searchTree(""), searchTree("3 results"), searchTree("3 results"))
	res := runSteps(t, app, []any{
		map[string]any{"intent": "wait", "text": "results", "timeout_ms": float64(5000)},
	})
	step := stepResult(t, res, 0)
	if step["wait"] != "fallback_poll" {
		t.Fatalf("wait step = %v, want fallback_poll named", step)
	}
}

// BenchmarkPodLinkRun10StepsSemantic: same 10-step flow as
// BenchmarkPodLinkRun10Steps but taps act through the semantic
// pattern seam and waits wake on the event seam (pre-fired), which
// is the Windows shape. Zero device cost; pins pod-side overhead.
func BenchmarkPodLinkRun10StepsSemantic(b *testing.B) {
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
		ops := &directFakeOps{
			fakeUIOps:    &fakeUIOps{trees: []*uiRawNode{benchTree(50, "")}},
			invokeMethod: "invoke", invoked: true,
			events: make(chan struct{}, 1),
		}
		app, _ := podlinkTestApp(&testing.T{}, benchTree(50, ""))
		app.uiOps = ops
		b.StartTimer()
		raw, _, err := app.backendRun(context.Background(),
			map[string]any{"steps": steps}, rpcCaller{})
		if err != nil || len(raw) == 0 {
			b.Fatalf("run: %v", err)
		}
	}
}
