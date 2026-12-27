package protocol

import (
	"slices"
	"strings"
	"testing"
)

func TestSealedURL(t *testing.T) {
	for in, want := range map[string]string{
		"192.168.1.5":                       "ws://192.168.1.5:6767/relay/ws",
		"192.168.1.5:7000":                  "ws://192.168.1.5:7000/relay/ws",
		" Mac.Example.com ":                 "ws://mac.example.com:6767/relay/ws",
		"fd7a:115c:a1e0::1":                 "ws://[fd7a:115c:a1e0::1]:6767/relay/ws",
		"[fd7a:115c:a1e0::1]:7000":          "ws://[fd7a:115c:a1e0::1]:7000/relay/ws",
		"wss://kaji.example.com":            "wss://kaji.example.com/relay/ws",
		"https://kaji.example.com/mac/":     "wss://kaji.example.com/mac/relay/ws",
		"ws://192.168.1.5:6767/ws":          "ws://192.168.1.5:6767/relay/ws",
		"ws://192.168.1.5:6767/relay/ws":    "ws://192.168.1.5:6767/relay/ws",
		"http://kaji.example.com:8080/a/ws": "ws://kaji.example.com:8080/a/relay/ws",
	} {
		if got, err := SealedURL(in); err != nil || got != want {
			t.Errorf("%q = %q, %v, want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "a b", "a,b", "ssh://mac", "file:///etc", "wss://user:pw@kaji.example.com", "wss://kaji.example.com?a=b", "wss://kaji.example.com#a", "mac/path", "0.0.0.0", "*.example.com", "mac:99999", "mac:x", "wss://", strings.Repeat("a", 300)} {
		if got, err := SealedURL(bad); err == nil {
			t.Errorf("%q became %q", bad, got)
		}
	}
	for _, own := range []string{"localhost", "127.0.0.1:6767", "ws://[::1]:6767"} {
		if CheckAddresses([]string{own}) == nil {
			t.Errorf("%s was taken for an address of another device's use", own)
		}
	}
	if CheckAddresses([]string{"a", "b", "c", "d", "e"}) == nil {
		t.Error("five addresses were taken")
	}
	want := []string{"ws://192.168.1.5:6767/relay/ws", "ws://100.64.0.7:6767/relay/ws"}
	if got := SealedURLs("192.168.1.5:6767 ssh://mac 100.64.0.7:6767  192.168.1.5"); !slices.Equal(got, want) {
		t.Errorf("SealedURLs = %q", got)
	}
}
