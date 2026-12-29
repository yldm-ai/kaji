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
//
// With search, the address of a search service, words are searched for: what has a space, as no address does before its path, and anything after a question mark. One word stays a name of the local network. Without search nothing typed goes to such a service.
func BrowserAddress(typed, search string) string {
	typed = strings.TrimSpace(typed)
	if typed == "" {
		return ""
	}
	if search != "" {
		words, asked := strings.CutPrefix(typed, "?")
		if words = strings.TrimSpace(words); words == "" {
			return ""
		}
		if asked || isSearch(words) {
			return searchAddress(search, words)
		}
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

// isSearch reports whether typed is words rather than an address: it has a space, and what comes before that is no address with a path.
func isSearch(typed string) bool {
	first, _, spaced := strings.Cut(typed, " ")
	if !spaced || strings.Contains(first, "://") {
		return false
	}
	host, _, path := strings.Cut(first, "/")
	return !path || !strings.ContainsAny(host, ".:") && !strings.EqualFold(host, "localhost")
}

// SearchService is a service the address bar can search with. Its URL has %s in the place of the words.
type SearchService struct{ Name, URL string }

// SearchServices are the services offered by name.
var SearchServices = []SearchService{
	{"Google", "https://www.google.com/search?q=%s"},
	{"Bing", "https://www.bing.com/search?q=%s"},
	{"DuckDuckGo", "https://duckduckgo.com/?q=%s"},
	{"Brave", "https://search.brave.com/search?q=%s"},
	{"Baidu", "https://www.baidu.com/s?wd=%s"},
}

// searchAddress puts words into the address of a search service, at its end when it has no %s.
func searchAddress(search, words string) string {
	if !strings.Contains(search, "://") {
		search = "https://" + search
	}
	if !strings.Contains(search, "%s") {
		search += "%s"
	}
	return strings.ReplaceAll(search, "%s", url.QueryEscape(words))
}
