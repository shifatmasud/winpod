package main

// `winpod upload` and `winpod download` - the CLI side of /files. They
// stream a single file through the dedicated endpoint instead of the
// base64 MCP tools, sharing the bridge's endpoint and token resolution
// (arg/--url/WINPOD_ENDPOINT, --token/WINPOD_TOKEN/pairing file).
//
// Both are plain commands, not part of the stdio protocol: progress goes
// to stderr and the result summary to stdout like any CLI tool.

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"time"
)

func runTransfer(args []string, upload bool) error {
	name := "download"
	if upload {
		name = "upload"
	}
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	urlFlag := fs.String("url", "", "WinPod endpoint (WINPOD_ENDPOINT or the sole stored pairing also work)")
	tokenFlag := fs.String("token", "", "bearer token; overrides the stored pairing (WINPOD_TOKEN also works)")
	overwrite := fs.Bool("overwrite", false, "replace an existing file at the destination")
	createParents := fs.Bool("create-parents", true, "upload only: create missing destination parent folders")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() != 2 {
		if upload {
			return fmt.Errorf("usage: winpod upload [--url endpoint] [--overwrite] <local-file> <remote-path>")
		}
		return fmt.Errorf("usage: winpod download [--url endpoint] [--overwrite] <remote-path> <local-file>")
	}
	raw := *urlFlag
	if raw == "" {
		raw = os.Getenv("WINPOD_ENDPOINT")
	}
	c, err := newClientFromArgs(raw, *tokenFlag)
	if err != nil {
		return err
	}
	if upload {
		return clientUpload(c, fs.Arg(0), fs.Arg(1), *overwrite, *createParents)
	}
	return clientDownload(c, fs.Arg(0), fs.Arg(1), *overwrite)
}

// clientUpload streams local to remote via PUT /files. The body is built
// per attempt so the one permitted 401-refresh retry re-opens the file.
func clientUpload(c *bridgeClient, local, remote string, overwrite, createParents bool) error {
	info, err := os.Stat(local)
	if err != nil {
		return classifyLocalErr(err, local)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file - upload a single file or zip the folder first", local)
	}
	q := url.Values{"path": {remote}}
	if overwrite {
		q.Set("overwrite", "1")
	}
	if !createParents {
		q.Set("create_parents", "0")
	}
	endpoint := c.base + "/files?" + q.Encode()
	ctx := context.Background()
	var pr *progressReader
	resp, err := c.do(ctx, func() (*http.Request, error) {
		f, err := os.Open(local)
		if err != nil {
			return nil, err
		}
		pr = &progressReader{r: f, total: info.Size(), label: "upload"}
		req, err := http.NewRequestWithContext(ctx, http.MethodPut, endpoint, pr)
		if err != nil {
			_ = f.Close()
			return nil, err
		}
		req.ContentLength = info.Size()
		req.Header.Set("Content-Type", "application/octet-stream")
		return req, nil
	})
	if pr != nil {
		pr.finish()
	}
	if err != nil {
		return fmt.Errorf("upload request failed: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, maxTokenBody))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("upload failed: HTTP %d%s", resp.StatusCode, serverMessage(body))
	}
	var m map[string]any
	if json.Unmarshal(body, &m) != nil {
		return errors.New("upload failed: the endpoint answered 200 without a JSON summary")
	}
	fmt.Printf("uploaded %.0f bytes -> %s (sha256 %v)\n", m["bytes"], m["destination_path"], m["sha256"])
	return nil
}

// clientDownload streams remote to local via GET /files, writing through a
// temp file so an interrupted download never leaves a partial destination.
func clientDownload(c *bridgeClient, remote, local string, overwrite bool) error {
	if _, err := os.Lstat(local); err == nil && !overwrite {
		return fmt.Errorf("%s already exists - pass --overwrite to replace it", local)
	} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return classifyLocalErr(err, local)
	}
	endpoint := c.base + "/files?" + url.Values{"path": {remote}}.Encode()
	ctx := context.Background()
	resp, err := c.do(ctx, func() (*http.Request, error) {
		return http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	})
	if err != nil {
		return fmt.Errorf("download request failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, maxTokenBody))
		return fmt.Errorf("download failed: HTTP %d%s", resp.StatusCode, serverMessage(body))
	}
	if parent := filepath.Dir(local); parent != "" {
		if err := os.MkdirAll(parent, 0o755); err != nil {
			return err
		}
	}
	tmp, err := os.CreateTemp(filepath.Dir(local), ".winpod-download-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()
	pw := &progressWriter{w: tmp, total: resp.ContentLength, label: "download"}
	n, copyErr := io.Copy(pw, resp.Body)
	closeErr := tmp.Close()
	if copyErr != nil {
		return fmt.Errorf("download failed after %d bytes: %w", n, copyErr)
	}
	if closeErr != nil {
		return closeErr
	}
	if resp.ContentLength >= 0 && n != resp.ContentLength {
		return fmt.Errorf("download truncated: got %d of %d bytes", n, resp.ContentLength)
	}
	pw.finish()
	if err := os.Rename(tmpName, local); err != nil {
		return fmt.Errorf("could not move the download into place: %w", err)
	}
	fmt.Printf("downloaded %d bytes -> %s\n", n, local)
	return nil
}

func classifyLocalErr(err error, path string) error {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return fmt.Errorf("%s does not exist", path)
	case errors.Is(err, fs.ErrPermission):
		return fmt.Errorf("permission denied: %s", path)
	}
	return err
}

// progress prints a throttled percentage to stderr so a long transfer
// does not look hung; nothing is buffered.
type progress struct {
	label string
	total int64
	n     int64
	last  time.Time
}

func (p *progress) tick(n int) {
	p.n += int64(n)
	if now := time.Now(); now.Sub(p.last) >= 500*time.Millisecond {
		p.last = now
		if p.total > 0 {
			fmt.Fprintf(os.Stderr, "\r%s: %.1f%% (%d/%d bytes) ", p.label, 100*float64(p.n)/float64(p.total), p.n, p.total)
		} else {
			fmt.Fprintf(os.Stderr, "\r%s: %d bytes ", p.label, p.n)
		}
	}
}

func (p *progress) finish() {
	if p.n > 0 {
		fmt.Fprint(os.Stderr, "\n")
	}
}

type progressReader struct {
	r io.Reader
	progress
}

func (p *progressReader) Read(b []byte) (int, error) {
	n, err := p.r.Read(b)
	p.tick(n)
	return n, err
}

func (p *progressReader) Close() error {
	if c, ok := p.r.(io.Closer); ok {
		return c.Close()
	}
	return nil
}

type progressWriter struct {
	w io.Writer
	progress
}

func (p *progressWriter) Write(b []byte) (int, error) {
	n, err := p.w.Write(b)
	p.tick(n)
	return n, err
}
