package main

// `winpod bridge` is the stdio-to-Streamable-HTTP proxy from issue #1: it
// lets MCP clients that only know how to launch a local stdio server
// (Claude Desktop MCPB, Smithery, registry introspection) reach a WinPod
// agent running on another machine. Each line on stdin is POSTed to the
// remote /mcp endpoint with a bearer token; a 200's body goes back on
// stdout as one line, and a 202 (a notification or a notification-only
// batch) produces no output - the same framing serveStdio uses.
//
// Trust boundary: the bridge holds a bearer token, so whoever controls the
// launching client holds the token's scopes. The token is never printed.
// It comes from --token or WINPOD_TOKEN (standalone, no refresh possible),
// or from the pairing file written by `winpod pair`, which also carries
// the refresh token used to renew it.

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	// bridgeHTTPTimeout bounds one upstream request. The server puts no
	// write timeout on tool calls, and a large upload's body read alone
	// can take minutes over Funnel, so the bound is generous.
	bridgeHTTPTimeout = 10 * time.Minute
	// bridgeResponseCap mirrors the server's own request cap: nothing it
	// legitimately answers is larger than its largest accepted request.
	bridgeResponseCap = maxMCPBody + 1<<20
)

// clientCommand picks the client-side subcommands out of argv. Only the
// first argument is examined: these take arguments of their own, and a
// later word must never silently switch modes.
func clientCommand(args []string) (cmd string, rest []string) {
	if len(args) == 0 {
		return "", nil
	}
	switch name := strings.TrimLeft(args[0], "-"); name {
	case "pair", "bridge", "upload", "download":
		return name, args[1:]
	}
	return "", nil
}

func runClientCommand(cmd string, args []string) error {
	switch cmd {
	case "pair":
		return runPair(args, os.Stdout)
	case "bridge":
		return runBridge(args)
	case "upload":
		return runTransfer(args, true)
	case "download":
		return runTransfer(args, false)
	}
	return fmt.Errorf("unknown client command %q", cmd)
}

// bridgeClient is one upstream endpoint plus the credentials for it.
// paired is nil when the token came from --token or WINPOD_TOKEN: those
// carry no refresh token, so a 401 then stays a 401.
type bridgeClient struct {
	base string
	// relayBase is the paired Funnel/tailnet endpoint: token refresh
	// always goes there (the LAN listener serves no OAuth), and a
	// dead direct path falls back to it for the next call.
	relayBase string
	via       string // direct | relay, for logs
	mcpURL    string
	http      *http.Client
	mu        sync.Mutex
	token     string
	paired    *pairedServer
	pairPath  string
	now       func() time.Time
}

