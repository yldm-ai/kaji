//go:build !js

package sharedpages

import (
	"html"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// secretsIn names what looks like a secret in text: saved secrets, which redact knows by their value, and keys that show by their shape. Text that is masked already names nothing.
func secretsIn(text string, redact func(string) string) []string {
	before := markers(text)
	var found []string
	scan := func(t string) {
		for name, n := range markers(protocol.MaskKeys(redact(t))) {
			if n > before[name] && !slices.Contains(found, name) {
				found = append(found, name)
			}
		}
	}
	scan(text)
	// A page may write the letters of a secret as entities.
	if strings.IndexByte(text, '&') >= 0 {
		if unescaped := html.UnescapeString(text); unescaped != text {
			scan(unescaped)
		}
	}
	slices.Sort(found)
	return found
}

func markers(text string) map[string]int {
	if !strings.Contains(text, "[REDACTED:") {
		return nil
	}
	out := map[string]int{}
	for _, m := range protocol.RedactedMarkerPattern.FindAllStringSubmatch(text, -1) {
		out[m[1]]++
	}
	return out
}

// namesHome reports whether text has the path of the user's home folder, which ends in the name of the account.
func namesHome(text string) bool {
	home, err := os.UserHomeDir()
	if err != nil || len(home) <= 3 {
		return false
	}
	if strings.Contains(text, home) {
		return true
	}
	return strings.IndexByte(text, '&') >= 0 && strings.Contains(html.UnescapeString(text), home)
}

// webPicture finds what a page loads by an address: attributes that can hold a picture, and url() in styles.
var webPicture = regexp.MustCompile(`(?i)(?:\b(?:src|srcset|poster)\s*=\s*|\burl\(\s*)["']?\s*((?:https?:)?//[^\s"'<>)]+)`)

// pageHosts are the only hosts a shared page loads anything from: scripts, styles and fonts (apps/pages/src/view.ts).
var pageHosts = []string{"cdn.jsdelivr.net", "unpkg.com"}

func isRegexSpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\f' || b == '\r'
}

func isASCIIWord(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_'
}

func hasFoldSuffixASCII(s string, end int, lower string) bool {
	n := len(lower)
	if end < n {
		return false
	}
	start := end - n
	for i := 0; i < n; i++ {
		c := s[start+i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != lower[i] {
			return false
		}
	}
	return true
}

func hasNonASCIIInWindow(s string, start, end int) bool {
	start = max(start, 0)
	for i := start; i < end; i++ {
		if s[i] >= 0x80 {
			return true
		}
	}
	return false
}

// candidateWebPictureStart checks whether the "//" at slash can be matched by webPicture.
// It returns -1 when impossible, or a conservative start index <= slash to pass to webPicture.
func candidateWebPictureStart(s string, slash int) int {
	if slash+2 >= len(s) {
		return -1
	}
	after := s[slash+2]
	if isRegexSpace(after) || after == '"' || after == '\'' || after == '<' || after == '>' || after == ')' {
		return -1
	}
	i := slash
	if i > 0 && s[i-1] == ':' {
		if hasFoldSuffixASCII(s, i-1, "https") {
			i -= 6
		} else if hasFoldSuffixASCII(s, i-1, "http") {
			i -= 5
		} else if hasNonASCIIInWindow(s, i-8, i) {
			return 0
		} else {
			return -1
		}
	}
	for i > 0 && isRegexSpace(s[i-1]) {
		i--
	}
	if i > 0 && (s[i-1] == '"' || s[i-1] == '\'') {
		i--
	}
	for i > 0 && isRegexSpace(s[i-1]) {
		i--
	}
	if i == 0 {
		return -1
	}
	switch s[i-1] {
	case '(':
		i--
		if hasNonASCIIInWindow(s, i-4, i) {
			return 0
		}
		if !hasFoldSuffixASCII(s, i, "url") {
			return -1
		}
		kwStart := i - 3
		if kwStart > 0 && isASCIIWord(s[kwStart-1]) {
			return -1
		}
		return max(0, kwStart-1)
	case '=':
		i--
		for i > 0 && isRegexSpace(s[i-1]) {
			i--
		}
		if hasNonASCIIInWindow(s, i-8, i) {
			return 0
		}
		kwStart := -1
		switch {
		case hasFoldSuffixASCII(s, i, "src"):
			kwStart = i - 3
		case hasFoldSuffixASCII(s, i, "srcset"):
			kwStart = i - 6
		case hasFoldSuffixASCII(s, i, "poster"):
			kwStart = i - 6
		default:
			return -1
		}
		if kwStart > 0 && isASCIIWord(s[kwStart-1]) {
			return -1
		}
		return max(0, kwStart-1)
	default:
		if s[i-1] >= 0x80 {
			return 0
		}
		return -1
	}
}

// hasWebPictures reports whether page shows pictures that are missing once it is shared.
func hasWebPictures(page string) bool {
	for rest := page; len(rest) > 0; {
		slash := strings.Index(rest, "//")
		if slash < 0 {
			return false
		}
		winStart := candidateWebPictureStart(rest, slash)
		if winStart < 0 {
			rest = rest[slash+2:]
			continue
		}
		sub := rest[winStart:]
		idx := webPicture.FindStringSubmatchIndex(sub)
		if idx == nil {
			return false
		}
		raw := sub[idx[2]:idx[3]]
		if strings.IndexByte(raw, '&') >= 0 {
			raw = html.UnescapeString(raw)
		}
		u, err := url.Parse(raw)
		if err != nil || !slices.Contains(pageHosts, strings.ToLower(u.Hostname())) {
			return true
		}
		if idx[1] <= 0 {
			return false
		}
		rest = sub[idx[1]:]
	}
	return false
}
