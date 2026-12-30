//go:build !js

package sessioncmd

import (
	"bytes"
	"cmp"
	"fmt"
	"io"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"charm.land/bubbles/v2/textarea"
	tea "charm.land/bubbletea/v2"
	"charm.land/glamour/v2"
	gansi "charm.land/glamour/v2/ansi"
	"charm.land/glamour/v2/styles"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"

	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// chatStyles are the colors of the chat. They are the terminal's own 16, so that they fit its color scheme.
type chatStyles struct {
	title, user, dim, good, bad, accent lipgloss.Style
	// Pre-rendered ANSI wraps extracted from lipgloss.Style.Render for fast single-line styling.
	titlePre, titleSuf   string
	dimPre, dimSuf       string
	accentPre, accentSuf string
	markAccent           string
	markGood             string
	markBad              string
}

func extractStyleWrap(st lipgloss.Style) (prefix, suffix string) {
	const sentinel = "\x00"
	rendered := st.Render(sentinel)
	if pre, suf, ok := strings.Cut(rendered, sentinel); ok {
		return pre, suf
	}
	return "", ""
}

func writeStyledSingleLine(b *strings.Builder, pre, suf, s string, fallback lipgloss.Style) {
	if s == "" || strings.IndexByte(s, '\n') >= 0 {
		b.WriteString(fallback.Render(s))
		return
	}
	b.WriteString(pre)
	b.WriteString(s)
	b.WriteString(suf)
}

func renderStyledSingleLine(pre, suf, s string, fallback lipgloss.Style) string {
	if s == "" || strings.IndexByte(s, '\n') >= 0 {
		return fallback.Render(s)
	}
	if pre == "" && suf == "" {
		return s
	}
	return pre + s + suf
}

func truncateFast(s string, width int, tail string) string {
	if len(s) <= width {
		pureASCII := true
		for i := 0; i < len(s); i++ {
			c := s[i]
			if c < 0x20 || c >= 0x7f {
				pureASCII = false
				break
			}
		}
		if pureASCII {
			return s
		}
	}
	return ansi.Truncate(s, width, tail)
}

func (c *chat) restyle() {
	plain := lipgloss.NewStyle()
	title := plain.Bold(true)
	dim := plain.Faint(true)
	good := plain.Foreground(lipgloss.Color("2"))
	bad := plain.Foreground(lipgloss.Color("1"))
	accent := plain.Foreground(lipgloss.Color("6"))
	titlePre, titleSuf := extractStyleWrap(title)
	dimPre, dimSuf := extractStyleWrap(dim)
	accentPre, accentSuf := extractStyleWrap(accent)
	c.styles = chatStyles{
		title:      title,
		user:       plain.Bold(true).Foreground(lipgloss.Color("6")),
		dim:        dim,
		good:       good,
		bad:        bad,
		accent:     accent,
		titlePre:   titlePre,
		titleSuf:   titleSuf,
		dimPre:     dimPre,
		dimSuf:     dimSuf,
		accentPre:  accentPre,
		accentSuf:  accentSuf,
		markAccent: accent.Render("●"),
		markGood:   good.Render("●"),
		markBad:    bad.Render("●"),
	}
	in := textarea.DefaultStyles(c.dark)
	in.Focused.CursorLine = plain
	in.Focused.Prompt = c.styles.accent
	in.Focused.Placeholder = c.styles.dim
	c.input.SetStyles(in)
	// The terminal's own cursor stands in the text, which is where an input method opens its list.
	c.input.SetVirtualCursor(false)
	// Rebuild the glamour renderer only when width or theme actually changes (and lazily on first render).
	if c.markdown != nil && (c.markdown.width != c.textWidth() || c.markdown.dark != c.dark) {
		c.markdown = nil
	}
}

func (c *chat) textWidth() int { return max(20, min(c.width, 110)) }

// chatText makes text of a session safe to show: an escape sequence in what a tool or a page wrote must not move the cursor, change the title or fill the clipboard of the terminal.
func chatText(s string) string {
	firstNonASCIIOrCtrl := -1
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 0x20 && c < 0x7f) || c == '\n' {
			continue
		}
		firstNonASCIIOrCtrl = i
		break
	}
	if firstNonASCIIOrCtrl < 0 {
		return s
	}
	firstDirty := -1
	hasANSI := false
	for i := firstNonASCIIOrCtrl; i < len(s); {
		c := s[i]
		if (c >= 0x20 && c < 0x7f) || c == '\n' {
			i++
			continue
		}
		if c < 0x20 || c == 0x7f {
			if firstDirty < 0 {
				firstDirty = i
			}
			if c == '\x1b' {
				hasANSI = true
				break
			}
			i++
			continue
		}
		if c == 0xc2 && i+1 < len(s) && s[i+1] >= 0x80 && s[i+1] <= 0x9f {
			if firstDirty < 0 {
				firstDirty = i
			}
			if s[i+1] == 0x9b {
				hasANSI = true
				break
			}
			i += 2
			continue
		}
		if c >= 0x80 && c <= 0x9f {
			// Invalid raw 8-bit C1 byte (not a valid UTF-8 lead byte).
			if firstDirty < 0 {
				firstDirty = i
			}
			if c == 0x9b {
				hasANSI = true
				break
			}
			i++
			continue
		}
		// Valid 3-byte BMP UTF-8 sequences with lead byte 0xE1..0xEC, 0xEE..0xEF (covering CJK, Kana, Hangul) are never overlong, surrogates, or control characters.
		if c >= 0xE1 && c <= 0xEF && c != 0xED && i+2 < len(s) && s[i+1]&0xc0 == 0x80 && s[i+2]&0xc0 == 0x80 {
			i += 3
			continue
		}
		// Valid non-ASCII UTF-8 sequence (not U+0080..U+009F): no Unicode control characters exist above U+009F.
		_, size := utf8.DecodeRuneInString(s[i:])
		i += size
	}
	if firstDirty < 0 {
		return s
	}
	if hasANSI {
		s = ansi.Strip(s)
	}
	var b strings.Builder
	b.Grow(len(s))
	start := 0
	if !hasANSI {
		b.WriteString(s[:firstDirty])
		start = firstDirty
	}
	spanStart := start
	for i := start; i < len(s); {
		c := s[i]
		if (c >= 0x20 && c < 0x7f) || c == '\n' {
			i++
			continue
		}
		if c == '\t' {
			if i > spanStart {
				b.WriteString(s[spanStart:i])
			}
			b.WriteByte(' ')
			i++
			spanStart = i
			continue
		}
		if c < 0x20 || c == 0x7f {
			if i > spanStart {
				b.WriteString(s[spanStart:i])
			}
			i++
			spanStart = i
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		if unicode.IsControl(r) {
			if i > spanStart {
				b.WriteString(s[spanStart:i])
			}
			i += size
			spanStart = i
			continue
		}
		i += size
	}
	if spanStart < len(s) {
		b.WriteString(s[spanStart:])
	}
	return b.String()
}

