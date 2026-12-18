package main

// Streaming file transfer over /files - the complement to the base64 file
// tools. pc_file_upload/pc_file_download embed content inside MCP JSON,
// which caps them at 64 MiB decoded and costs a third again in encoding.
// /files moves raw bytes instead: PUT streams the request body to disk
// atomically, GET streams the file back with Range support, and neither is
// bound by the MCP message cap.
//
// Two ways in: the usual bearer token with the pc:files scope (curl,
// `winpod upload`, the bridge's token), or a one-shot ?ticket= URL minted
// by the pc_file_transfer_url MCP tool for clients that only speak MCP.
// A ticket encodes method, path and flags; redeeming it consumes it.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	// transferTicketTTL bounds a minted ticket URL's lifetime.
	transferTicketTTL = 10 * time.Minute
	// maxStreamBytes is the streamed-upload cap: far above the base64
	// limit yet still bounded so a mistaken or hostile call cannot fill
	// the disk through one request.
	maxStreamBytes = 8 << 30
	// maxTickets bounds the in-memory ticket table; the sweep on mint
	// keeps expired entries from accumulating between GC passes.
	maxTickets = 1024
)

// transferTicket is a one-shot capability: it authorizes exactly one
// upload or download of one path. Tickets are never persisted - a restart
// invalidates outstanding URLs, which a client simply re-mints.
type transferTicket struct {
	upload        bool
	path          string // already an absolute, cleaned path
	overwrite     bool
	createParents bool
	expiresAt     time.Time
}

// requestBaseContextKey carries the absolute base URL of the request that
// triggered an MCP call, so pc_file_transfer_url can mint URLs that point
// back at the same listener the client already reached.
type requestBaseContextKey struct{}

func withRequestBase(ctx context.Context, base string) context.Context {
	return context.WithValue(ctx, requestBaseContextKey{}, base)
}

func requestBaseFromContext(ctx context.Context) (string, bool) {
	base, ok := ctx.Value(requestBaseContextKey{}).(string)
	return base, ok && base != ""
}

// handleFiles serves PUT (upload) and GET (download) on /files.
func (a *App) handleFiles(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPut && r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "method_not_allowed"})
		return
	}
	if a.isPaused() {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{
			"error":   "server_paused",
			"message": pausedMessage,
		})
		return
	}
	upload := r.Method == http.MethodPut
	t := a.transferAuth(w, r, upload)
	if t == nil {
		return
	}
	if upload {
		a.serveFileUpload(w, r, t)
	} else {
		a.serveFileDownload(w, r, t)
	}
}

// transferAuth resolves the request into the effective transfer
// parameters, either from a one-shot ticket or from the bearer token plus
// query flags. On failure it has already written the response.
func (a *App) transferAuth(w http.ResponseWriter, r *http.Request, upload bool) *transferTicket {
	if id := r.URL.Query().Get("ticket"); id != "" {
		t := a.consumeTicket(id)
		if t == nil || t.upload != upload {
			writeJSON(w, http.StatusUnauthorized, map[string]any{
				"error":   "invalid_ticket",
				"message": "the ticket is unknown, already used, expired or bound to another method",
			})
			return nil
		}
		return t
	}
	caller, ok := a.authenticateBearer(r)
	if !ok {
		w.Header().Set("WWW-Authenticate", fmt.Sprintf(`Bearer resource_metadata="%s/.well-known/oauth-protected-resource"`, a.baseURL(r)))
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthorized"})
		return nil
	}
	if !capabilityAllowed(caller.Scope, scopeFiles) {
		writeJSON(w, http.StatusForbidden, map[string]any{
			"error":   "insufficient_scope",
			"message": "this token was not approved for the pc:files scope",
		})
		return nil
	}
	q := r.URL.Query()
	return &transferTicket{
		upload:        upload,
		path:          q.Get("path"),
		overwrite:     queryBool(q, "overwrite", false),
		createParents: queryBool(q, "create_parents", true),
	}
}

func queryBool(q url.Values, key string, def bool) bool {
	switch strings.ToLower(q.Get(key)) {
	case "1", "true", "yes":
		return true
	case "0", "false", "no":
		return false
	}
	return def
}

