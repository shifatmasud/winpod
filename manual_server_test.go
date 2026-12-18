//go:build manual

package main

// Manual end-to-end harness for the client commands. It is excluded from
// the normal test suite by the `manual` build tag and run deliberately:
//
//	go test -tags manual -run TestLocalServer -v .
//
// It starts a real App on a loopback httptest server and blocks, so the
// compiled binary can be exercised against a live endpoint:
//
//	winpod pair http://127.0.0.1:<port>      (console code is 482913)
//	winpod bridge / winpod upload / winpod download
//
// The pairing code is the fixed testCode so approvals can be scripted:
//	curl -X POST $URL/oauth/verify -d "user_code=<printed>&pairing_code=482913"

import (
	"fmt"
	"net/http/httptest"
	"testing"
)

func TestLocalServer(t *testing.T) {
	app := newTestOnlyApp(t)
	app.pairingCode = func() (string, error) { return testCode, nil }
	srv := httptest.NewServer(app)
	fmt.Println("WINPOD test server:", srv.URL)
	select {}
}