// chatColors writes s with the colors the terminal has.
func chatColors(s string, p colorprofile.Profile) string {
	if p == colorprofile.TrueColor || strings.IndexByte(s, '\x1b') < 0 {
		return s
	}
	var b bytes.Buffer
	b.Grow(len(s))
	_, _ = io.WriteString(&colorprofile.Writer{Forward: &b, Profile: p}, s)
	return b.String()
}

// chatMarkdown renders what the session writes.
type chatMarkdown struct {
	width int
	dark  bool
	r     *glamour.TermRenderer
}

func newChatMarkdown(width int, dark bool) *chatMarkdown {
	style := styles.LightStyleConfig
	if dark {
		style = styles.DarkStyleConfig
	}
	// Text stands at the edge like everything else in the chat, headings show without their signs, and code has no spaces around it that would be copied with it.
	margin := uint(0)
	style.Document.Margin = &margin
	for _, h := range []*gansi.StyleBlock{&style.H2, &style.H3, &style.H4, &style.H5, &style.H6} {
		h.Prefix = ""
	}
	style.Code.Prefix, style.Code.Suffix, style.Code.BackgroundColor = "", "", nil
	r, err := glamour.NewTermRenderer(glamour.WithStyles(style), glamour.WithWordWrap(width))
	if err != nil {
		r = nil
	}
	return &chatMarkdown{width: width, dark: dark, r: r}
}

