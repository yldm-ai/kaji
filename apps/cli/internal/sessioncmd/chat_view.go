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
}

func (c *chat) restyle() {
	plain := lipgloss.NewStyle()
	c.styles = chatStyles{
		title:  plain.Bold(true),
		user:   plain.Bold(true).Foreground(lipgloss.Color("6")),
		dim:    plain.Faint(true),
		good:   plain.Foreground(lipgloss.Color("2")),
		bad:    plain.Foreground(lipgloss.Color("1")),
		accent: plain.Foreground(lipgloss.Color("6")),
	}
	in := textarea.DefaultStyles(c.dark)
	in.Focused.CursorLine = plain
	in.Focused.Prompt = c.styles.accent
	in.Focused.Placeholder = c.styles.dim
	c.input.SetStyles(in)
	// The terminal's own cursor stands in the text, which is where an input method opens its list.
	c.input.SetVirtualCursor(false)
	c.markdown = newChatMarkdown(c.textWidth(), c.dark)
}

func (c *chat) textWidth() int { return max(20, min(c.width, 110)) }

// chatText makes text of a session safe to show: an escape sequence in what a tool or a page wrote must not move the cursor, change the title or fill the clipboard of the terminal.
func chatText(s string) string {
	clean := true
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 0x20 && c < 0x7f) || c == '\n' {
			continue
		}
		clean = false
		break
	}
	if clean {
		return s
	}
	if strings.IndexByte(s, '\x1b') >= 0 || strings.IndexByte(s, 0x9b) >= 0 {
		s = ansi.Strip(s)
	}
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n':
			return r
		case r == '\t':
			return ' '
		case unicode.IsControl(r):
			return -1
		}
		return r
	}, s)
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
	return &chatMarkdown{width: width, r: r}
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

func (c *chat) renderMarkdownCached(r *chatRow) string {
	w := c.textWidth()
	if r.hasRendered && r.renderedText == r.text && r.renderedWidth == w && r.renderedDark == c.dark {
		return r.renderedOut
	}
	out := c.markdown.render(r.text)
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
		if strings.TrimSpace(chatText(r.text)) == "" {
			return ""
		}
		return c.renderMarkdownCached(r)
	}
	text := strings.TrimSpace(chatText(r.text))
	wrap := func(s string) string { return ansi.Wrap(s, c.textWidth(), "") }
	switch r.item.Type {
	case protocol.TimelineUserMessage:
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
	mark := c.styles.accent.Render("●")
	switch item.ToolStatus {
	case protocol.ToolCallCompleted:
		mark = c.styles.good.Render("●")
	case protocol.ToolCallFailed, protocol.ToolCallCanceled:
		mark = c.styles.bad.Render("●")
	}
	line := mark + " " + c.styles.title.Render(chatText(protocol.ToolLabel(cmp.Or(item.ToolName, "tool"))))
	d := item.Detail
	if d == nil {
		return line
	}
	if target := cmdutil.FirstNonEmpty(d.Command, d.FilePath, d.Query, d.URL, d.Description); target != "" {
		line += "  " + chatText(cmdutil.OneLine(target, 400))
	}
	line = ansi.Truncate(line, c.textWidth(), "…")
	if item.ToolStatus == protocol.ToolCallFailed && d.Output != "" {
		if lines := failedToolOutputLines(d.Output); len(lines) > 0 {
			var b strings.Builder
			b.Grow(len(line) + len(lines)*64)
			b.WriteString(line)
			w := c.textWidth()
			for _, l := range lines {
				b.WriteByte('\n')
				b.WriteString(c.styles.dim.Render(ansi.Truncate("  "+l, w, "…")))
			}
			return b.String()
		}
	}
	return line
}

// failedToolOutputLines returns up to the first 5 trimmed lines of failed tool output (plus a trailing "…" when more non-empty content follows), avoiding scanning and copying the full output when no escape sequences are present.
func failedToolOutputLines(raw string) []string {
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
				out := make([]string, 0, 6)
				out = append(out, strings.Split(head, "\n")...)
				out = append(out, "…")
				return out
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
		return strings.Split(chatText(raw[:end]), "\n")
	}