// serveFileUpload streams the request body into place via the same atomic
// temp-then-rename write the base64 upload uses, so a truncated transfer
// never leaves a partial destination.
func (a *App) serveFileUpload(w http.ResponseWriter, r *http.Request, t *transferTicket) {
	started := time.Now()
	summary := "file_upload " + t.path
	fail := func(status int, err error) {
		be := toBackendError(err)
		writeJSON(w, status, map[string]any{"error": be.Code, "message": be.Msg})
		a.recordAction("file_upload", summary, be.Outcome, started)
	}
	dst, err := cleanAbsolutePath(t.path, "path")
	if err != nil {
		fail(http.StatusBadRequest, err)
		return
	}
	summary = "file_upload " + dst
	if stateProtectedPath(dst, a.stateRoot()) {
		fail(http.StatusForbidden, selfPreservationError(a.stateRoot()))
		return
	}
	if info, statErr := os.Lstat(dst); statErr == nil {
		if !t.overwrite {
			fail(http.StatusConflict, destinationExists(dst))
			return
		}
		if info.IsDir() {
			fail(http.StatusConflict, typeMismatch(dst, "cannot replace a directory with an uploaded file"))
			return
		}
	} else if !errors.Is(statErr, fs.ErrNotExist) {
		fail(http.StatusInternalServerError, classifyFileError(statErr, outcomeNotSent, "checking destination", dst))
		return
	}
	if _, err := prepareDestinationParent(dst, t.createParents); err != nil {
		fail(transferStatus(err), err)
		return
	}
	// Content-Length is enforced as the expected size; a chunked body
	// simply skips that check. No body timeout: a large upload may
	// legitimately take minutes.
	body := http.MaxBytesReader(w, r.Body, maxStreamBytes)
	h := sha256.New()
	n, err := writeStreamAtomic(dst, io.TeeReader(body, h), 0o644, r.ContentLength)
	if err != nil {
		var tooBig *http.MaxBytesError
		switch {
		case errors.As(err, &tooBig):
			fail(http.StatusRequestEntityTooLarge, notSent("transfer_too_large", "the upload exceeded the %d byte streaming limit", maxStreamBytes))
		case errors.Is(err, errUnexpectedSize):
			fail(http.StatusBadRequest, notSent("size_mismatch", "the upload ended at a different size than Content-Length promised: %v", err))
		default:
			fail(transferStatus(err), classifyFileError(err, outcomeUnknown, "uploading", dst))
		}
		return
	}
	a.recordAction("file_upload", summary, outcomeSent, started)
	writeJSON(w, http.StatusOK, map[string]any{
		"outcome":          outcomeSent,
		"operation":        "upload",
		"kind":             "file",
		"destination_path": dst,
		"bytes":            n,
		"sha256":           hex.EncodeToString(h.Sum(nil)),
	})
}

// serveFileDownload streams one regular file. ServeContent supplies
// Content-Length, Range (resume) and conditional requests for free.
// Directories keep using the zip archive flow of pc_file_download.
func (a *App) serveFileDownload(w http.ResponseWriter, r *http.Request, t *transferTicket) {
	started := time.Now()
	summary := "file_download " + t.path
	fail := func(status int, err error) {
		be := toBackendError(err)
		writeJSON(w, status, map[string]any{"error": be.Code, "message": be.Msg})
		a.recordAction("file_download", summary, be.Outcome, started)
	}
	src, err := cleanAbsolutePath(t.path, "path")
	if err != nil {
		fail(http.StatusBadRequest, err)
		return
	}
	summary = "file_download " + src
	info, err := os.Lstat(src)
	if err != nil {
		fail(transferStatus(classifyFileError(err, outcomeNotSent, "reading", src)), classifyFileError(err, outcomeNotSent, "reading", src))
		return
	}
	if info.Mode()&os.ModeSymlink != 0 {
		fail(http.StatusBadRequest, notSent("unsupported_file_type", "%q is a symbolic link or reparse point; downloading links is not supported", src))
		return
	}
	if !info.Mode().IsRegular() {
		fail(http.StatusBadRequest, notSent("unsupported_file_type", "%q is not a regular file; use pc_file_download over /mcp for directories (zip archive)", src))
		return
	}
	f, err := os.Open(src)
	if err != nil {
		fail(transferStatus(classifyFileError(err, outcomeUnknown, "reading", src)), classifyFileError(err, outcomeUnknown, "reading", src))
		return
	}
	defer f.Close()
	setCORS(w)
	a.recordAction("file_download", summary, outcomeSent, started)
	http.ServeContent(w, r, filepath.Base(src), info.ModTime(), f)
}