func (m *chatMarkdown) render(s string) string {
	s = chatText(s)
	if m.r != nil {
		if out, err := m.r.Render(s); err == nil {
			return strings.Trim(out, "\n")
		}
	}
	return ansi.Wrap(s, m.width, "")
}

func (c *chat) ensureMarkdown() *chatMarkdown {
	w := c.textWidth()
	if c.markdown == nil || c.markdown.width != w || c.markdown.dark != c.dark {
		c.markdown = newChatMarkdown(w, c.dark)
	}
	return c.markdown
}

func (c *chat) renderMarkdownCached(r *chatRow) string {
	w := c.textWidth()
	if r.hasRendered && r.renderedText == r.text && r.renderedWidth == w && r.renderedDark == c.dark {
		return r.renderedOut
	}
	out := c.ensureMarkdown().render(r.text)
	r.renderedText = r.text
	r.renderedOut = out
	r.renderedWidth = w
	r.renderedDark = c.dark
	r.hasRendered = true
	return out
}

// render is a finished row as it stands in the scrollback, "" for one with nothing to show.
func (c *chat) render(r *chatRow) string {
	if r.item.Type == protocol.TimelineAssistantMessage {
		w := c.textWidth()
		if r.hasRendered && r.renderedText == r.text && r.renderedWidth == w && r.renderedDark == c.dark {
			return r.renderedOut
		}
		if strings.TrimSpace(chatText(r.text)) == "" {
			return ""
		}
		return c.renderMarkdownCached(r)
	}
	text := strings.TrimSpace(chatText(r.text))
	wrap := func(s string) string { return ansi.Wrap(s, c.textWidth(), "") }
	switch r.item.Type {
	case protocol.TimelineUserMessage:
		if r.item.GoOn {
			return c.styles.dim.Render(ansi.Truncate("Went on after an interruption", c.textWidth(), "…"))
		}
		for _, a := range r.item.Attachments {
			text = strings.TrimSpace(text + "\n[" + chatText(cmp.Or(a.Name, a.Path)) + "]")
		}
		return c.styles.user.Render(indent(ansi.Wrap(text, c.textWidth()-2, ""), "› ", "  "))
	case protocol.TimelineReasoning:
		if text == "" {
			return ""
		}
		return c.styles.dim.Render(ansi.Truncate("Thought: "+strings.Join(strings.Fields(text), " "), c.textWidth(), "…"))
	case protocol.TimelineToolCall:
		return c.tool(&r.item)
	case protocol.TimelineTodo:
		done, current := 0, ""
		for _, t := range r.item.Todos {
			switch t.Status {
			case "completed":
				done++
			case "in_progress":
				current = cmp.Or(current, t.Content)
			}
		}
		return c.styles.dim.Render(ansi.Truncate(strings.TrimSpace(fmt.Sprintf("To do %d/%d  %s", done, len(r.item.Todos), chatText(cmdutil.OneLine(current, 200)))), c.textWidth(), "…"))
	case protocol.TimelineError:
		return c.styles.bad.Render(wrap(text))
	case protocol.TimelineTurnInterrupted, protocol.TimelineQuestion:
		return c.styles.dim.Render(wrap(text))
	}
	return c.styles.dim.Render(wrap(chatText(formatTimelineItem(r.item))))
}

