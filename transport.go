package main

// Direct persistent transport (docs/PODLINK.md "Transport").
//
// Funnel is the public rendezvous: right for discovery and pairing,
// wrong as the per-step data path (DERP-class relay, TCP-over-TCP).
// WinPod therefore serves the same authenticated handler three ways,
// in the order a client should try them:
//
//  1. LAN direct — plain HTTP on the PC's private IPv4 interfaces only
//     (never 0.0.0.0, never a public interface), authenticated routes
//     only: no OAuth, pairing or registration over the LAN listener.
//     WINPOD_LAN_DIRECT=0 turns it off; WINPOD_DIRECT_PORT moves it.
//  2. Tailnet direct — the tsnet listener already accepts tailnet
//     peers directly (ListenFunnel listens on both unless FunnelOnly);
//     a peer with a current direct endpoint (CurAddr) is direct, a
//     peer reached only through DERP/peer-relay is relay, and the
//     watchdog's status poll supplies that truth.
//  3. Funnel relay — public ingress, always available as fallback.
//
// Every accepted connection gets TCP keepalive + NoDelay, HTTP
// keep-alive stays on, and /podlink/channel is a persistent
// WebSocket a client holds open: server ping every keepalive
// interval, RTT measured from the pong, so pc_status can report
// direct|relay + RTT instead of slow being a mystery.

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
)

const (
	// defaultDirectPort is the LAN-direct listener port.
	defaultDirectPort = 47615
	// transportKeepalive is the TCP keepalive period and the
	// persistent-channel ping cadence (report band: 15-25s).
	transportKeepalive = 20 * time.Second
	// channelPingTimeout bounds one ping/pong round trip; a channel
	// that cannot pong inside it is dead and is closed.
	channelPingTimeout = 10 * time.Second
)

// transportVia names how a connection reached WinPod.
type transportVia string

const (
	viaLAN      transportVia = "lan"
	viaTailnet  transportVia = "tailnet"
	viaDERP     transportVia = "derp"
	viaFunnel   transportVia = "funnel"
	viaLoopback transportVia = "loopback"
	viaUnknown  transportVia = "unknown"
)

// kind is the direct|relay verdict status reports.
func (v transportVia) kind() string {
	switch v {
	case viaLAN, viaTailnet, viaLoopback:
		return "direct"
	case viaDERP, viaFunnel:
		return "relay"
	}
	return "unknown"
}

// peerPath is what the Tailscale status poll knows about one peer:
// a current direct endpoint, or only a relay.
type peerPath struct {
	curAddr string // direct endpoint ip:port, "" when relayed
	relay   string // DERP region or peer-relay address
}

// tailscaleRanges are the tailnet address ranges (CGNAT + the
// Tailscale IPv6 ULA prefix).
var (
	tailnetV4 = netip.MustParsePrefix("100.64.0.0/10")
	tailnetV6 = netip.MustParsePrefix("fd7a:115c:a1e0::/48")
)

// classifyTransport decides direct|relay for one remote address.
// listenerVia is the listener the connection arrived on when known
// ("lan" is always direct; the tsnet listener carries both tailnet
// and Funnel, so it passes "" and the address + peer path decide).
// peers may be nil (no status poll yet): a tailnet address then
// counts as tailnet, with the DERP refinement arriving once the
// watchdog has polled.
func classifyTransport(remoteAddr string, listenerVia transportVia, peers map[string]peerPath) transportVia {
	if listenerVia == viaLAN {
		return viaLAN
	}
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		host = remoteAddr
	}
	ip, err := netip.ParseAddr(strings.Trim(host, "[]"))
	if err != nil {
		return viaUnknown
	}
	ip = ip.Unmap()
	switch {
	case ip.IsLoopback():
		return viaLoopback
	case tailnetV4.Contains(ip) || tailnetV6.Contains(ip):
		if p, ok := peers[ip.String()]; ok && p.curAddr == "" && p.relay != "" {
			return viaDERP
		}
		return viaTailnet
	case ip.IsPrivate() || ip.IsLinkLocalUnicast():
		return viaLAN
	default:
		// A public source address can only have arrived through
		// Funnel ingress: nothing else faces the internet.
		return viaFunnel
	}
}

