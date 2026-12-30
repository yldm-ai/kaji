// Package changelog carries the app's release notes, embedded at build time, and parses them into releases for the what's-new sheet (Paseo changelog/internal/parse-changelog.ts).
package changelog

import (
	"embed"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
)

//go:embed CHANGELOG.md changelog.d
var files embed.FS

// Section is a "###" heading and the markdown under it.
type Section struct {
	Title string
	Body  string
}

// Entries counts the list items of the section.
func (s Section) Entries() int {
	n := 0
	for line := range strings.SplitSeq(s.Body, "\n") {
		if strings.HasPrefix(line, "- ") {
			n++
		}
	}
	return n
}

// Release is a "##" heading: its version, the date after it, the markdown before its first section and its sections.
type Release struct {
	Version    string
	Date       string
	Highlights string
	Sections   []Section
}

var (
	fenceOpen    = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile("^\\s*(`{3,}|~{3,})") })
	markdownLink = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(`\[([^\]]*)\]\([^)]*\)`) })
	dashedDate   = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(`^(.*?)\s+[-–—]\s+(.+)$`) })
	parenDate    = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(`^(.*?)\s*\((.+)\)$`) })

	embeddedOnce     sync.Once
	embeddedReleases []Release
	embeddedLatest   string
)

func loadEmbedded() {
	embeddedOnce.Do(func() {
		source, err := Collect(files)
		if err != nil {
			panic(err) // the files are part of the program
		}
		embeddedReleases = Parse(source)
		if len(embeddedReleases) > 0 {
			embeddedLatest = embeddedReleases[0].Version
		}
	})
}

// Releases returns the embedded changelog's releases, newest first as the document lists them.
func Releases() []Release {
	loadEmbedded()
	return slices.Clone(embeddedReleases)
}

// Latest returns the newest release's version, or "" when there is none.
func Latest() string {
	loadEmbedded()
	return embeddedLatest
}

func flushBody(doc string, cur *Release, hasSec *bool, sec *Section, bodyStart, bodyEnd *int, bodyHasCR *bool) {
	var body string
	if *bodyStart >= 0 && *bodyEnd >= *bodyStart {
		raw := doc[*bodyStart:*bodyEnd]
		if *bodyHasCR {
			raw = strings.ReplaceAll(raw, "\r\n", "\n")
		}
		body = strings.Trim(raw, "\n")
	}
	if *hasSec {
		sec.Body = body
		if cur.Sections == nil {
			cur.Sections = make([]Section, 0, 4)
		}
		cur.Sections = append(cur.Sections, *sec)
		*hasSec = false
		*sec = Section{}
	} else {
		cur.Highlights = body
	}
	*bodyStart, *bodyEnd, *bodyHasCR = -1, -1, false
}

func isRegexASCIIWS(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\f' || c == '\r'
}

// matchFenceOpen matches `^\s*(`{3,}|~{3,})` without regexp overhead.
func matchFenceOpen(line string) string {
	i := 0
	for i < len(line) && isRegexASCIIWS(line[i]) {
		i++
	}
	if i+3 > len(line) {
		return ""
	}
	ch := line[i]
	if ch != '`' && ch != '~' {
		return ""
	}
	start := i
	for i < len(line) && line[i] == ch {
		i++
	}
	if i-start < 3 {
		return ""
	}
	return line[start:i]
}

// splitDashedDate matches `^(.*?)\s+[-–—]\s+(.+)$` without regexp overhead.
func splitDashedDate(h string) (left, right string, ok bool) {
	n := len(h)
	for i := 0; i < n; {
		if !isRegexASCIIWS(h[i]) {
			i++
			continue
		}
		wsStart := i
		for i < n && isRegexASCIIWS(h[i]) {
			i++
		}
		if i >= n {
			break
		}
		dashEnd := -1
		if h[i] == '-' {
			dashEnd = i + 1
		} else if i+3 <= n && h[i] == 0xe2 && h[i+1] == 0x80 && (h[i+2] == 0x93 || h[i+2] == 0x94) {
			dashEnd = i + 3
		}
		if dashEnd < 0 || dashEnd >= n || !isRegexASCIIWS(h[dashEnd]) {
			continue
		}
		k := dashEnd + 1
		for k < n && isRegexASCIIWS(h[k]) {
			k++
		}
		if k < n {
			return h[:wsStart], strings.TrimSpace(h[k:]), true
		}
	}
	return "", "", false
}

// splitParenDate matches `^(.*?)\s*\((.+)\)$` when h ends with ')'.
func splitParenDate(h string) (left, right string, ok bool) {
	if len(h) < 3 || h[len(h)-1] != ')' {
		return "", "", false
	}
	open := strings.IndexByte(h, '(')
	if open < 0 || open+1 >= len(h)-1 {
		return "", "", false
	}
	leftEnd := open
	for leftEnd > 0 && isRegexASCIIWS(h[leftEnd-1]) {
		leftEnd--
	}
	return h[:leftEnd], strings.TrimSpace(h[open+1 : len(h)-1]), true
}

