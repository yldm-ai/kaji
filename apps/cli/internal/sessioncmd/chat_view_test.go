//go:build !js

package sessioncmd

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// escapeReferences are escape sequences and control characters whose characters that begin or end them are written as character references, which are plain text until Markdown is rendered. The text they would put into the clipboard is "harmless".
var escapeReferences = map[string]string{
	"clipboard":             "&#27;]52;c;aGFybWxlc3M=&#7;",
	"clipboard, ends in ST": "&#x1B;]52;c;aGFybWxlc3M=&#x1b;&#92;",
	"title":                 "&#27;]0;harmless&#7;",
	"clear the screen":      "&#x1b;[2J",
	"cursor":                "&#0027;[1A&#13;",
	"one character C1":      "&#155;2J",
	"C1 clipboard":          "&#x9d;52;c;aGFybWxlc3M=&#x9c;",
	"device control":        "&#27;P+q544e&#27;&#92;",
	"bell and backspace":    "&#7;&#8;&#127;",
}

// markdownPlaces are the places of a Markdown text where a reference can stand.
var markdownPlaces = map[string]string{
	"text":           "before %s after",
	"heading":        "## before %s after",
	"emphasis":       "before **%s** and *%[1]s* after",
	"code":           "before `%s` after",
	"code block":     "```\n%s\n```",
	"code with name": "```go %s\nx := 1\n```",
	"table":          "| one | two |\n| --- | --- |\n| %s | `%[1]s` |",
	"table heading":  "| %s | two |\n| --- | --- |\n| a | b |",
	"link text":      "[before %s after](https://example.com/a)",
	"link address":   "[a link](https://example.com/%s)",
	"link title":     "[a link](https://example.com/a \"%s\")",
	"autolink":       "<https://example.com/%s>",
	"image":          "![before %s after](https://example.com/a.png)",
	"image address":  "![a picture](https://example.com/%s.png)",
	"reference":      "[a link][x]\n\n[x]: https://example.com/%s \"%[1]s\"",
	"strikethrough":  "before ~~%s~~ after",
	"list":           "- before %s after\n  1. nested %[1]s",
	"task":           "- [ ] before %s after",
	"quote":          "> before %s after",
	"HTML":           "before <b title=\"%s\">%[1]s</b> after",
	"HTML block":     "<div>\n%s\n</div>",
}

var (
	sgr = regexp.MustCompile(`^\x1b\[[0-9;:]*m`)
	// hyperlink is OSC 8 with an address that holds no control character, or none to end a link.
	hyperlink = regexp.MustCompile(`^\x1b\]8;[^\x00-\x1f\x7f-\x{9f};]*;[^\x00-\x1f\x7f-\x{9f}]*(?:\x07|\x1b\\)`)
)

// drivesTerminal returns the first thing in rendered text that does more to a terminal than colors and links, or "". It does not use the library that the chat filters with.
func drivesTerminal(s string) string {
	for i := 0; i < len(s); {
		if seq := sgr.FindString(s[i:]); seq != "" {
			i += len(seq)
			continue
		}
		if seq := hyperlink.FindString(s[i:]); seq != "" {
			i += len(seq)
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		if unicode.IsControl(r) && r != '\n' || r == utf8.RuneError && size == 1 {
			return fmt.Sprintf("%q", s[i:min(len(s), i+24)])
		}
		i += size
	}
	return ""
}

func TestDrivesTerminal(t *testing.T) {
	for s, drives := range map[string]bool{
		"plain\n日本語 ✳":                                              false,
		"\x1b[1;38;5;39mcolor\x1b[0m\x1b[m":                         false,
		"\x1b]8;;https://example.com/a\x07link\x1b]8;;\x07":         false,
		"\x1b]8;id=1;https://example.com/a\x1b\\link\x1b]8;;\x1b\\": false,
		"\x1b]52;c;aGFybWxlc3M=\x07":                                true,
		"\x1b]8;;https://example.com/\x1b[2J\x07":                   true,
		"\x1b]8;;https://example.com/\u009b2J\x07":                  true,
		"\x1b[2J":  true,
		"\u009b2J": true,
		"\x9b2J":   true,
		"a\x07":    true,
		"a\r":      true,
		"a\x7f":    true,
	} {
		if got := drivesTerminal(s); (got != "") != drives {
			t.Errorf("%q drives a terminal with %q, want %v", s, got, drives)
		}
	}
}

// TestChatMarkdownReferencesDriveNoTerminal renders character references, which pass the filter for control characters because they are none until the Markdown is rendered (GHSA-7r69-2j7x-frmh).
func TestChatMarkdownReferencesDriveNoTerminal(t *testing.T) {
	for _, dark := range []bool{true, false} {
		m := newChatMarkdown(80, dark)
		for place, format := range markdownPlaces {
			for name, reference := range escapeReferences {
				t.Run(fmt.Sprintf("dark %v/%s/%s", dark, place, name), func(t *testing.T) {
					if got := drivesTerminal(m.render(fmt.Sprintf(format, reference))); got != "" {
						t.Errorf("the rendered text drives the terminal with %s", got)
					}
				})
			}
		}
	}
}

// terminalOutput takes the output of a program while the test reads it.
type terminalOutput struct {
	mu  sync.Mutex
	got strings.Builder
}

func (o *terminalOutput) Write(b []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.got.Write(b)
}

func (o *terminalOutput) text() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.got.String()
}

// TestChatPrintsNoReferencesAsSequences runs the chat in its program with a buffer as the terminal: Bubble Tea writes what it prints above the view as it is, and for a terminal with fewer colors only these are changed. Without a color profile the buffer would count as no terminal, for which the chat takes every sequence out.
func TestChatPrintsNoReferencesAsSequences(t *testing.T) {
	for _, profile := range []colorprofile.Profile{colorprofile.TrueColor, colorprofile.ANSI256, colorprofile.ANSI} {
		t.Run(profile.String(), func(t *testing.T) {
			out := &terminalOutput{}
			c := newChat(&chatHost{}, protocol.SessionSnapshot{ID: "s1", Title: "T", Status: protocol.SessionStatusIdle}, []protocol.TimelineRow{
				chatText1(1, protocol.TimelineAssistantMessage, "first &#27;]52;c;aGFybWxlc3M=&#7; &#27;]0;harmless&#7; last", false),
			})
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			p := tea.NewProgram(c, tea.WithContext(ctx), tea.WithInput(nil), tea.WithOutput(out), tea.WithWindowSize(80, 24), tea.WithColorProfile(profile), tea.WithoutSignals())
			ended := make(chan error, 1)
			go func() {
				_, err := p.Run()
				ended <- err
			}()
			for !strings.Contains(out.text(), "last") && ctx.Err() == nil {
				time.Sleep(5 * time.Millisecond)
			}
			p.Quit()
			if err := <-ended; err != nil {
				t.Fatal(err)
			}
			got := out.text()
			if !strings.Contains(got, "first") || !strings.Contains(got, "last") {
				t.Fatalf("the message is not printed: %q", got)
			}
			for _, seq := range []string{"\x1b]52;", "\x1b]0;harmless"} {
				if strings.Contains(got, seq) {
					t.Errorf("the terminal gets %q", seq)
				}
			}
		})
	}
}
