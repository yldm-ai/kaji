//go:build !js

package server

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestNamesOfThisComputer(t *testing.T) {
	want := []string{"mac-mini.lan", "mac-mini", "mac-mini.local", "studio", "studio.local"}
	if got := namesOf("Mac-Mini.lan", "Studio", "localhost", ""); !slices.Equal(got, want) {
		t.Fatalf("names %q, want %q", got, want)
	}
}

// Another computer may use the names of this one, and no others. A page on this computer gains nothing by them.
func TestOwnNamesPassTheAllowlistFromTheNetworkOnly(t *testing.T) {
	d := startTestDaemon(t, t.TempDir())
	d.names.names, d.names.read = namesOf("mac-mini"), time.Now().Add(time.Hour)
	h := d.securityMiddleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	ask := func(peer, host string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, "/health", nil)
		r.RemoteAddr, r.Host = peer, host
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	const network, link, here, mapped = "192.168.1.9:50000", "[fe80::1%en0]:50000", "127.0.0.1:50000", "[::ffff:127.0.0.1]:50000"
	for _, host := range []string{"mac-mini:6767", "mac-mini.local:6767", "Mac-Mini.local.:6767", "192.168.1.5:6767"} {
		for _, peer := range []string{network, link} {
			if w := ask(peer, host); w.Code != http.StatusNoContent {
				t.Errorf("%s from %s: %d %s", host, peer, w.Code, w.Body)
			}
		}
	}
	for _, c := range [][2]string{{here, "mac-mini.local:6767"}, {mapped, "mac-mini.local:6767"}, {network, "other.local:6767"}, {network, "other:6767"}, {network, "mac-mini.evil.test"}} {
		w := ask(c[0], c[1])
		if w.Code != http.StatusForbidden || !strings.HasPrefix(w.Body.String(), protocol.HostNameRefusal) || !strings.Contains(w.Body.String(), "hostnames") {
			t.Errorf("%s from %s: %d %s", c[1], c[0], w.Code, w.Body)
		}
	}
}
