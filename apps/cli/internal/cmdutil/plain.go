//go:build !js

package cmdutil

import (
	"bufio"
	"cmp"
	"io"
	"os"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
	"golang.org/x/term"
)

// PlainText takes escape sequences and control characters out of text that somebody else wrote, such as an agent, a page or the name of a session, and leaves line breaks and tabs. On a terminal they could write to the clipboard, change the title, or move the cursor and show something else than what is there. The structured formats keep the text as it is.
func PlainText(s string) string {
	first := firstDriveIndex(s)
	if first < 0 {
		return s
	}
	return stripDrivesFrom(s, first, false)
}

// PlainChunk is PlainText for a part of a text that is still being written. A sequence may go on in the next part, so only the characters that make it one are taken out.
func PlainChunk(s string) string {
	first := firstDriveIndex(s)
	if first < 0 {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	b.WriteString(s[:first])
	rest := s[first:]
	spanStart := 0
	for i := 0; i < len(rest); {
		c := rest[i]
		if (c >= 0x20 && c < 0x7f) || c == '\n' || c == '\t' {
			i++
			continue
		}
		if c < 0x20 || c == 0x7f {
			if i > spanStart {
				b.WriteString(rest[spanStart:i])
			}
			i++
			spanStart = i
			continue
		}
		if c == 0xc2 && i+1 < len(rest) && rest[i+1] >= 0x80 && rest[i+1] <= 0x9f {
			if i > spanStart {
				b.WriteString(rest[spanStart:i])
			}
			i += 2
			spanStart = i
			continue
		}
		i++
	}
	if spanStart < len(rest) {
		b.WriteString(rest[spanStart:])
	}
	return b.String()
}

func drives(r rune) bool { return r != '\n' && r != '\t' && unicode.IsControl(r) }

func firstDriveIndex(s string) int {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 0x20 && c != 0x7f && c != 0xc2 {
			continue
		}
		if c < 0x20 {
			if c != '\n' && c != '\t' {
				return i
			}
			continue
		}
		if c == 0x7f {
			return i
		}
		// Unicode C1 control characters U+0080..U+009F are UTF-8 encoded as 0xC2 0x80..0x9F.
		if i+1 < len(s) && s[i+1] >= 0x80 && s[i+1] <= 0x9f {
			return i
		}
	}
	return -1
}

func hasDrives(s string) bool {
	return firstDriveIndex(s) >= 0
}

// NeedsPlainTextBytes reports whether b contains any control character that PlainText would remove.
func NeedsPlainTextBytes(b []byte) bool {
	for i := 0; i < len(b); i++ {
		c := b[i]
		if c >= 0x20 && c != 0x7f && c != 0xc2 {
			continue
		}
		if c < 0x20 {
			if c != '\n' && c != '\t' {
				return true
			}
			continue
		}
		if c == 0x7f {
			return true
		}
		if i+1 < len(b) && b[i+1] >= 0x80 && b[i+1] <= 0x9f {
			return true
		}
	}
	return false
}

// ProgramOutput is the output of a program that ran elsewhere, for the output of this command. A terminal gets its colors and nothing else that drives it; a file or another program gets everything.
func ProgramOutput(s string) string { return outputFor(os.Stdout, s) }

// ProgramErrors is ProgramOutput for what goes to the standard error, such as an error that holds the output of a program that failed.
func ProgramErrors(s string) string { return outputFor(os.Stderr, s) }

// Stderr is the standard error for a notice or a warning with text of others in it, such as the error of one of several repositories. Each write goes through ProgramErrors, so it takes whole texts, as fmt.Fprint writes them.
var Stderr io.Writer = programErrors{}

type programErrors struct{}

func (programErrors) Write(b []byte) (int, error) {
	if _, err := os.Stderr.WriteString(ProgramErrors(string(b))); err != nil {
		return 0, err
	}
	return len(b), nil
}

func outputFor(out *os.File, s string) string {
	if !term.IsTerminal(int(out.Fd())) {
		return s
	}
	return colorsOnly(s) + colorsEnd(s)
}

// colorsEnd ends the colors that s may have begun.
func colorsEnd(s string) string {
	if strings.Contains(s, "\x1b[") {
		return "\x1b[0m"
	}
	return ""
}

// PrintForPeople runs print, which writes to os.Stdout for a person, as PrintOutput does.
func PrintForPeople(print func()) { forPeople(os.Stdout, print) }

// forPeople runs print, which writes to os.Stdout, and passes on to out what it writes.
//
// A terminal gets it without what would drive it beside colors: names, messages and output of others are in nearly everything this command prints.
//
// A file gets it as it is. Whether all of it arrives, as it does not on a full disk, is seen only here: fmt.Print tells nobody. A pipe is written to directly, because it is never full, and a signal ends this command when its reader is gone.
func forPeople(out *os.File, print func()) {
	if term.IsTerminal(int(out.Fd())) {
		filtered(out, print)
		return
	}
	if st, err := out.Stat(); err == nil && st.Mode()&(os.ModeNamedPipe|os.ModeSocket) != 0 {
		print()
		return
	}
	passedOn(print, func(r io.Reader) { _, _ = io.Copy(notedWriter{out}, r) })
}

