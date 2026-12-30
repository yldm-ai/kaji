package chatview

import (
	"cmp"
	"net/netip"
	"net/url"
	"slices"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// TurnPages are the addresses of the web pages the session opened before its reply at sequence ended the turn, each once in the order it opened them. They come from finished tool calls and never from the reply's words. It is nil for a reply that ended no turn.
func TurnPages(rows []protocol.TimelineRow, sequence int64) []string {
	at := -1
	if len(rows) > 0 {
		if rows[len(rows)-1].Sequence == sequence {
			at = len(rows) - 1
		} else if pos, found := slices.BinarySearchFunc(rows, sequence, func(r protocol.TimelineRow, seq int64) int {
			return cmp.Compare(r.Sequence, seq)
		}); found {
			at = pos
		} else {
			for i := len(rows) - 1; i >= 0; i-- {
				if rows[i].Sequence == sequence {
					at = i
					break
				}
			}
		}
	}
	if at < 0 || rows[at].Item.TurnDurationMs == 0 {
		return nil
	}
	start := at
	for start > 0 && continuesTurnPtr(&rows[start-1], &rows[start]) {
		start--
	}
	var out []string
	for i := start; i < at; i++ {
		if rows[i].Retired {
			continue
		}
		if page := openedPage(&rows[i].Item); page != "" && !slices.Contains(out, page) {
			out = append(out, page)
		}
	}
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
	default:
		return ""
	}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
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