// transportState is per-App connection truth for pc_status.
type transportState struct {
	mu          sync.Mutex
	active      map[transportVia]int
	total       int64
	lastVia     transportVia
	lastAt      time.Time
	rttMs       float64
	rttVia      transportVia
	rttAt       time.Time
	channels    int
	peers       map[string]peerPath
	lanAddrs    []string // bound LAN listener addresses ip:port
	lanDisabled bool
}

func newTransportState() *transportState {
	return &transportState{active: map[transportVia]int{}}
}

func (a *App) transport() *transportState {
	a.transportMu.Lock()
	defer a.transportMu.Unlock()
	if a.transportState == nil {
		a.transportState = newTransportState()
	}
	return a.transportState
}

func (t *transportState) setPeers(peers map[string]peerPath) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.peers = peers
}

func (t *transportState) peerSnapshot() map[string]peerPath {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.peers
}

func (t *transportState) connOpened(via transportVia) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.active[via]++
	t.total++
	t.lastVia = via
	t.lastAt = time.Now()
}

func (t *transportState) connClosed(via transportVia) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.active[via] > 0 {
		t.active[via]--
	}
}

func (t *transportState) channelOpened() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.channels++
}

func (t *transportState) channelClosed() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.channels > 0 {
		t.channels--
	}
}

func (t *transportState) recordRTT(via transportVia, rtt time.Duration) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.rttMs = float64(rtt.Microseconds()) / 1000
	t.rttVia = via
	t.rttAt = time.Now()
	t.lastVia = via
	t.lastAt = t.rttAt
}

func (t *transportState) setLAN(addrs []string, disabled bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.lanAddrs = addrs
	t.lanDisabled = disabled
}

// directEndpoints lists the URLs a paired client should try before
// the Funnel relay: LAN first, then the tailnet name (the same
// hostname serves tailnet-direct and Funnel; a tailnet client
// resolves it inside the tailnet and never touches the relay).
func (a *App) directEndpoints() []string {
	t := a.transport()
	t.mu.Lock()
	lan := append([]string(nil), t.lanAddrs...)
	t.mu.Unlock()
	out := make([]string, 0, len(lan)+1)
	for _, addr := range lan {
		out = append(out, "http://"+addr)
	}
	if a.publicBase != "" {
		out = append(out, a.publicBase)
	}
	return out
}

// status is the pc_status transport block: direct|relay + RTT +
// endpoints, metadata only (no screen text, no peer list).
func (a *App) transportStatus() map[string]any {
	endpoints := a.directEndpoints()
	t := a.transport()
	t.mu.Lock()
	active := map[string]int{}
	activeTotal := 0
	for via, n := range t.active {
		if n > 0 {
			active[string(via)] = n
			activeTotal += n
		}
	}
	m := map[string]any{
		"mode":                a.networkMode(),
		"port_rule":           a.portRule(),
		"kind":                "none",
		"active_connections":  activeTotal,
		"persistent_channels": t.channels,
		"keepalive_ms":        transportKeepalive.Milliseconds(),
		"direct_endpoints":    endpoints,
		"lan_direct":          !t.lanDisabled,
	}
	if len(active) > 0 {
		m["active_by_via"] = active
	}
	if t.lastVia != "" {
		m["kind"] = t.lastVia.kind()
		m["via"] = string(t.lastVia)
		m["last_connection_at_ms"] = t.lastAt.UnixMilli()
	}
	if !t.rttAt.IsZero() {
		m["rtt_ms"] = t.rttMs
		m["rtt_via"] = string(t.rttVia)
		m["rtt_at_ms"] = t.rttAt.UnixMilli()
	}
	if a.publicBase != "" {
		m["relay_endpoint"] = a.publicBase
	}
	t.mu.Unlock()
	return m
}

// transportListener wraps a listener so every accepted connection is
// classified, counted, and given TCP keepalive + NoDelay. The
// classification is also stored on the connection for the channel
// handler (via ConnContext in newTransportServer).
type transportListener struct {
	net.Listener
	app         *App
	listenerVia transportVia
}

func (l *transportListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	if tcp, ok := c.(*net.TCPConn); ok {
		_ = tcp.SetKeepAlive(true)
		_ = tcp.SetKeepAlivePeriod(transportKeepalive)
		_ = tcp.SetNoDelay(true)
	}
	via := classifyTransport(c.RemoteAddr().String(), l.listenerVia,
		l.app.transport().peerSnapshot())
	t := l.app.transport()
	t.connOpened(via)
	return &transportConn{Conn: c, via: via, state: t}, nil
}

