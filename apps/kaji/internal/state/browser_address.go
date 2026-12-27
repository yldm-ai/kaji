package state

import (
	"net/netip"
	"net/url"
	"slices"
	"strings"
)

// localNames are the endings of names that only a local network or this device knows.
var localNames = []string{".localhost", ".local", ".lan", ".home", ".internal", ".test", ".home.arpa"}

// BrowserAddress is the address the browser opens for what the user typed. Without a scheme, a name of the internet gets https, as in other browsers. Everything else is most likely a server of the user's own, which answers to http: an address in numbers, a name of the local network, and any port but the one of https.
func BrowserAddress(typed string) string {
	typed = strings.TrimSpace(typed)
	if typed == "" {
		return ""
	}
	if scheme, rest, ok := strings.Cut(typed, ":"); ok {
		scheme = strings.ToLower(scheme)
		if scheme == "about" || strings.HasPrefix(rest, "//") && slices.Contains([]string{"http", "https", "file"}, scheme) {
			return scheme + ":" + rest
		}
	}
	u, err := url.Parse("https://" + typed)
	if err != nil {
		return "http://" + typed
	}
	name := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	_, numbers := netip.ParseAddr(name)
	switch {
	case u.Port() != "" && u.Port() != "443", numbers == nil, !strings.Contains(name, "."),
		slices.ContainsFunc(localNames, func(end string) bool { return strings.HasSuffix(name, end) }):
		return "http://" + typed
	}
	return "https://" + typed
}