// tool is a tool call in one line, with the first lines of its output when it failed.
func (c *chat) tool(item *protocol.TimelineItem) string {
	mark := c.styles.markAccent
	switch item.ToolStatus {
	case protocol.ToolCallCompleted:
		mark = c.styles.markGood
	case protocol.ToolCallFailed, protocol.ToolCallCanceled:
		mark = c.styles.markBad
	}
	label := chatText(protocol.ToolLabel(cmp.Or(item.ToolName, "tool")))
	d := item.Detail
	if d == nil {
		return mark + " " + renderStyledSingleLine(c.styles.titlePre, c.styles.titleSuf, label, c.styles.title)
	}
	w := c.textWidth()
	target := cmdutil.FirstNonEmpty(d.Command, d.FilePath, d.Query, d.URL, d.Description)
	var targetClean string
	if target != "" {
		targetClean = chatText(cmdutil.OneLine(target, 400))
	}
	var linesBuf [6]string
	var lines []string
	if item.ToolStatus == protocol.ToolCallFailed && d.Output != "" {
		lines = failedToolOutputLinesInto(d.Output, &linesBuf)
	}
	var lineBuf strings.Builder
	lineEst := len(mark) + 1 + len(c.styles.titlePre) + len(label) + len(c.styles.titleSuf)
	if targetClean != "" {
		lineEst += 2 + len(targetClean)
	}
	if len(lines) > 0 {
		lineEst += len(lines) * (len(c.styles.dimPre) + len(c.styles.dimSuf) + 64)
	}
	lineBuf.Grow(lineEst)
	// Mark is 1 cell ("●"); when label and target are plain ASCII, handle non-truncated and target-truncated headers without ansi.Truncate.
	prefixCols := 2 + len(label)
	if targetClean != "" {
		prefixCols += 2
	}
	visLen := prefixCols + len(targetClean)
	asciiOK := isPlainASCII(label) && isPlainASCII(targetClean)
	if asciiOK && visLen <= w {
		lineBuf.WriteString(mark)
		lineBuf.WriteByte(' ')
		writeStyledSingleLine(&lineBuf, c.styles.titlePre, c.styles.titleSuf, label, c.styles.title)
		if targetClean != "" {
			lineBuf.WriteString("  ")
			lineBuf.WriteString(targetClean)
		}
	} else if asciiOK && targetClean != "" && prefixCols < w {
		lineBuf.WriteString(mark)
		lineBuf.WriteByte(' ')
		writeStyledSingleLine(&lineBuf, c.styles.titlePre, c.styles.titleSuf, label, c.styles.title)
		lineBuf.WriteString("  ")
		if keep := w - 1 - prefixCols; keep > 0 {
			lineBuf.WriteString(targetClean[:keep])
		}
		lineBuf.WriteString("…")
	} else {
		var hdr strings.Builder
		hdr.Grow(len(mark) + 1 + len(c.styles.titlePre) + len(label) + len(c.styles.titleSuf) + 2 + len(targetClean))
		hdr.WriteString(mark)
		hdr.WriteByte(' ')
		writeStyledSingleLine(&hdr, c.styles.titlePre, c.styles.titleSuf, label, c.styles.title)
		if targetClean != "" {
			hdr.WriteString("  ")
			hdr.WriteString(targetClean)
		}
		lineBuf.WriteString(ansi.Truncate(hdr.String(), w, "…"))
	}
	for _, l := range lines {
		lineBuf.WriteByte('\n')
		if len(l)+2 <= w && isPlainASCII(l) {
			lineBuf.WriteString(c.styles.dimPre)
			lineBuf.WriteString("  ")
			lineBuf.WriteString(l)
			lineBuf.WriteString(c.styles.dimSuf)
			continue
		}
		if w >= 3 && isPlainASCII(l) {
			lineBuf.WriteString(c.styles.dimPre)
			lineBuf.WriteString("  ")
			lineBuf.WriteString(l[:w-3])
			lineBuf.WriteString("…")
			lineBuf.WriteString(c.styles.dimSuf)
			continue
		}
		outLine := ansi.Truncate("  "+l, w, "…")
		writeStyledSingleLine(&lineBuf, c.styles.dimPre, c.styles.dimSuf, outLine, c.styles.dim)
	}
	return lineBuf.String()
}

func isPlainASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] >= 0x7f {
			return false
		}
	}
	return true
}

// failedToolOutputLines returns up to the first 5 trimmed lines of failed tool output (plus a trailing "…" when more non-empty content follows), avoiding scanning and copying the full output when no escape sequences are present.
func failedToolOutputLines(raw string) []string {
	var buf [6]string
	lines := failedToolOutputLinesInto(raw, &buf)
	if len(lines) == 0 {
		return nil
	}
	out := make([]string, len(lines))
	copy(out, lines)
	return out
}

