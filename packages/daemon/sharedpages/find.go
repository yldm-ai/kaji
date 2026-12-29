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

// hasWebPictures reports whether page shows pictures that are missing once it is shared.
func hasWebPictures(page string) bool {
	if !strings.Contains(page, "//") {
		return false
	}
	for rest := page; len(rest) > 0; {
		idx := webPicture.FindStringSubmatchIndex(rest)
		if idx == nil {
			return false
		}
		raw := rest[idx[2]:idx[3]]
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
		rest = rest[idx[1]:]
	}
	return false
}