func runBridge(args []string) error {
	redirectOutputToStderr()
	fs := flag.NewFlagSet("bridge", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	urlFlag := fs.String("url", "", "WinPod endpoint (positional argument or WINPOD_ENDPOINT also work)")
	tokenFlag := fs.String("token", "", "bearer token; overrides the stored pairing (WINPOD_TOKEN also works)")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() > 1 {
		return fmt.Errorf("unexpected extra arguments: %s", strings.Join(fs.Args()[1:], " "))
	}
	if fs.NArg() == 1 && *urlFlag != "" {
		return errors.New("endpoint given both as --url and as an argument")
	}
	raw := *urlFlag
	if raw == "" && fs.NArg() > 0 {
		raw = fs.Arg(0)
	}
	if raw == "" {
		raw = os.Getenv("WINPOD_ENDPOINT")
	}
	c, err := newClientFromArgs(raw, *tokenFlag)
	if err != nil {
		return err
	}
	c.preferDirect(context.Background())
	log.Printf("[bridge] proxying stdio to %s (transport=%s)", c.mcpURL, c.via)
	return serveBridge(context.Background(), os.Stdin, os.Stdout, c)
}

// newClientFromArgs resolves the endpoint and credentials the client-side
// commands share: an explicit endpoint (arg/--url/WINPOD_ENDPOINT) or the
// sole stored pairing, and a token from --token/WINPOD_TOKEN or that
// pairing entry. A stored pairing also brings its refresh token; a stale
// access token is proactively refreshed (best effort).
func newClientFromArgs(raw, tokenFlag string) (*bridgeClient, error) {
	pairPath := pairingPath()
	st, err := loadPairingState(pairPath)
	if err != nil {
		return nil, err
	}
	var base string
	var paired *pairedServer
	if raw != "" {
		b, err := normalizeEndpoint(raw)
		if err != nil {
			return nil, err
		}
		base = b
		paired = st.Servers[base]
	} else {
		switch len(st.Servers) {
		case 0:
			return nil, errors.New(`no endpoint given and the pairing file is empty - run "winpod pair <endpoint>" first`)
		case 1:
			for b, p := range st.Servers {
				base, paired = b, p
			}
		default:
			var bases []string
			for b := range st.Servers {
				bases = append(bases, b)
			}
			sort.Strings(bases)
			return nil, fmt.Errorf("several endpoints are paired - give one explicitly: %s", strings.Join(bases, ", "))
		}
	}
	token := tokenFlag
	if token == "" {
		token = os.Getenv("WINPOD_TOKEN")
	}
	if token != "" {
		// An explicit token has no refresh token behind it; when it dies
		// the answer is a new --token, not a refresh.
		paired = nil
	} else if paired != nil {
		token = paired.AccessToken
	} else {
		return nil, fmt.Errorf("no token for %s - run \"winpod pair %s\" or pass --token / WINPOD_TOKEN", base, base)
	}
	c := &bridgeClient{
		base:      base,
		relayBase: base,
		via:       "relay",
		mcpURL:    base + "/mcp",
		// One persistent connection pool: TCP keepalive on the
		// 20s cadence, idle connections held for minutes, so a
		// step never pays a fresh TCP+TLS (or relay) handshake.
		http: &http.Client{
			Timeout: bridgeHTTPTimeout,
			Transport: &http.Transport{
				DialContext: (&net.Dialer{
					Timeout:   10 * time.Second,
					KeepAlive: transportKeepalive,
				}).DialContext,
				MaxIdleConnsPerHost:   4,
				IdleConnTimeout:       5 * time.Minute,
				TLSHandshakeTimeout:   10 * time.Second,
				ExpectContinueTimeout: time.Second,
			},
		},
		token:    token,
		paired:   paired,
		pairPath: pairPath,
		now:      time.Now,
	}
	if paired != nil && paired.RefreshToken != "" && time.Until(time.UnixMilli(paired.ExpiresAt)) < refreshAhead {
		if err := c.refresh(context.Background()); err != nil {
			// The token may still be accepted (clock skew), so a failed
			// proactive refresh is a warning rather than a refusal.
			log.Printf("[bridge] stored access token is stale and refreshing failed: %v", err)
		}
	}
	return c, nil
}

// serveBridge reads one JSON-RPC message or batch per line and writes one
// response frame per line, forwarding each frame upstream. Notifications
// (upstream 202) get no reply. The GET event stream is deliberately not
// opened: WinPod's /mcp never pushes anything but keep-alive pings on it.
func serveBridge(ctx context.Context, in io.Reader, out io.Writer, c *bridgeClient) error {
	reader := bufio.NewReaderSize(in, 64<<10)
	writer := bufio.NewWriter(out)
	for {
		line, err := reader.ReadBytes('\n')
		if trimmed := bytes.TrimSpace(line); len(trimmed) > 0 {
			resp, rerr := c.call(ctx, trimmed)
			var frame []byte
			if rerr != nil {
				log.Printf("[bridge] upstream call failed: %v", rerr)
				frame = bridgeErrorResponse(trimmed, rerr.Error())
			} else {
				frame = compactFrame(resp)
			}
			if len(frame) > 0 {
				if _, werr := writer.Write(append(frame, '\n')); werr != nil {
					return werr
				}
			}
			if ferr := writer.Flush(); ferr != nil {
				return ferr
			}
		}
		if err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}
	}
}