func appendSplitLines(dst []string, s string, maxLines int) []string {
	for {
		if len(dst) == maxLines-1 {
			return append(dst, s)
		}
		nl := strings.IndexByte(s, '\n')
		if nl < 0 {
			return append(dst, s)
		}
		dst = append(dst, s[:nl])
		s = s[nl+1:]
	}
}

func failedToolOutputLinesInto(raw string, dst *[6]string) []string {
	// Only take the fast bounded prefix path when there are no escape sequences that could span lines or erase content.
	if strings.IndexByte(raw, '\x1b') < 0 && strings.IndexByte(raw, 0xc2) < 0 {
		start := 0
		for start < len(raw) {
			c := raw[start]
			if c <= 0x20 || c == 0x7f {
				start++
				continue
			}
			if c >= utf8.RuneSelf {
				// Non-ASCII leading rune might be a Unicode space; fall back to full path.
				goto fullPath
			}
			break
		}
		if start == len(raw) {
			return nil
		}
		// Find up to 5 newlines starting from start.
		pos := start
		newlines := 0
		fifthNL := -1
		for newlines < 5 {
			rel := strings.IndexByte(raw[pos:], '\n')
			if rel < 0 {
				break
			}
			newlines++
			pos += rel
			if newlines == 5 {
				fifthNL = pos
				break
			}
			pos++
		}
		if fifthNL >= 0 {
			// Check whether any non-space, non-control content exists after the 5th newline.
			more := false
			for i := fifthNL + 1; i < len(raw); i++ {
				c := raw[i]
				if c <= 0x20 || c == 0x7f {
					continue
				}
				if c >= utf8.RuneSelf {
					goto fullPath
				}
				more = true
				break
			}
			if more {
				head := chatText(raw[start:fifthNL])
				out := appendSplitLines(dst[:0], head, 5)
				return append(out, "…")
			}
			// Nothing non-whitespace after the 5th newline; trim the prefix only.
			raw = raw[start:fifthNL]
		} else {
			raw = raw[start:]
		}
		// Trim trailing ASCII whitespace/controls before calling chatText.
		end := len(raw)
		for end > 0 {
			c := raw[end-1]
			if c <= 0x20 || c == 0x7f {
				end--
				continue
			}
			if c >= utf8.RuneSelf {
				goto fullPath
			}
			break
		}
		if end == 0 {
			return nil
		}
		return appendSplitLines(dst[:0], chatText(raw[:end]), 6)
	}

fullPath:
	out := strings.TrimSpace(chatText(raw))
	if out == "" {
		return nil
	}
	lines := appendSplitLines(dst[:0], out, 6)
	if len(lines) > 5 {
		lines[5] = "…"
	}
	return lines
}

func indent(s, first, rest string) string {
	return first + strings.ReplaceAll(s, "\n", "\n"+rest)
}