type transportConn struct {
	net.Conn
	via   transportVia
	state *transportState
	once  sync.Once
}

func (c *transportConn) Close() error {
	err := c.Conn.Close()
	c.once.Do(func() { c.state.connClosed(c.via) })
	return err
}

// Unwrap lets http.ResponseController reach the real connection
// (deadlines, hijack for the WebSocket upgrade).
func (c *transportConn) Unwrap() net.Conn { return c.Conn }

type transportViaKey struct{}

// newTransportServer is newPublicServer plus the connection
// classification in the request context.
func newTransportServer(app *App) *http.Server {
	srv := newPublicServer(app)
	srv.ConnContext = func(ctx context.Context, c net.Conn) context.Context {
		if tc, ok := c.(*transportConn); ok {
			return context.WithValue(ctx, transportViaKey{}, tc.via)
		}
		return ctx
	}
	return srv
}

func requestVia(r *http.Request, app *App) transportVia {
	if via, ok := r.Context().Value(transportViaKey{}).(transportVia); ok && via != "" {
		return via
	}
	return classifyTransport(r.RemoteAddr, "", app.transport().peerSnapshot())
}

// lanDirectConfig reads the LAN-direct env switches.
func lanDirectConfig() (port int, disabled bool) {
	port = defaultDirectPort
	if raw := strings.TrimSpace(os.Getenv("WINPOD_DIRECT_PORT")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 && n < 65536 {
			port = n
		}
	}
	disabled = os.Getenv("WINPOD_LAN_DIRECT") == "0"
	return port, disabled
}

// lanListenAddrs returns the private/link-local IPv4 addresses to
// bind, one per interface address. Binding each LAN address
// explicitly (instead of 0.0.0.0) is what keeps the plain-HTTP
// listener off any public interface the PC might have.
func lanListenAddrs(port int) []string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			var ip net.IP
			switch v := addr.(type) {
			case *net.IPNet:
				ip = v.IP
			case *net.IPAddr:
				ip = v.IP
			}
			parsed, ok := netip.AddrFromSlice(ip)
			parsed = parsed.Unmap()
			if !ok || !parsed.Is4() || tailnetV4.Contains(parsed) {
				continue
			}
			if !parsed.IsPrivate() && !parsed.IsLinkLocalUnicast() {
				continue
			}
			s := net.JoinHostPort(parsed.String(), strconv.Itoa(port))
			if !seen[s] {
				seen[s] = true
				out = append(out, s)
			}
		}
	}
	sort.Strings(out)
	return out
}

// lanHandler is the restricted handler for the LAN listener:
// authenticated data-plane routes only. Pairing, OAuth and dynamic
// registration stay on the TLS listeners, so nothing that mints or
// elevates credentials ever crosses plain HTTP.
func (a *App) lanHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/", "/health", "/mcp", "/files", "/podlink/channel",
			"/.well-known/oauth-protected-resource",
			"/.well-known/oauth-protected-resource/mcp",
			"/.well-known/oauth-authorization-server",
			"/.well-known/openid-configuration":
			a.ServeHTTP(w, r)
		default:
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found", "path": r.URL.Path})
		}
	})
}

// startLANDirect binds the LAN listeners and serves them in the
// background. Failures (firewall, port taken) are reported and
// skipped: LAN direct is an accelerator, never a startup blocker —
// tailnet and Funnel keep serving either way.
func (a *App) startLANDirect() {
	port, disabled := lanDirectConfig()
	if disabled {
		a.transport().setLAN(nil, true)
		emit("LAN direct disabled (WINPOD_LAN_DIRECT=0); tailnet/Funnel only.")
		return
	}
	var bound []string
	for _, addr := range lanListenAddrs(port) {
		ln, err := net.Listen("tcp", addr)
		if err != nil {
			emit("LAN direct could not bind %s (%v); continuing without it.", addr, err)
			continue
		}
		bound = append(bound, addr)
		srv := newTransportServer(a)
		srv.Handler = a.lanHandler()
		wrapped := &transportListener{
			Listener:    limitListener(ln, maxPublicConns),
			app:         a,
			listenerVia: viaLAN,
		}
		go func() { _ = srv.Serve(wrapped) }()
	}
	a.transport().setLAN(bound, false)
	if len(bound) > 0 {
		emit("LAN direct listening on %s (authenticated routes only; WINPOD_LAN_DIRECT=0 disables).",
			strings.Join(bound, ", "))
	}
}