func filtered(out io.Writer, print func()) {
	passedOn(print, func(r io.Reader) {
		noted := notedWriter{out}
		lines, end := bufio.NewReader(r), ""
		for {
			line, err := lines.ReadString('\n')
			end = cmp.Or(end, colorsEnd(line))
			_, _ = io.WriteString(noted, colorsOnly(line))
			if err != nil {
				_, _ = io.WriteString(noted, end)
				return
			}
		}
	})
}

// passedOn runs print with a pipe as os.Stdout, whose other end pass reads, and returns when pass is done with all of it.
func passedOn(print func(), pass func(io.Reader)) {
	r, w, err := os.Pipe()
	if err != nil {
		print()
		return
	}
	before := exchangeStdout(w)
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer r.Close()
		pass(r)
		// Without a reader print would wait for ever on what is left.
		_, _ = io.Copy(io.Discard, r)
	}()
	defer func() {
		exchangeStdout(before)
		_ = w.Close()
		<-done
	}()
	print()
}

// colorsOnly takes out everything that drives a terminal, except for colors.
func colorsOnly(s string) string {
	first := firstDriveIndex(s)
	if first < 0 {
		return s
	}
	return stripDrivesFrom(s, first, true)
}

func stripDrivesFrom(s string, first int, keepSGR bool) string {
	var b strings.Builder
	b.Grow(len(s))
	b.WriteString(s[:first])
	s = s[first:]
	var state byte
	for s != "" {
		if state == 0 {
			i := 0
			for i < len(s) {
				c := s[i]
				if (c >= 0x20 && c < 0x7f) || c == '\n' || c == '\t' {
					i++
					continue
				}
				// Valid 3-byte BMP UTF-8 sequences (excluding 0xE0 overlongs and 0xED surrogates) cannot be control characters or escape sequences.
				if c >= 0xE1 && c <= 0xEF && c != 0xED && i+2 < len(s) && s[i+1]&0xc0 == 0x80 && s[i+2]&0xc0 == 0x80 {
					i += 3
					continue
				}
				// Valid 2-byte UTF-8 sequences >= U+00A0 (excluding C1 controls U+0080..U+009F = 0xC2 0x80..0x9F).
				if c == 0xC2 && i+1 < len(s) && s[i+1] >= 0xA0 && s[i+1] <= 0xBF {
					i += 2
					continue
				}
				if c >= 0xC3 && c <= 0xDF && i+1 < len(s) && s[i+1]&0xc0 == 0x80 {
					i += 2
					continue
				}
				// Valid 4-byte UTF-8 sequences (e.g. emoji) cannot be control characters or escape sequences.
				if c >= 0xF0 && c <= 0xF4 {
					if r, sz := utf8.DecodeRuneInString(s[i:]); r != utf8.RuneError {
						i += sz
						continue
					}
				}
				break
			}
			if i > 0 {
				b.WriteString(s[:i])
				s = s[i:]
				if s == "" {
					break
				}
			}
		}
		seq, width, n, next := ansi.DecodeSequence(s, state, nil)
		if n <= 0 {
			break
		}
		if n > 2 && s[0] == '\x1b' && s[n-1] == 0x9c && s[n-2] != 0xc2 {
			n = stringEnd(s, n)
			seq = s[:n]
		}
		state, s = next, s[n:]
		switch {
		case width > 0, seq == "\n", seq == "\t":
			b.WriteString(seq)
		case keepSGR && len(seq) >= 3 && seq[0] == '\x1b' && seq[1] == '[' && seq[len(seq)-1] == 'm' && isSGRParams(seq[2:len(seq)-1]):
			b.WriteString(seq)
		case !hasDrives(seq):
			// Such as a mark that joins the letter before it.
			b.WriteString(seq)
		}
	}
	return b.String()
}

// stringEnd is the length of the title or other string that s begins with, whose first n bytes end within a character: the library ends a string at the byte 0x9c, which 本 and ✳ hold too.
func stringEnd(s string, n int) int {
	ends := "\x18\x1a\x1b\u009c"
	if ansi.HasOscPrefix(s) {
		ends += "\a"
	}
	i := strings.IndexAny(s[n:], ends)
	if i < 0 {
		return len(s)
	}
	n += i
	for _, end := range []string{"\x1b\\", "\u009c", "\a"} {
		if strings.HasPrefix(s[n:], end) {
			return n + len(end)
		}
	}
	return n
}

func isSGRParams(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < '0' || c > '9') && c != ';' && c != ':' {
			return false
		}
	}
	return true
}