func (c *chat) View() tea.View {
	if c.quitting || !c.started {
		return tea.NewView("")
	}
	box := c.input.View()
	cursor := c.input.Cursor()
	if c.secret() && !c.prompt.typed {
		// A password is not shown while it is typed.
		n := utf8.RuneCountInString(c.input.Value())
		box = c.styles.accent.Render("› ") + strings.Repeat("•", min(n, c.width-3))
		cursor = tea.NewCursor(2+min(n, c.width-3), 0)
	}
	var stBuf [384]byte
	stBytes, stNewlines := c.appendStatus(stBuf[:0])
	var aboveBuf [4]string
	above := aboveBuf[:0]
	if p := c.promptView(); p != "" {
		above = append(above, p, "")
	}
	for _, q := range c.session.QueuedMessages {
		above = append(above, c.styles.dim.Render(ansi.Truncate("Waits: "+chatText(cmdutil.OneLine(q.Text, 300)), c.width, "…")))
	}
	if c.notice != "" {
		above = append(above, c.styles.bad.Render(ansi.Truncate(chatText(cmdutil.OneLine(c.notice, 400)), c.width, "…")))
	}
	rest := ""
	if len(above) == 1 {
		rest = above[0]
	} else if len(above) > 1 {
		rest = strings.Join(above, "\n")
	}
	// Height of strings.Join([]string{box, st}, "\n") is (count(box,'\n')+1) + (count(st,'\n')+1).
	used := strings.Count(box, "\n") + stNewlines + 3
	if rest != "" {
		used += strings.Count(rest, "\n") + 1
	}
	room := max(1, c.height-used-1)
	var partsBuf [8]string
	parts := c.liveParts(partsBuf[:0])
	var live string
	directParts := false
	liveBytes := 0
	liveNewlines := 0
	if len(parts) == 1 {
		live = lastLines(parts[0], room)
		liveBytes = len(live)
		if live != "" {
			liveNewlines = strings.Count(live, "\n")
		}
	} else if len(parts) > 1 {
		totalNewlines := (len(parts) - 1) * 2
		totalBytes := (len(parts) - 1) * 2
		for _, p := range parts {
			totalNewlines += strings.Count(p, "\n")
			totalBytes += len(p)
		}
		if totalNewlines+1 <= room {
			directParts = true
			liveBytes = totalBytes
			liveNewlines = totalNewlines
		} else {
			live = lastLines(strings.Join(parts, "\n\n"), room)
			liveBytes = len(live)
			if live != "" {
				liveNewlines = strings.Count(live, "\n")
			}
		}
	}
	var b strings.Builder
	est := len(box) + 1 + len(stBytes)
	if directParts || live != "" {
		est += liveBytes + 2
	}
	if rest != "" {
		est += len(rest) + 1
	}
	b.Grow(est)
	topLines := 0
	if directParts {
		for i, p := range parts {
			if i > 0 {
				b.WriteString("\n\n")
			}
			b.WriteString(p)
		}
		b.WriteString("\n\n")
		topLines += liveNewlines + 2
	} else if live != "" {
		b.WriteString(live)
		b.WriteString("\n\n")
		topLines += liveNewlines + 2
	}
	if rest != "" {
		b.WriteString(rest)
		b.WriteByte('\n')
		topLines += strings.Count(rest, "\n") + 1
	}
	b.WriteString(box)
	b.WriteByte('\n')
	b.Write(stBytes)
	v := tea.NewView(b.String())
	if cursor != nil {
		if topLines > 0 {
			cursor.Y += topLines
		}
		v.Cursor = cursor
	}
	rawTitle := cmp.Or(c.session.Title, "Kaji")
	if rawTitle != c.windowTitleRaw {
		c.windowTitleRaw = rawTitle
		c.windowTitle = chatText(cmdutil.OneLine(rawTitle, 80))
	}
	v.WindowTitle = c.windowTitle
	return v
}

func (c *chat) secret() bool {
	return c.prompt != nil && c.prompt.question != nil && c.prompt.item < len(c.prompt.question.Questions) && c.prompt.question.Questions[c.prompt.item].Secret
}

func (c *chat) liveParts(dst []string) []string {
	for _, r := range c.live {
		var s string
		switch r.item.Type {
		case protocol.TimelineAssistantMessage:
			s = c.renderMarkdownCached(r)
		case protocol.TimelineReasoning:
			w := c.textWidth()
			if r.hasRendered && r.renderedText == r.text && r.renderedWidth == w {
				s = r.renderedOut
			} else {
				s = c.styles.dim.Render(lastLines(ansi.Wrap(strings.TrimSpace(chatText(r.text)), w, ""), 4))
				r.renderedText = r.text
				r.renderedOut = s
				r.renderedWidth = w
				r.hasRendered = true
			}
		default:
			s = c.render(r)
		}
		if s != "" {
			dst = append(dst, s)
		}
	}
	return dst
}