// call forwards one frame and returns the bytes to relay, or nil when the
// upstream had nothing to say (notifications). On a 401 it refreshes once
// when a refresh token is available, then retries once.
func (c *bridgeClient) call(ctx context.Context, msg []byte) ([]byte, error) {
	status, body, err := c.post(ctx, c.mcpURL, "application/json", msg)
	if err != nil {
		// A dead direct path falls back to the relay for the NEXT
		// call. This call is never blind-retried: it may have
		// delivered input before the connection died.
		if c.via == "direct" && c.relayBase != "" && c.relayBase != c.base {
			log.Printf("[bridge] direct path failed (%v); falling back to relay %s", err, c.relayBase)
			c.base, c.mcpURL, c.via = c.relayBase, c.relayBase+"/mcp", "relay"
		}
		return nil, fmt.Errorf("upstream request failed: %w", err)
	}
	switch {
	case status == http.StatusAccepted || status == http.StatusNoContent:
		return nil, nil
	case status == http.StatusOK:
		if !json.Valid(body) {
			return nil, errors.New("upstream returned a non-JSON body")
		}
		return body, nil
	case status == http.StatusUnauthorized:
		return nil, fmt.Errorf(`upstream rejected the token - pair again with "winpod pair %s"`, c.base)
	default:
		// A real JSON-RPC error travels verbatim even under an error
		// status (the server answers 400 + parse error for bad JSON).
		if isRPCFrame(body) {
			return body, nil
		}
		return nil, fmt.Errorf("upstream HTTP %d%s", status, serverMessage(body))
	}
}

// do sends one request built fresh for each attempt - the 401-refresh-
// retry rebuilds the request because a body reader cannot be rewound.
// The caller owns the response body.
func (c *bridgeClient) do(ctx context.Context, build func() (*http.Request, error)) (*http.Response, error) {
	send := func() (*http.Response, error) {
		req, err := build()
		if err != nil {
			return nil, err
		}
		if c.token != "" {
			req.Header.Set("Authorization", "Bearer "+c.token)
		}
		return c.http.Do(req)
	}
	resp, err := send()
	if err == nil && resp.StatusCode == http.StatusUnauthorized && c.paired != nil && c.paired.RefreshToken != "" {
		resp.Body.Close()
		if rerr := c.refresh(ctx); rerr == nil {
			resp, err = send()
		} else {
			log.Printf("[bridge] token rejected; refresh failed: %v", rerr)
		}
	}
	return resp, err
}

// post sends one JSON-RPC frame and returns the status and bounded body.
func (c *bridgeClient) post(ctx context.Context, endpoint, contentType string, msg []byte) (int, []byte, error) {
	resp, err := c.do(ctx, func() (*http.Request, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(msg))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", contentType)
		req.Header.Set("Accept", "application/json, text/event-stream")
		return req, nil
	})
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, bridgeResponseCap+1))
	if err != nil {
		return resp.StatusCode, nil, err
	}
	if int64(len(raw)) > bridgeResponseCap {
		return resp.StatusCode, nil, errors.New("upstream response exceeded the size cap")
	}
	return resp.StatusCode, raw, nil
}

// refresh trades the stored refresh token for a new token pair and
// persists it, so the next bridge start does not refresh again.
func (c *bridgeClient) refresh(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.paired == nil || c.paired.RefreshToken == "" {
		return errors.New("no refresh token stored")
	}
	status, m, err := pairPostForm(c.http, ctx, c.refreshBase()+"/oauth/token", url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {c.paired.RefreshToken},
		"client_id":     {c.paired.ClientID},
	})
	if err != nil {
		return fmt.Errorf("refresh request: %w", err)
	}
	if status != http.StatusOK {
		return fmt.Errorf("refresh: %s", oauthProblem(status, m))
	}
	access, _ := m["access_token"].(string)
	if access == "" {
		return errors.New("refresh: token endpoint answered 200 without an access_token")
	}
	c.paired.AccessToken = access
	if rt := stringField(m, "refresh_token"); rt != "" {
		c.paired.RefreshToken = rt
	}
	if s := stringField(m, "scope"); s != "" {
		c.paired.Scope = s
	}
	c.paired.ExpiresAt = c.now().Add(jsonSeconds(m["expires_in"], accessTokenTTL)).UnixMilli()
	c.token = access
	if err := upsertPairedServer(c.pairPath, c.base, c.paired); err != nil {
		log.Printf("[bridge] refreshed the token but could not save it: %v", err)
	}
	return nil
}

// refreshBase is where OAuth lives: always the paired relay/tailnet
// endpoint, never the plain-HTTP LAN listener.
func (c *bridgeClient) refreshBase() string {
	if c.relayBase != "" {
		return c.relayBase
	}
	return c.base
}