func headingMatch(line string, level int) (string, bool) {
	i := 0
	for i < 3 && i < len(line) && line[i] == ' ' {
		i++
	}
	if i+level > len(line) {
		return "", false
	}
	for range level {
		if line[i] != '#' {
			return "", false
		}
		i++
	}
	if i == len(line) {
		return "", true
	}
	if line[i] != ' ' && line[i] != '\t' {
		return "", false
	}
	for i < len(line) && (line[i] == ' ' || line[i] == '\t') {
		i++
	}
	end := len(line)
	for end > i && (line[end-1] == ' ' || line[end-1] == '\t') {
		end--
	}
	return line[i:end], true
}

// Parse reads a CHANGELOG.md: a "##" heading starts a release and a "###" heading a section in it; everything else is carried through verbatim. Fenced code is tracked so a heading-like line inside it stays text.
func Parse(doc string) []Release {
	return parseDoc(doc, false)
}

func parseDoc(doc string, startInRelease bool) []Release {
	out := make([]Release, 0, 4)
	hasCur := startInRelease
	var cur Release
	hasSec := false
	var sec Section
	fence := ""
	bodyStart := -1
	bodyEnd := -1
	bodyHasCR := false

	pos := 0
	for {
		nl := strings.IndexByte(doc[pos:], '\n')
		var lineStart, lineEnd, nextPos int
		hasCR := false
		if nl < 0 {
			lineStart = pos
			lineEnd = len(doc)
			nextPos = len(doc) + 1
		} else {
			lineStart = pos
			lineEnd = pos + nl
			if lineEnd > lineStart && doc[lineEnd-1] == '\r' {
				lineEnd--
				hasCR = true
			}
			nextPos = pos + nl + 1
		}
		line := doc[lineStart:lineEnd]

		if fence != "" {
			if strings.HasPrefix(strings.TrimSpace(line), fence) {
				fence = ""
			}
			if bodyStart < 0 {
				bodyStart = lineStart
			}
			bodyEnd = lineEnd
			if hasCR {
				bodyHasCR = true
			}
		} else {
			// Fast pre-check: plain body lines cannot open a fence or heading.
			handled := false
			if len(line) > 0 {
				c0 := line[0]
				if c0 == '`' || c0 == '~' || ((c0 == ' ' || c0 == '\t' || c0 == '\f' || c0 == '\r') && (strings.IndexByte(line, '`') >= 0 || strings.IndexByte(line, '~') >= 0)) {
					if f := matchFenceOpen(line); f != "" {
						fence = f
						if bodyStart < 0 {
							bodyStart = lineStart
						}
						bodyEnd = lineEnd
						if hasCR {
							bodyHasCR = true
						}
						handled = true
					}
				}
				if !handled && (c0 == '#' || c0 == ' ') {
					if title, ok := headingMatch(line, 3); ok && hasCur {
						flushBody(doc, &cur, &hasSec, &sec, &bodyStart, &bodyEnd, &bodyHasCR)
						sec = Section{Title: strings.TrimSpace(title)}
						hasSec = true
						handled = true
					} else if heading, ok := headingMatch(line, 2); ok {
						if hasCur {
							flushBody(doc, &cur, &hasSec, &sec, &bodyStart, &bodyEnd, &bodyHasCR)
							out = append(out, cur)
						} else {
							bodyStart, bodyEnd, bodyHasCR = -1, -1, false
						}
						version, date := splitHeading(heading)
						cur = Release{Version: version, Date: date}
						hasCur = true
						handled = true
					}
				}
			}
			if !handled {
				if bodyStart < 0 {
					bodyStart = lineStart
				}
				bodyEnd = lineEnd
				if hasCR {
					bodyHasCR = true
				}
			}
		}

		if nl < 0 {
			break
		}
		pos = nextPos
	}
	if hasCur {
		flushBody(doc, &cur, &hasSec, &sec, &bodyStart, &bodyEnd, &bodyHasCR)
		out = append(out, cur)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func splitHeading(h string) (version, date string) {
	h = strings.TrimSpace(h)
	if strings.Contains(h, "](") {
		h = strings.TrimSpace(markdownLink().ReplaceAllString(h, "$1"))
	}
	if left, right, ok := splitDashedDate(h); ok {
		h, date = left, right
	} else if left, right, ok := splitParenDate(h); ok {
		h, date = left, right
	}
	h = strings.TrimSpace(h)
	h = strings.TrimSuffix(strings.TrimPrefix(h, "["), "]")
	if len(h) > 1 && (h[0] == 'v' || h[0] == 'V') && h[1] >= '0' && h[1] <= '9' {
		h = h[1:]
	}
	return h, date
}

// NewerThan reports whether version a is newer than b, comparing dotted numeric parts; an empty b is older than anything.
func NewerThan(a, b string) bool {
	if b == "" {
		return a != ""
	}
	for a != "" || b != "" {
		var pa, pb string
		if i := strings.IndexByte(a, '.'); i >= 0 {
			pa, a = a[:i], a[i+1:]
		} else {
			pa, a = a, ""
		}
		if i := strings.IndexByte(b, '.'); i >= 0 {
			pb, b = b[:i], b[i+1:]
		} else {
			pb, b = b, ""
		}
		x, y := leadingInt(pa), leadingInt(pb)
		if x != y {
			return x > y
		}
	}
	return false
}

func leadingInt(s string) int {
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	if i == 0 {
		return 0
	}
	n, _ := strconv.Atoi(s[:i])
	return n
}
