//go:build !js

package server

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestLocalAddressesNeedTheirCredential calls what a started agent is given an address of, as another program on this computer would. The daemon has no password, so being on the same computer must not be enough.
func TestLocalAddressesNeedTheirCredential(t *testing.T) {
	d, err := Start(Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	var ids [2]string
	for i := range ids {
		a, err := d.sessions.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: "demo"}})
		if err != nil {
			t.Fatal(err)
		}
		ids[i] = a.ID
	}
	own, other := d.sessions.SessionToken(ids[0]), d.sessions.SessionToken(ids[1])
	status := func(path, token, body string) int {
		t.Helper()
		req, err := http.NewRequest(http.MethodPost, "http://"+d.Addr()+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		_, _ = io.Copy(io.Discard, resp.Body)
		return resp.StatusCode
	}
	const hello = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"test","version":"1"}}}`
	// The second address has no server behind it, which only a session hears.
	for path, admitted := range map[string]int{
		"/mcp/sessions?callerSessionId=" + ids[0]:                http.StatusOK,
		mcpServersPath + "host/notes?callerSessionId=" + ids[0]: http.StatusNotFound,
	} {
		for _, token := range []string{"", "guess", other} {
			if got := status(path, token, hello); got != http.StatusUnauthorized {
				t.Errorf("%s with the token %q answers %d", path, token, got)
			}
		}
		if got := status(path, own, hello); got != admitted {
			t.Errorf("%s with its own token answers %d, want %d", path, got, admitted)
		}
	}
	if got := status("/mcp/plugin-tools/guess", own, hello); got < 400 {
		t.Errorf("the tools of a plugin answer %d at a guessed address", got)
	}
	if got := status(terminalActivityPath, own, `{"terminalId":"term-1","token":"guess","state":"running"}`); got != http.StatusForbidden {
		t.Errorf("a report about a terminal with a guessed token answers %d", got)
	}
}