// liveView is what the session works on, the end of it when there is more than room for it.
func (c *chat) liveView(room int) string {
	if len(c.live) == 0 {
		return ""
	}
	var partsBuf [8]string
	parts := c.liveParts(partsBuf[:0])
	switch len(parts) {
	case 0:
		return ""
	case 1:
		return lastLines(parts[0], max(1, room))
	default:
		return lastLines(strings.Join(parts, "\n\n"), max(1, room))
	}
}

func lastLines(s string, n int) string {
	if n <= 0 {
		return ""
	}
	// Scan backward for the nth newline from the end without allocating a split slice.
	pos := len(s)
	for range n {
		idx := strings.LastIndexByte(s[:pos], '\n')
		if idx < 0 {
			return s
		}
		pos = idx
	}
	return s[pos+1:]
}

// promptLine is a title or a choice of a prompt on one line, so that no line break draws a choice that is not there.
func promptLine(s string) string {
	return cmdutil.Visible(cmdutil.OneLine(s, len(s)))
}

func (c *chat) promptView() string {
	p := c.prompt
	if p == nil {
		return ""
	}
	var b strings.Builder
	title := promptLine(p.title)
	if p.question != nil && len(p.question.Questions) > 1 {
		title = fmt.Sprintf("%d/%d  %s", p.item+1, len(p.question.Questions), title)
	}
	b.WriteString(c.styles.title.Render(ansi.Wrap(title, c.textWidth(), "")))
	if body := strings.TrimSpace(cmdutil.Visible(strings.ReplaceAll(p.body, "\t", " "))); body != "" {
		// What is allowed must be readable to its end, so a long command says that it goes on.
		lines := strings.Split(ansi.Wrap(body, c.textWidth()-2, ""), "\n")
		if room := max(3, c.height-len(p.choices)-8); len(lines) > room {
			lines = append(lines[:room], fmt.Sprintf("… %d more lines, see kaji permit ls --json", len(lines)-room))
		}
		b.WriteString("\n" + indent(strings.Join(lines, "\n"), "  ", "  "))
	}
	for i, o := range p.choices {
		mark := "  "
		if i == p.cursor {
			mark = c.styles.accent.Render("❯ ")
		}
		label := fmt.Sprintf("%d. ", i+1)
		if p.several {
			box := "[ ] "
			if p.picked[i] {
				box = "[x] "
			}
			label += box
		}
		label += promptLine(o.label)
		if i == p.cursor {
			label = c.styles.accent.Render(label)
		}
		if o.detail != "" {
			label += c.styles.dim.Render("  " + chatText(cmdutil.OneLine(o.detail, 300)))
		}
		b.WriteString("\n" + mark + ansi.Truncate(label, max(10, c.width-3), "…"))
	}
	return b.String()
}

// appendRoundedSeconds formats a positive whole-second duration identically to time.Duration.String() without allocating.
func appendRoundedSeconds(dst []byte, d time.Duration) []byte {
	sec := int64(d / time.Second)
	h := sec / 3600
	m := (sec % 3600) / 60
	s := sec % 60
	if h > 0 {
		dst = appendInt64(dst, h)
		dst = append(dst, 'h')
		dst = appendInt64(dst, m)
		dst = append(dst, 'm')
		dst = appendInt64(dst, s)
		return append(dst, 's')
	}
	if m > 0 {
		dst = appendInt64(dst, m)
		dst = append(dst, 'm')
		dst = appendInt64(dst, s)
		return append(dst, 's')
	}
	dst = appendInt64(dst, s)
	return append(dst, 's')
}

func appendInt64(dst []byte, v int64) []byte {
	if v == 0 {
		return append(dst, '0')
	}
	var digits [20]byte
	i := len(digits)
	for v > 0 {
		i--
		digits[i] = byte('0' + v%10)
		v /= 10
	}
	return append(dst, digits[i:]...)
}

// status is the line below the message box: what the session does and which keys count now.
func (c *chat) status() string {
	var buf [384]byte
	out, _ := c.appendStatus(buf[:0])
	return string(out)
}