fullPath:
	out := strings.TrimSpace(chatText(raw))
	if out == "" {
		return nil
	}
	lines := strings.SplitN(out, "\n", 6)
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
	below := []string{box, c.status()}
	var above []string
	if p := c.promptView(); p != "" {
		above = append(above, p, "")
	}
	for _, q := range c.session.QueuedMessages {
		above = append(above, c.styles.dim.Render(ansi.Truncate("Waits: "+chatText(cmdutil.OneLine(q.Text, 300)), c.width, "…")))
	}
	if c.notice != "" {
		above = append(above, c.styles.bad.Render(ansi.Truncate(chatText(cmdutil.OneLine(c.notice, 400)), c.width, "…")))
	}
	rest := strings.Join(above, "\n")
	used := lipgloss.Height(strings.Join(below, "\n")) + 1
	if rest != "" {
		used += lipgloss.Height(rest)
	}
	var parts []string
	if live := c.liveView(c.height - used - 1); live != "" {
		parts = append(parts, live, "")
	}
	if rest != "" {
		parts = append(parts, rest)
	}
	top := strings.Join(parts, "\n")
	v := tea.NewView(strings.Join(append(parts, below...), "\n"))
	if cursor != nil {
		if top != "" {
			cursor.Y += lipgloss.Height(top)
		}
		v.Cursor = cursor
	}
	v.WindowTitle = chatText(cmdutil.OneLine(cmp.Or(c.session.Title, "Kaji"), 80))
	return v
}

func (c *chat) secret() bool {
	return c.prompt != nil && c.prompt.question != nil && c.prompt.item < len(c.prompt.question.Questions) && c.prompt.question.Questions[c.prompt.item].Secret
}

// liveView is what the session works on, the end of it when there is more than room for it.
func (c *chat) liveView(room int) string {
	if len(c.live) == 0 {
		return ""
	}
	var parts []string
	if len(c.live) > 1 {
		parts = make([]string, 0, len(c.live))
	}
	for _, r := range c.live {
		var s string
		switch r.item.Type {
		case protocol.TimelineAssistantMessage:
			s = c.renderMarkdownCached(r)
		case protocol.TimelineReasoning:
			s = c.styles.dim.Render(lastLines(ansi.Wrap(strings.TrimSpace(chatText(r.text)), c.textWidth(), ""), 4))
		default:
			s = c.render(r)
		}
		if s != "" {
			if len(c.live) == 1 {
				return lastLines(s, max(1, room))
			}
			parts = append(parts, s)
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return lastLines(strings.Join(parts, "\n\n"), max(1, room))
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

// status is the line below the message box: what the session does and which keys count now.
func (c *chat) status() string {
	modelOrProv := cmp.Or(c.session.Model, c.session.Provider)
	mode := c.session.Mode
	var left string
	switch {
	case modelOrProv != "" && mode != "":
		left = modelOrProv + " · " + mode
	case modelOrProv != "":
		left = modelOrProv
	default:
		left = mode
	}
	running := c.session.Status == protocol.SessionStatusRunning
	state, keys := "", "Enter sends · Ctrl+C leaves"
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
				state += " " + d.String()
			}
		}
	case c.session.Status == protocol.SessionStatusError:
		state = "failed"
	case c.session.WaitingOn != nil:
		state = "waits for others"
	}
	cleanLeft := chatText(left)
	var b strings.Builder
	b.Grow(len(state) + len(cleanLeft) + len(keys) + 6)
	writePart := func(p string) {
		if p == "" {
			return
		}
		if b.Len() > 0 {
			b.WriteString("   ")
		}
		b.WriteString(p)
	}
	writePart(state)
	writePart(cleanLeft)
	writePart(keys)
	return c.styles.dim.Render(ansi.Truncate(b.String(), c.width, "…"))
}
