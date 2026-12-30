package chatview

import (
	"strings"
	"testing"
)

func TestCodeAddress(t *testing.T) {
	for code, want := range map[string]string{
		"http://10.0.0.111:8788/":          "http://10.0.0.111:8788/",
		"https://example.com/a?b=c#d":      "https://example.com/a?b=c#d",
		"HTTPS://Example.com":              "HTTPS://Example.com",
		" http://localhost:5173 ":          "http://localhost:5173",
		"localhost:5173":                   "http://localhost:5173",
		"localhost:5173/app?x=1":           "http://localhost:5173/app?x=1",
		"127.0.0.1:8080":                   "http://127.0.0.1:8080",
		"192.168.1.20:3000/health":         "",
		"[::1]:8080":                       "http://[::1]:8080",
		"studio.local:8788":                "",
		"nas.lan:5000":                     "",
		"app.home.arpa:443":                "",
		"api.localhost:80":                 "http://api.localhost:80",
		"":                                 "",
		"localhost":                        "",
		"main.go:12":                       "",
		"app.py:3":                         "",
		"example.com:443":                  "",
		"node:22":                          "",
		".local:80":                        "",
		"0.0.0.0:8788":                     "",
		"[::]:8788":                        "",
		"*:8788":                           "",
		"300.1.1.1:80":                     "",
		"localhost:0":                      "",
		"localhost:70000":                  "",
		"localhost:abc":                    "",
		"http://example.com@evil.example/": "",
		"http://studio.local:8788":         "http://studio.local:8788",
		"user@localhost:80":                "",
		"curl http://localhost:80":         "",
		"http://":                          "",
		"https://...":                      "",
		"http://localhost:<port>/":         "",
		"http://localhost:$PORT":           "",
		"https://example.com/users/{id}":   "",
		"https://*.example.com":            "",
		"ftp://example.com":                "",
		"file:///etc/hosts":                "",
		"javascript:alert(1)":              "",
		"postgres://localhost:5432/db":     "",
		"http://a.b/" + strings.Repeat("x", 3000): "",
	} {
		if got := CodeAddress(code); got != want {
			t.Errorf("CodeAddress(%q) = %q, want %q", code, got, want)
		}
	}
}

func TestLinkCode(t *testing.T) {
	for _, c := range []struct{ name, in, want string }{
		{"text", "Open `http://10.0.0.1:8788/` now.", "Open [`http://10.0.0.1:8788/`](<http://10.0.0.1:8788/>) now."},
		{"two, with a file between", "`localhost:1`, `main.go:12`, `localhost:2`", "[`localhost:1`](<http://localhost:1>), `main.go:12`, [`localhost:2`](<http://localhost:2>)"},
		{"more backticks and spaces", "`` localhost:80 ``", "[`` localhost:80 ``](<http://localhost:80>)"},
		{"bold, a list and a table", "- **`localhost:1`**\n\n| At |\n| --- |\n| `localhost:2` |\n", "- **[`localhost:1`](<http://localhost:1>)**\n\n| At |\n| --- |\n| [`localhost:2`](<http://localhost:2>) |\n"},
		{"parentheses in the address", "`http://a.b/x_(y)`", "[`http://a.b/x_(y)`](<http://a.b/x_(y)>)"},
		{"after other letters", "主机：`localhost:80`。", "主机：[`localhost:80`](<http://localhost:80>)。"},
		{"a block", "```sh\necho `localhost:80`\n```\n", "```sh\necho `localhost:80`\n```\n"},
		{"an indented block", "a\n\n    `localhost:80`\n", "a\n\n    `localhost:80`\n"},
		{"a link already", "[`localhost:80`](http://localhost:80/x)", "[`localhost:80`](http://localhost:80/x)"},
		{"a link with more in it", "[see `localhost:80` here](http://a.b)", "[see `localhost:80` here](http://a.b)"},
		{"the name of a picture", "![`localhost:80`](a.png)", "![`localhost:80`](a.png)"},
		{"escaped", "\\`localhost:80\\`", "\\`localhost:80\\`"},
		{"still arriving", "Open `http://localhost:80", "Open `http://localhost:80"},
		{"no code", "http://localhost:80", "http://localhost:80"},
	} {
		if got := LinkCode(c.in); got != c.want {
			t.Errorf("%s: LinkCode(%q) =\n%q, want\n%q", c.name, c.in, got, c.want)
		}
	}
}

func BenchmarkLinkCodeWithoutAddresses(b *testing.B) {
	md := strings.Repeat("Look at `main.go` and **read** `state.go:12` first.\n\n", 400)
	b.ReportAllocs()
	for b.Loop() {
		LinkCode(md)
	}
}