func (c *chat) appendStatus(dst []byte) ([]byte, int) {
	modelOrProv := chatText(cmp.Or(c.session.Model, c.session.Provider))
	mode := chatText(c.session.Mode)
	running := c.session.Status == protocol.SessionStatusRunning
	state, keys := "", "Enter sends · Ctrl+C leaves"
	var elapsedBuf [24]byte
	var elapsed []byte
	switch {
	case c.lost:
		state, keys = "no connection, trying again", "Ctrl+C leaves"
	case c.prompt != nil:
		state, keys = "waits for you", "↑↓ or a number, then Enter"
		switch p := c.prompt; {
		case c.writing() && (!p.own || p.typed):
			keys = "Enter sends the message"
		case p.several:
			keys = "Space chooses · Enter answers"
		case len(p.choices) == 0:
			keys = "Enter answers"
		case p.own && p.question.Kind == planQuestion:
			keys += " · or type what to change"
		case p.own:
			keys += " · or type your answer"
		}
	case running && !c.stopAt.IsZero() && c.now().Sub(c.stopAt) <= chatStopWindow:
		state, keys = "working", "Esc again stops the session"
	case running:
		state, keys = "working", "Esc stops · Ctrl+C leaves"
		if t := c.session.TurnStartedAt; t != nil {
			if d := c.now().Sub(*t).Round(time.Second); d > 0 {
				elapsed = appendRoundedSeconds(elapsedBuf[:0], d)
			}
		}
	case c.session.Status == protocol.SessionStatusError:
		state = "failed"
	case c.session.WaitingOn != nil:
		state = "waits for others"
	}
	var rawBuf [256]byte
	raw := rawBuf[:0]
	addSep := func() {
		if len(raw) > 0 {
			raw = append(raw, "   "...)
		}
	}
	if state != "" {
		raw = append(raw, state...)
		if len(elapsed) > 0 {
			raw = append(raw, ' ')
			raw = append(raw, elapsed...)
		}
	}
	if modelOrProv != "" || mode != "" {
		addSep()
		if modelOrProv != "" && mode != "" {
			raw = append(raw, modelOrProv...)
			raw = append(raw, " · "...)
			raw = append(raw, mode...)
		} else if modelOrProv != "" {
			raw = append(raw, modelOrProv...)
		} else {
			raw = append(raw, mode...)
		}
	}
	if keys != "" {
		addSep()
		raw = append(raw, keys...)
	}
	// Fast path: raw fits within c.width (measuring display columns: "·" is 2 UTF-8 bytes / 1 col, "↑"/"↓" are 3 bytes / 1 col).
	if rawFitsSingleLine(raw, c.width) {
		dst = append(dst, c.styles.dimPre...)
		dst = append(dst, raw...)
		dst = append(dst, c.styles.dimSuf...)
		return dst, 0
	}
	rendered := renderStyledSingleLine(c.styles.dimPre, c.styles.dimSuf, truncateFast(string(raw), c.width, "…"), c.styles.dim)
	dst = append(dst, rendered...)
	return dst, strings.Count(rendered, "\n")
}

// rawFitsSingleLine reports whether raw is a non-empty single-line string whose terminal width is at most width, handling ASCII plus the 1-cell symbols used in status ("·", "↑", "↓").
func rawFitsSingleLine(raw []byte, width int) bool {
	if len(raw) == 0 || width <= 0 {
		return false
	}
	cols := 0
	for i := 0; i < len(raw); {
		c := raw[i]
		if c >= 0x20 && c < 0x7f {
			cols++
			if cols > width {
				return false
			}
			i++
			continue
		}
		// U+00B7 MIDDLE DOT ("·"): C2 B7 -> 1 cell.
		if c == 0xc2 && i+1 < len(raw) && raw[i+1] == 0xb7 {
			cols++
			if cols > width {
				return false
			}
			i += 2
			continue
		}
		// U+2191 UPWARDS ARROW ("↑"): E2 86 91, U+2193 DOWNWARDS ARROW ("↓"): E2 86 93 -> 1 cell.
		if c == 0xe2 && i+2 < len(raw) && raw[i+1] == 0x86 && (raw[i+2] == 0x91 || raw[i+2] == 0x93) {
			cols++
			if cols > width {
				return false
			}
			i += 3
			continue
		}
		return false
	}
	return true
}
