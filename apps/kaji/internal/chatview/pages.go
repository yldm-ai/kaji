package chatview

import (
	"net/netip"
	"net/url"
	"slices"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// TurnPages are the addresses of the web pages the session opened before its reply at sequence ended the turn, each once in the order it opened them. They come from finished tool calls and never from the reply's words. It is nil for a reply that ended no turn.
func TurnPages(rows []protocol.TimelineRow, sequence int64) []string {
	at := len(rows) - 1
	for at >= 0 && rows[at].Sequence != sequence {
		at--
	}
	if at < 0 || rows[at].Item.TurnDurationMs == 0 {
		return nil
	}
	var out []string
	for i := at - 1; i >= 0 && continuesTurnPtr(&rows[i], &rows[i+1]); i-- {
		if rows[i].Retired {
			continue
		}
		if page := openedPage(&rows[i].Item); page != "" {
			// Going back, the first time a page was opened is the last one found.
			out = append(slices.DeleteFunc(out, func(p string) bool { return p == page }), page)
		}
	}
	slices.Reverse(out)
	return out
}

// openedPage is the web page a tool call opened, "" for one that opened none or has not succeeded.
func openedPage(it *protocol.TimelineItem) string {
	if it.Type != protocol.TimelineToolCall || it.ToolStatus != protocol.ToolCallCompleted || it.Detail == nil {
		return ""
	}
	raw := ""
	switch {
	case it.Detail.Type == protocol.ToolDetailFetch:
		raw = it.Detail.URL
	case strings.HasSuffix(it.ToolName, "browser_navigate"), strings.HasSuffix(it.ToolName, "browser_new_tab"):
		raw, _ = it.Detail.RawInput["url"].(string)
	}
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "http" && u.Scheme != "https" {
		return ""
	}
	// The project's own server is no source.
	host := u.Hostname()
	if host == "" || host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return ""
	}
	if ip, err := netip.ParseAddr(host); err == nil && (ip.IsLoopback() || ip.IsUnspecified()) {
		return ""
	}
	u.User, u.Fragment, u.RawFragment = nil, "", ""
	return u.String()
}
