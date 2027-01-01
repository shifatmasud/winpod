package main

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestClassifyTransport(t *testing.T) {
	peers := map[string]peerPath{
		"100.64.0.2": {curAddr: "192.168.1.5:41641"},
		"100.64.0.3": {relay: "sin"},
		"100.64.0.4": {relay: "203.0.113.9:40000:7"},
	}
	cases := []struct {
		remote string
		via    transportVia
		want   transportVia
		kind   string
	}{
		{"192.168.1.20:5000", "", viaLAN, "direct"},
		{"10.0.0.5:5000", "", viaLAN, "direct"},
		{"172.16.0.5:5000", "", viaLAN, "direct"},
		{"169.254.1.5:5000", "", viaLAN, "direct"},
		{"100.64.0.2:5000", "", viaTailnet, "direct"},
		{"100.64.0.3:5000", "", viaDERP, "relay"},
		{"100.64.0.4:5000", "", viaDERP, "relay"},
		{"100.64.0.9:5000", "", viaTailnet, "direct"}, // no peer truth yet
		{"[fd7a:115c:a1e0::1]:5000", "", viaTailnet, "direct"},
		{"203.0.113.7:5000", "", viaFunnel, "relay"},
		{"127.0.0.1:5000", "", viaLoopback, "direct"},
		{"203.0.113.7:5000", viaLAN, viaLAN, "direct"}, // LAN listener wins
		{"garbage", "", viaUnknown, "unknown"},
	}
	for _, tc := range cases {
		got := classifyTransport(tc.remote, tc.via, peers)
		if got != tc.want || got.kind() != tc.kind {
			t.Errorf("classify(%q,%q) = %s/%s, want %s/%s",
				tc.remote, tc.via, got, got.kind(), tc.want, tc.kind)
		}
	}
}

func TestLANHandlerRestrictsOAuth(t *testing.T) {
	app := newTestOnlyApp(t)
	handler := app.lanHandler()
	for _, tc := range []struct {
		method, path string
		want         int
	}{
		{"POST", "/oauth/token", http.StatusNotFound},
		{"POST", "/oauth/register", http.StatusNotFound},
		{"GET", "/oauth/authorize", http.StatusNotFound},
		{"GET", "/oauth/device", http.StatusNotFound},
		{"GET", "/health", http.StatusOK},
		{"POST", "/mcp", http.StatusUnauthorized},
		{"GET", "/podlink/channel", http.StatusUnauthorized},
	} {
		req := httptest.NewRequest(tc.method, tc.path, strings.NewReader("{}"))
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != tc.want {
			t.Errorf("LAN %s %s = %d, want %d", tc.method, tc.path, rec.Code, tc.want)
		}
	}
}

func TestTransportStatusEndpoints(t *testing.T) {
	app := newTestOnlyApp(t)
	app.publicBase = "https://winpod.example.ts.net"
	app.transport().setLAN([]string{"192.168.1.10:47615"}, false)
	app.transport().connOpened(viaLAN)
	app.transport().recordRTT(viaLAN, 3*time.Millisecond)
	st := app.transportStatus()
	if st["kind"] != "direct" || st["via"] != "lan" {
		t.Errorf("status kind/via = %v/%v, want direct/lan", st["kind"], st["via"])
	}
	if st["rtt_ms"] != float64(3) {
		t.Errorf("rtt_ms = %v, want 3", st["rtt_ms"])
	}
	endpoints, _ := st["direct_endpoints"].([]string)
	if len(endpoints) != 2 || endpoints[0] != "http://192.168.1.10:47615" ||
		endpoints[1] != "https://winpod.example.ts.net" {
		t.Errorf("direct_endpoints = %v, want LAN first then tailnet", endpoints)
	}
	if st["mode"] != "public_funnel" {
		t.Errorf("mode = %v, want public_funnel", st["mode"])
	}
	if rule, _ := st["port_rule"].(string); rule == "" {
		t.Errorf("port_rule missing: %v", st["port_rule"])
	}
	if st["relay_endpoint"] != "https://winpod.example.ts.net" {
		t.Errorf("relay_endpoint = %v", st["relay_endpoint"])
	}
}

func TestChannelPersistentPingRTT(t *testing.T) {
	old := channelKeepalive
	channelKeepalive = 20 * time.Millisecond
	defer func() { channelKeepalive = old }()

	app := newTestOnlyApp(t)
	app.state.Tokens[tokenHash("secret-token")] = TokenRecord{ClientID: "c1", Scope: scopeFull}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := newTransportServer(app)
	go func() { _ = srv.Serve(&transportListener{Listener: ln, app: app}) }()
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	url := "ws://" + ln.Addr().String() + "/podlink/channel"

	// Unauthenticated channels are refused.
	if _, _, err := websocket.Dial(ctx, url, nil); err == nil {
		t.Fatal("unauthenticated channel dial succeeded")
	}

	ws, _, err := websocket.Dial(ctx, url, &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": {"Bearer secret-token"}},
	})
	if err != nil {
		t.Fatalf("dial channel: %v", err)
	}
	defer ws.CloseNow()

	readMsg := func() map[string]any {
		t.Helper()
		_, raw, err := ws.Read(ctx)
		if err != nil {
			t.Fatalf("read channel: %v", err)
		}
		var m map[string]any
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	hello := readMsg()
	if hello["type"] != "hello" || hello["kind"] != "direct" || hello["via"] != "loopback" {
		t.Fatalf("hello = %v, want direct/loopback", hello)
	}
	if err := ws.Write(ctx, websocket.MessageText,
		[]byte(`{"type":"ping","id":7}`)); err != nil {
		t.Fatal(err)
	}
	// Pong and server rtt pushes interleave; collect both.
	sawPong, sawRTT := false, false
	for i := 0; i < 10 && !(sawPong && sawRTT); i++ {
		m := readMsg()
		switch m["type"] {
		case "pong":
			sawPong = m["id"] == float64(7)
		case "rtt":
			sawRTT = m["kind"] == "direct"
		}
	}
	if !sawPong || !sawRTT {
		t.Fatalf("sawPong=%v sawRTT=%v, want both", sawPong, sawRTT)
	}
	st := app.transportStatus()
	if st["persistent_channels"] != 1 {
		t.Errorf("persistent_channels = %v, want 1", st["persistent_channels"])
	}
	if _, ok := st["rtt_ms"]; !ok {
		t.Errorf("transport status missing measured rtt_ms: %v", st)
	}
}

func BenchmarkClassifyTransport(b *testing.B) {
	peers := map[string]peerPath{"100.64.0.3": {relay: "sin"}}
	for i := 0; i < b.N; i++ {
		_ = classifyTransport("100.64.0.3:5000", "", peers)
	}
}
