package state

import "testing"

func TestBrowserAddress(t *testing.T) {
	for typed, want := range map[string]string{
		"":                              "",
		" example.com ":                 "https://example.com",
		"example.com/a?b=c:d#e":         "https://example.com/a?b=c:d#e",
		"example.com:443":               "https://example.com:443",
		"example.com:8080/a":            "http://example.com:8080/a",
		"HTTP://Example.com":            "http://Example.com",
		"https://example.com":           "https://example.com",
		"localhost":                     "http://localhost",
		"localhost:3000/a":              "http://localhost:3000/a",
		"shop.localhost":                "http://shop.localhost",
		"127.0.0.1:5173":                "http://127.0.0.1:5173",
		"192.168.1.1":                   "http://192.168.1.1",
		"[::1]:3000":                    "http://[::1]:3000",
		"[fd7a::1]":                     "http://[fd7a::1]",
		"studio":                        "http://studio",
		"studio.local.":                 "http://studio.local.",
		"about:blank":                   "about:blank",
		"file:///srv/shop/index.html":   "file:///srv/shop/index.html",
		"localhost.example.com":         "https://localhost.example.com",
		"example.com/login?to=http://x": "https://example.com/login?to=http://x",
	} {
		if got := BrowserAddress(typed); got != want {
			t.Errorf("%q opens %q, want %q", typed, got, want)
		}
	}
}
