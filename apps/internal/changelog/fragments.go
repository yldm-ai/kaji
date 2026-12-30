package changelog

import (
	"errors"
	"io"
	"io/fs"
	"strings"
)

// FragmentDir is the folder in which every pull request leaves the news it brings, in a file of its own.
const FragmentDir = "changelog.d"

// Fragments lists the files of news in fsys by name, without the README that describes them.
func Fragments(fsys fs.FS) ([]string, error) {
	entries, err := fs.ReadDir(fsys, FragmentDir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		if name == "README.md" || !strings.HasSuffix(name, ".md") {
			continue
		}
		names = append(names, FragmentDir+"/"+name)
	}
	return names, nil
}

// Collect adds the news in the changelog.d of fsys to the newest release of its CHANGELOG.md and returns the document.
func Collect(fsys fs.FS) (string, error) {
	doc, err := fs.ReadFile(fsys, "CHANGELOG.md")
	if err != nil {
		return "", err
	}
	names, err := Fragments(fsys)
	if err != nil {
		return "", err
	}
	docStr := string(doc)
	if len(names) == 0 {
		return docStr, nil
	}

	// Locate the newest "##" release span in a single zero-alloc scan; lines before and after stay untouched.
	startByte, endByte := -1, len(docStr)
	pos := 0
	for {
		nl := strings.IndexByte(docStr[pos:], '\n')
		lineEnd := len(docStr)
		if nl >= 0 {
			lineEnd = pos + nl
		}
		line := docStr[pos:lineEnd]
		if _, ok := headingMatch(line, 2); ok {
			if startByte < 0 {
				startByte = pos
			} else {
				endByte = pos
				break
			}
		}
		if nl < 0 {
			break
		}
		pos = lineEnd + 1
	}
	if startByte < 0 {
		return docStr, nil
	}

	head := docStr[:startByte]
	var releaseText, tail string
	if endByte < len(docStr) {
		releaseText = docStr[startByte : endByte-1]
		tail = docStr[endByte-1:]
	} else {
		releaseText = docStr[startByte:]
	}

	// Index existing "###" sections in the newest release by byte offset without splitting releaseText.
	type existingSec struct {
		title      string
		startByte  int
		insertByte int
		extra      []string
	}
	var existing []existingSec
	sectionIndex := make(map[string]int, 16) // >= 0: existing[i], < 0: newSections[-i-1]
	firstLineEnd := strings.IndexByte(releaseText, '\n')
	if firstLineEnd < 0 {
		firstLineEnd = len(releaseText)
	}
	rpos := 0
	for {
		nl := strings.IndexByte(releaseText[rpos:], '\n')
		lineEnd := len(releaseText)
		if nl >= 0 {
			lineEnd = rpos + nl
		}
		if title, ok := headingMatch(releaseText[rpos:lineEnd], 3); ok {
			trimmed := strings.TrimSpace(title)
			idx := len(existing)
			existing = append(existing, existingSec{title: trimmed, startByte: rpos})
			if _, seen := sectionIndex[trimmed]; !seen {
				sectionIndex[trimmed] = idx
			}
		}
		if nl < 0 {
			break
		}
		rpos = lineEnd + 1
	}
	trimTrailingBlankLines := func(limit int) int {
		for limit > firstLineEnd {
			prevNL := strings.LastIndexByte(releaseText[:limit], '\n')
			if prevNL < firstLineEnd {
				break
			}
			if strings.TrimSpace(releaseText[prevNL+1:limit]) != "" {
				break
			}
			limit = prevNL
		}
		return limit
	}
	for i := range existing {
		secEnd := len(releaseText)
		if i+1 < len(existing) {
			secEnd = existing[i+1].startByte - 1
		}
		existing[i].insertByte = trimTrailingBlankLines(secEnd)
	}
	releaseInsertByte := trimTrailingBlankLines(len(releaseText))

	// Read all fragment files into a single contiguous arena so every parsed body aliases one string allocation.
	type fragSpan struct{ start, end int }
	spans := make([]fragSpan, 0, len(names))
	fragArena := make([]byte, 0, len(names)*224)
	for _, name := range names {
		f, err := fsys.Open(name)
		if err != nil {
			return "", err
		}
		start := len(fragArena)
		if fi, statErr := f.Stat(); statErr == nil && fi.Size() >= 0 {
			need := int(fi.Size())
			if cap(fragArena)-len(fragArena) < need {
				nextCap := max(cap(fragArena)*2, len(fragArena)+need)
				next := make([]byte, len(fragArena), nextCap)
				copy(next, fragArena)
				fragArena = next
			}
			dst := fragArena[start : start+need]
			n, rerr := io.ReadFull(f, dst)
			fragArena = fragArena[:start+n]
			if rerr != nil && !errors.Is(rerr, io.EOF) && !errors.Is(rerr, io.ErrUnexpectedEOF) {
				_ = f.Close()
				return "", rerr
			}
			if rerr == nil {
				// Probe for any extra bytes with a 1-byte stack buffer before falling back to io.ReadAll.
				var probe [1]byte
				pn, perr := f.Read(probe[:])
				if pn > 0 {
					fragArena = append(fragArena, probe[0])
					if perr == nil {
						rest, rerr2 := io.ReadAll(f)
						if rerr2 != nil {
							_ = f.Close()
							return "", rerr2
						}
						fragArena = append(fragArena, rest...)
					} else if !errors.Is(perr, io.EOF) {
						_ = f.Close()
						return "", perr
					}
				} else if perr != nil && !errors.Is(perr, io.EOF) {
					_ = f.Close()
					return "", perr
				}
			}
		} else {
			rest, rerr := io.ReadAll(f)
			if rerr != nil {
				_ = f.Close()
				return "", rerr
			}
			fragArena = append(fragArena, rest...)
		}
		_ = f.Close()
		spans = append(spans, fragSpan{start: start, end: len(fragArena)})
	}
	allFrags := string(fragArena)

	type newSec struct {
		title   string
		entries []string
	}
	var newSections []newSec
	extraBytes := 0
	for _, sp := range spans {
		scanFragment(allFrags[sp.start:sp.end], func(title, body string) {
			if body == "" {
				return
			}
			if idx, ok := sectionIndex[title]; ok {
				if idx >= 0 {
					existing[idx].extra = append(existing[idx].extra, body)
				} else {
					ni := -idx - 1
					newSections[ni].entries = append(newSections[ni].entries, body)
				}
				extraBytes += len(body) + 1
			} else {
				ni := len(newSections)
				sectionIndex[title] = -(ni + 1)
				newSections = append(newSections, newSec{title: title, entries: []string{body}})
				extraBytes += len(title) + len(body) + 8
			}
		})
	}
	if extraBytes == 0 {
		return docStr, nil
	}

	var b strings.Builder
	b.Grow(len(docStr) + extraBytes)
	b.WriteString(head)

	written := 0
	for i := range existing {
		if len(existing[i].extra) == 0 {
			continue
		}
		at := existing[i].insertByte
		if at > written {
			b.WriteString(releaseText[written:at])
			written = at
		}
		for _, body := range existing[i].extra {
			b.WriteByte('\n')
			b.WriteString(body)
		}
	}
	if len(newSections) > 0 {
		if releaseInsertByte > written {
			b.WriteString(releaseText[written:releaseInsertByte])
			written = releaseInsertByte
		}
		for _, ns := range newSections {
			b.WriteString("\n\n### ")
			b.WriteString(ns.title)
			b.WriteByte('\n')
			for _, body := range ns.entries {
				b.WriteByte('\n')
				b.WriteString(body)
			}
		}
	}
	b.WriteString(releaseText[written:])
	b.WriteString(tail)
	return b.String(), nil
}

