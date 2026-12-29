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
		if got := BrowserAddress(typed, ""); got != want {
			t.Errorf("%q opens %q, want %q", typed, got, want)
		}
	}
}

// Words go to a search service only once the user has chosen one.
func TestBrowserSearch(t *testing.T) {
	const search = "https://find.example/?q=%s&l=en"
	for typed, want := range map[string]string{
		"go generics & maps":     "https://find.example/?q=go+generics+%26+maps&l=en",
		"? golang":               "https://find.example/?q=golang&l=en",
		"?":                      "",
		"and/or in go":           "https://find.example/?q=and%2For+in+go&l=en",
		"go.mod replace":         "https://find.example/?q=go.mod+replace&l=en",
		"天気 東京":                  "https://find.example/?q=%E5%A4%A9%E6%B0%97+%E6%9D%B1%E4%BA%AC&l=en",
		"studio":                 "http://studio",
		"localhost:3000":         "http://localhost:3000",
		"localhost/a b":          "http://localhost/a b",
		"example.com/a b":        "https://example.com/a b",
		"https://example.com/ b": "https://example.com/ b",
		"file:///srv/a b.html":   "file:///srv/a b.html",
		"example.com?q=a":        "https://example.com?q=a",
	} {
		if got := BrowserAddress(typed, search); got != want {
			t.Errorf("%q opens %q, want %q", typed, got, want)
		}
	}
	if got := BrowserAddress("a b", "find.example/?q="); got != "https://find.example/?q=a+b" {
		t.Errorf("an address without a place for the words: %q", got)
	}
	if got := BrowserAddress("two words", ""); got != "http://two words" {
		t.Errorf("without a service: %q", got)
	}
}