// preferDirect asks the paired endpoint for its direct endpoints
// (LAN first, then tailnet) and switches the data plane to the
// first one that answers an authenticated health probe inside a
// short budget. Any failure keeps the relay: direct is an
// accelerator, never a startup blocker.
func (c *bridgeClient) preferDirect(ctx context.Context) {
	if os.Getenv("WINPOD_DIRECT") == "0" {
		return
	}
	probeCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	endpoints := c.directEndpoints(probeCtx)
	for _, endpoint := range endpoints {
		if endpoint == c.base || endpoint == "" {
			continue
		}
		if c.probeHealth(probeCtx, endpoint) {
			c.base, c.mcpURL, c.via = endpoint, endpoint+"/mcp", "direct"
			return
		}
	}
}

// directEndpoints reads pc_status transport.direct_endpoints from
// the authenticated /health document.
func (c *bridgeClient) directEndpoints(ctx context.Context) []string {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.refreshBase()+"/health", nil)
	if err != nil {
		return nil
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil
	}
	var doc struct {
		PC struct {
			Transport struct {
				DirectEndpoints []string `json:"direct_endpoints"`
			} `json:"transport"`
		} `json:"pc"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&doc) != nil {
		return nil
	}
	return doc.PC.Transport.DirectEndpoints
}

// probeHealth answers whether endpoint serves WinPod for this token
// inside 800ms.
func (c *bridgeClient) probeHealth(ctx context.Context, endpoint string) bool {
	probeCtx, cancel := context.WithTimeout(ctx, 800*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(probeCtx, http.MethodGet, endpoint+"/health", nil)
	if err != nil {
		return false
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	return resp.StatusCode == http.StatusOK
}

// compactFrame renders a validated JSON response as one line. A nil or
// empty response produces nothing, matching the notification rule.
func compactFrame(resp []byte) []byte {
	if len(bytes.TrimSpace(resp)) == 0 {
		return nil
	}
	var buf bytes.Buffer
	if err := json.Compact(&buf, resp); err != nil {
		return nil
	}
	return buf.Bytes()
}

// isRPCFrame reports whether a body looks like a JSON-RPC message rather
// than, say, an OAuth error object or a proxy's HTML error page.
func isRPCFrame(b []byte) bool {
	t := bytes.TrimSpace(b)
	if len(t) == 0 {
		return false
	}
	if t[0] == '{' {
		var m map[string]any
		return json.Unmarshal(t, &m) == nil && m["jsonrpc"] == "2.0"
	}
	if t[0] == '[' {
		var arr []map[string]any
		return json.Unmarshal(t, &arr) == nil && len(arr) > 0 && arr[0]["jsonrpc"] == "2.0"
	}
	return false
}

// serverMessage extracts a human-readable reason from a non-RPC error
// body (the server answers {"error":..., "message":...}).
func serverMessage(body []byte) string {
	var m map[string]any
	if json.Unmarshal(body, &m) != nil {
		return ""
	}
	e, _ := m["error"].(string)
	d, _ := m["message"].(string)
	if d == "" {
		d, _ = m["error_description"].(string)
	}
	switch {
	case e != "" && d != "":
		return fmt.Sprintf(" (%s: %s)", e, d)
	case e != "":
		return fmt.Sprintf(" (%s)", e)
	}
	return ""
}

// bridgeErrorResponse builds the JSON-RPC error frame for a call that
// never produced a response: one error per request id, nothing for
// notifications. The client then sees a failure rather than a hang.
func bridgeErrorResponse(line []byte, msg string) []byte {
	trimmed := bytes.TrimSpace(line)
	if len(trimmed) == 0 {
		return nil
	}
	if trimmed[0] == '[' {
		var arr []map[string]any
		if err := json.Unmarshal(trimmed, &arr); err != nil {
			return marshalFrame(parseError())
		}
		var out []any
		for _, e := range arr {
			if id, ok := e["id"]; ok {
				out = append(out, rpcError(id, -32000, msg))
			}
		}
		if len(out) == 0 {
			return nil
		}
		return marshalFrame(out)
	}
	var m map[string]any
	if err := json.Unmarshal(trimmed, &m); err != nil || m == nil {
		return marshalFrame(parseError())
	}
	id, ok := m["id"]
	if !ok {
		return nil
	}
	return marshalFrame(rpcError(id, -32000, msg))
}

func marshalFrame(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	return b
}