// parseFragment reads the "###" headings of a file of news and what stands under each. Text above the first one belongs to no heading and comes back as a section without a title.
func parseFragment(text string) []Section {
	var out []Section
	scanFragment(text, func(title, body string) {
		out = append(out, Section{Title: title, Body: body})
	})
	return out
}

// scanFragment streams a fragment's sections without allocating intermediate Release/Section slices.
func scanFragment(doc string, emit func(title, body string)) {
	hasSec := false
	secTitle := ""
	fence := ""
	bodyStart := -1
	bodyEnd := -1
	bodyHasCR := false

	flush := func() {
		var body string
		if bodyStart >= 0 && bodyEnd >= bodyStart {
			raw := doc[bodyStart:bodyEnd]
			if bodyHasCR {
				raw = strings.ReplaceAll(raw, "\r\n", "\n")
			}
			body = strings.Trim(raw, "\n")
		}
		if hasSec {
			emit(secTitle, body)
			hasSec = false
			secTitle = ""
		} else if body != "" {
			emit("", body)
		}
		bodyStart, bodyEnd, bodyHasCR = -1, -1, false
	}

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
			handled := false
			if len(line) > 0 {
				c0 := line[0]
				if c0 == '`' || c0 == '~' || ((c0 == ' ' || c0 == '\t' || c0 == '\f' || c0 == '\r') && (strings.IndexByte(line, '`') >= 0 || strings.IndexByte(line, '~') >= 0)) {
					if m := fenceOpen().FindStringSubmatch(line); m != nil {
						fence = m[1]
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
					if title, ok := headingMatch(line, 3); ok {
						flush()
						secTitle = strings.TrimSpace(title)
						hasSec = true
						handled = true
					} else if _, ok := headingMatch(line, 2); ok {
						// Match parseFragment(parseDoc(text, true)): only the first release's highlights and sections are kept.
						flush()
						return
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
	flush()
}