// transferStatus maps the backend error vocabulary onto HTTP statuses.
func transferStatus(err error) int {
	be := toBackendError(err)
	switch be.Code {
	case "invalid_path", "invalid_argument", "unsupported_file_type", "size_mismatch":
		return http.StatusBadRequest
	case "path_not_found":
		return http.StatusNotFound
	case "self_preservation", "permission_denied":
		return http.StatusForbidden
	case "destination_exists", "type_mismatch":
		return http.StatusConflict
	case "transfer_too_large", "file_too_large":
		return http.StatusRequestEntityTooLarge
	}
	return http.StatusInternalServerError
}

func toBackendError(err error) *backendError {
	var be *backendError
	if errors.As(err, &be) {
		return be
	}
	return &backendError{Outcome: outcomeUnknown, Code: "operation_failed", Msg: err.Error()}
}

// consumeTicket redeems a one-shot ticket id. Consuming happens on lookup
// - an expired or wrong-method ticket is still gone afterwards, so a
// leaked URL cannot be probed repeatedly.
func (a *App) consumeTicket(id string) *transferTicket {
	a.ticketsMu.Lock()
	defer a.ticketsMu.Unlock()
	a.sweepTickets()
	t := a.tickets[id]
	if t != nil {
		delete(a.tickets, id)
	}
	return t
}

func (a *App) sweepTickets() {
	for id, t := range a.tickets {
		if !a.now().Before(t.expiresAt) {
			delete(a.tickets, id)
		}
	}
}

// backendFileTransferURL implements the pc_file_transfer_url tool: it
// validates the request, stores a one-shot ticket and returns the URL the
// client (or whatever it hands the URL to) should PUT or GET.
func (a *App) backendFileTransferURL(ctx context.Context, args map[string]any) (json.RawMessage, error) {
	dir, _ := args["direction"].(string)
	if dir != "upload" && dir != "download" {
		return nil, notSent("invalid_argument", "direction must be \"upload\" or \"download\"")
	}
	path, err := requiredPath(args, "path")
	if err != nil {
		return nil, err
	}
	base, ok := requestBaseFromContext(ctx)
	if !ok {
		base = a.publicBase
	}
	if base == "" {
		return nil, notSent("unavailable", "transfer URLs need a reachable HTTP endpoint - this WinPod was reached over stdio, which listens on nothing")
	}
	t := &transferTicket{upload: dir == "upload", path: path, expiresAt: a.now().Add(transferTicketTTL)}
	// Pre-flight the same checks the transfer itself will run, so an
	// obvious mistake fails at mint time instead of after the client has
	// dispatched a helper.
	if t.upload {
		t.overwrite = argBool(args, "overwrite")
		t.createParents = true
		if _, present := args["create_parents"]; present {
			t.createParents = argBool(args, "create_parents")
		}
		if stateProtectedPath(path, a.stateRoot()) {
			return nil, selfPreservationError(a.stateRoot())
		}
		if info, statErr := os.Lstat(path); statErr == nil {
			if !t.overwrite {
				return nil, destinationExists(path)
			}
			if info.IsDir() {
				return nil, typeMismatch(path, "cannot replace a directory with an uploaded file")
			}
		} else if !errors.Is(statErr, fs.ErrNotExist) {
			return nil, classifyFileError(statErr, outcomeNotSent, "checking destination", path)
		}
	} else {
		info, statErr := os.Lstat(path)
		if statErr != nil {
			return nil, classifyFileError(statErr, outcomeNotSent, "reading", path)
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			return nil, notSent("unsupported_file_type", "%q is not a regular file; use pc_file_download for directories", path)
		}
	}
	a.ticketsMu.Lock()
	a.sweepTickets()
	if len(a.tickets) >= maxTickets {
		a.ticketsMu.Unlock()
		return nil, notSent("busy", "too many outstanding transfer tickets; use or wait out the existing ones")
	}
	id := randomB64(18)
	a.tickets[id] = t
	a.ticketsMu.Unlock()
	method := "GET"
	if t.upload {
		method = "PUT"
	}
	return marshalMap(map[string]any{
		"url":           base + "/files?ticket=" + id,
		"method":        method,
		"path":          path,
		"expires_at_ms": t.expiresAt.UnixMilli(),
	})
}
