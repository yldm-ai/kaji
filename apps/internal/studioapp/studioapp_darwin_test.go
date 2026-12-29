//go:build darwin && !ios

package studioapp

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

// Before the first release there is no list, which is no failure.
func TestNoReleaseYet(t *testing.T) {
	server := httptest.NewTLSServer(http.NotFoundHandler())
	defer server.Close()
	old := client
	t.Cleanup(func() { client = old })
	client = server.Client()
	if _, err := read(t.Context(), server.URL); !errors.Is(err, ErrNone) {
		t.Fatalf("a missing list answers %v", err)
	}
}