// ---- Persistent channel -------------------------------------------------

// channelKeepalive is a variable only so tests can shrink it.
var channelKeepalive = transportKeepalive

type channelMessage struct {
	Type string `json:"type"`
	ID   any    `json:"id,omitempty"`
}

// handleChannel serves GET /podlink/channel: one persistent
// WebSocket a paired client holds open instead of paying a new
// connection (and, over Funnel, a relay round trip) per step. The
// server pings on the keepalive cadence and records the pong RTT;
// the client may send {"type":"ping","id":...} (answered with
// "pong") and {"type":"status"} (answered with the transport
// block). It carries no screen data and no input: the MCP tools
// stay the control plane, this is the warm pipe + truthful RTT.
func (a *App) handleChannel(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.authenticateBearer(r); !ok {
		setCORS(w)
		w.Header().Set("WWW-Authenticate",
			fmt.Sprintf(`Bearer resource_metadata="%s/.well-known/oauth-protected-resource"`, a.baseURL(r)))
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthorized"})
		return
	}
	if a.isPaused() {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "paused"})
		return
	}
	via := requestVia(r, a)
	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		// Bearer-authenticated API channel, not a browser cookie
		// surface; origin checks would only break native clients.
		InsecureSkipVerify: true,
	})
	if err != nil {
		return
	}
	t := a.transport()
	t.channelOpened()
	defer t.channelClosed()
	defer ws.CloseNow()

	ctx := r.Context()
	hello := map[string]any{
		"type": "hello", "podlink": 1, "plane": "transport",
		"kind": via.kind(), "via": string(via),
		"keepalive_ms": channelKeepalive.Milliseconds(),
		"transport":    a.transportStatus(),
	}
	if err := writeChannelJSON(ctx, ws, hello); err != nil {
		return
	}

	// Reader: client pings/status. Any read error ends the channel.
	readErr := make(chan error, 1)
	go func() {
		for {
			_, raw, err := ws.Read(ctx)
			if err != nil {
				readErr <- err
				return
			}
			var msg channelMessage
			if json.Unmarshal(raw, &msg) != nil {
				continue
			}
			switch msg.Type {
			case "ping":
				_ = writeChannelJSON(ctx, ws, map[string]any{
					"type": "pong", "id": msg.ID, "at_ms": time.Now().UnixMilli(),
					"kind": via.kind(), "via": string(via),
				})
			case "status":
				_ = writeChannelJSON(ctx, ws, map[string]any{
					"type": "status", "id": msg.ID, "transport": a.transportStatus(),
				})
			}
		}
	}()

	ticker := time.NewTicker(channelKeepalive)
	defer ticker.Stop()
	for {
		select {
		case <-readErr:
			return
		case <-ctx.Done():
			return
		case <-ticker.C:
			pingCtx, cancel := context.WithTimeout(ctx, channelPingTimeout)
			started := time.Now()
			err := ws.Ping(pingCtx)
			cancel()
			if err != nil {
				return
			}
			rtt := time.Since(started)
			t.recordRTT(via, rtt)
			// Best-effort: a client that only holds the socket for
			// warmth may ignore these.
			_ = writeChannelJSON(ctx, ws, map[string]any{
				"type": "rtt", "kind": via.kind(), "via": string(via),
				"rtt_ms": float64(rtt.Microseconds()) / 1000,
			})
		}
	}
}

func writeChannelJSON(ctx context.Context, ws *websocket.Conn, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	writeCtx, cancel := context.WithTimeout(ctx, channelPingTimeout)
	defer cancel()
	return ws.Write(writeCtx, websocket.MessageText, raw)
}

// networkMode names the current network mode in the words agents see in
// Settings, so no client has to guess it from ports or URLs.
func (a *App) networkMode() string {
	if a.mode == modeTailnet {
		return "tailnet_only"
	}
	return "public_funnel"
}

// portRule states which routes exist in the current mode, plainly.
func (a *App) portRule() string {
	if a.mode == modeTailnet {
		return "Tailnet Only mode: direct on port 443 only, plus LAN direct when enabled. No Funnel/cloud route. Use transport.direct_endpoints exactly; never invent a port."
	}
	return "Public Funnel mode: relay on port 443, direct tailnet on port 443 and LAN direct when enabled. Use transport.direct_endpoints exactly; never invent a port."
}
