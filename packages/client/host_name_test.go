//go:build !js

package client

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// A daemon that refuses the name it was called by is told apart from other refusals.
func TestDialSaysThatTheNameWasRefused(t *testing.T) {
	for answer, want := range map[string]bool{protocol.HostNameRefusal: true, protocol.HostNameRefusal + ": and more": true, "origin not allowed": false, "": false} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { http.Error(w, answer, http.StatusForbidden) }))
		_, err := dialWebSocket(t.Context(), strings.Replace(srv.URL, "http://127.0.0.1", "ws://localhost", 1)+"/ws", "", nil)
		srv.Close()
		var name *HostNameError
		if errors.As(err, &name) != want || want && name.Name != "localhost" {
			t.Errorf("answer %q: %v", answer, err)
		}
	}
}
