package chatview

import (
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/text"
)

// maxCodeAddress is how long an address in code may be, in bytes.
const maxCodeAddress = 2048

// localNames end the names that only a local network knows.
var localNames = []string{".local", ".lan", ".internal", ".home.arpa", ".localhost"}

// CodeAddress is the address that code is wholly one of, "" for any other code: a web address, or a host with a port as servers print it, which is "localhost", an IP address or a name of the local network. A plain name with a number is left alone (main.go:12 reads the same), and so are an address a server listens on (0.0.0.0:8080) and one with a gap to fill in (http://localhost:<port>).
func CodeAddress(code string) string {
	code = strings.TrimSpace(code)
	if code == "" || len(code) > maxCodeAddress || strings.ContainsAny(code, " \t\r\n<>{}|\\`*\"") {
		return ""
	}
	raw, bare := code, !hasWebScheme(code)
	if bare {
		raw = "http://" + code
	}
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	host := strings.ToLower(u.Hostname())
	if strings.Trim(host, ".-_") == "" || strings.Contains(host, "..") {
		return ""
	}
	if port := u.Port(); port != "" {
		if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
			return ""
		}
	}
	if !bare {
		return raw
	}
	if u.User != nil || u.Port() == "" || !localHost(host) {
		return ""
	}
	return raw
}

func hasWebScheme(s string) bool {
	scheme, _, ok := strings.Cut(s, "://")
	return ok && (strings.EqualFold(scheme, "http") || strings.EqualFold(scheme, "https"))
}

func localHost(host string) bool {
	if ip, err := netip.ParseAddr(host); err == nil {
		return !ip.IsUnspecified()
	}
	if host == "localhost" {
		return true
	}
	for _, end := range localNames {
		if strings.HasSuffix(host, end) && len(host) > len(end) {
			return true
		}
	}
	return false
}

var (
	codeMarkdown = sync.OnceValue(func() goldmark.Markdown { return goldmark.New(goldmark.WithExtensions(extension.GFM)) })
	// codeMayHoldAddress finds code that starts as an address does. Most texts have none and need no parsing.
	codeMayHoldAddress = sync.OnceValue(func() *regexp.Regexp {
		return regexp.MustCompile("(?i)` ?(?:https?://|\\[[0-9a-f:.]+\\]:[0-9]|[a-z0-9.-]+:[0-9])[^`\\s]* ?`")
	})
)

// LinkCode is markdown with a link around each piece of code in its text that is wholly an address (CodeAddress). Blocks of code and code that is a link already stay as they are.
func LinkCode(markdown string) string {
	if !strings.Contains(markdown, "`") || !codeMayHoldAddress().MatchString(markdown) {
		return markdown
	}
	src := []byte(markdown)
	var out strings.Builder
	done := 0
	_ = ast.Walk(codeMarkdown().Parser().Parse(text.NewReader(src)), func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch n.Kind() {
		case ast.KindLink, ast.KindImage:
			return ast.WalkSkipChildren, nil
		case ast.KindCodeSpan:
		default:
			return ast.WalkContinue, nil
		}
		// An address has no line break in it, so its code is one piece.
		inside, ok := n.FirstChild().(*ast.Text)
		if !ok || n.ChildCount() != 1 {
			return ast.WalkSkipChildren, nil
		}
		address := CodeAddress(string(inside.Segment.Value(src)))
		start, end := codeSpanAround(src, inside.Segment.Start, inside.Segment.Stop)
		if address == "" || start < done {
			return ast.WalkSkipChildren, nil
		}
		out.Write(src[done:start])
		out.WriteString("[")
		out.Write(src[start:end])
		out.WriteString("](<" + address + ">)")
		done = end
		return ast.WalkSkipChildren, nil
	})
	if done == 0 {
		return markdown
	}
	out.Write(src[done:])
	return out.String()
}

// codeSpanAround is the code that holds src[start:end], with the space and the backticks on both sides of it.
func codeSpanAround(src []byte, start, end int) (int, int) {
	for start > 0 && src[start-1] == ' ' {
		start--
	}
	for start > 0 && src[start-1] == '`' {
		start--
	}
	for end < len(src) && src[end] == ' ' {
		end++
	}
	for end < len(src) && src[end] == '`' {
		end++
	}
	return start, end
}
