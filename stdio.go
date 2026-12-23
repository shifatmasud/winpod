package main

// Stdio transport: `winpod --stdio` (or WINPOD_STDIO=1) serves MCP over
// newline-delimited JSON-RPC on stdin/stdout, with no Tailscale, no OAuth
// and no console. This is the transport local clients (Claude Desktop and
// friends) and MCP registries' introspection checks (Glama) speak.
//
// Trust boundary: whoever can launch this process locally already runs as
// the owner, so the stdio caller gets pc:read + pc:control with no pairing
// code. Only point a client you trust at it. The HTTP/Funnel mode is
// unchanged and still requires pairing.
//
// Stdout is the protocol stream: every log/console line is redirected to
// stderr before anything else can print.

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"os"
)

func wantsStdio(args []string, getenv func(string) string) bool {
	if getenv("WINPOD_STDIO") == "1" {
		return true
	}
	for _, a := range args {
		if a == "--stdio" || a == "-stdio" || a == "stdio" {
			return true
		}
	}
	return false
}

// redirectOutputToStderr keeps stdout reserved for JSON-RPC frames.
func redirectOutputToStderr() {
	processOut.mu.Lock()
	processOut.w = os.Stderr
	processOut.mu.Unlock()
	log.SetOutput(processOut)
}

func runStdio() error {
	redirectOutputToStderr()
	stateDir, err := os.MkdirTemp("", "winpod-stdio-state-")
	if err != nil {
		return fmt.Errorf("cannot create temporary stdio state directory: %w", err)
	}
	defer os.RemoveAll(stateDir)
	app := newApp(stateDir)
	app.protectConsole = false
	app.paused.Store(os.Getenv("WINPOD_PAUSED") == "1" || loadPaused(stateDirFor()))
	log.Printf("WinPod stdio MCP server ready (temporary state)")
	return serveStdio(context.Background(), os.Stdin, os.Stdout, app)
}

// serveStdio reads one JSON-RPC message per line and writes one response
// per line. Notifications (no id, handler returns nil) get no reply.
func serveStdio(ctx context.Context, in io.Reader, out io.Writer, app *App) error {
	ctx = withCaller(ctx, rpcCaller{
		ClientID:   "stdio",
		ClientName: "stdio (local)",
		Scope:      scopeFull,
	})
	reader := bufio.NewReaderSize(in, 64<<10)
	writer := bufio.NewWriter(out)
	for {
		line, err := reader.ReadBytes('\n')
		if trimmed := bytes.TrimSpace(line); len(trimmed) > 0 {
			for _, resp := range stdioResponses(ctx, app, trimmed) {
				encoded, merr := json.Marshal(resp)
				if merr != nil {
					continue
				}
				if _, werr := writer.Write(append(encoded, '\n')); werr != nil {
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

func stdioResponses(ctx context.Context, app *App, line []byte) []any {
	// Tolerate a JSON-RPC batch even though current MCP removed batching;
	// registries and older clients still occasionally send one. A valid batch
	// is answered as one array frame, not as adjacent response objects.
	trimmed := bytes.TrimSpace(line)
	if bytes.HasPrefix(trimmed, []byte("[")) {
		responses, asArray := handleRPCBatch(ctx, trimmed, func(ctx context.Context, msg map[string]any) map[string]any {
			return stdioResponse(ctx, app, msg)
		})
		if len(responses) == 0 {
			return nil
		}
		if !asArray {
			return responses
		}
		return []any{responses}
	}
	if !json.Valid(trimmed) {
		return []any{parseError()}
	}
	var msg map[string]any
	if err := json.Unmarshal(trimmed, &msg); err != nil || msg == nil {
		return []any{invalidRPCRequest(nil)}
	}
	if resp := stdioResponse(ctx, app, msg); resp != nil {
		return []any{resp}
	}
	return nil
}

func stdioResponse(ctx context.Context, app *App, msg map[string]any) map[string]any {
	_, hasID := msg["id"]
	if method, _ := msg["method"].(string); hasID && method == "tools/call" && app.paused.Load() {
		return map[string]any{
			"jsonrpc": "2.0",
			"id":      msg["id"],
			"error":   map[string]any{"code": -32000, "message": "WinPod is paused (WINPOD_PAUSED=1)"},
		}
	}
	return app.handleRPC(ctx, msg)
}
