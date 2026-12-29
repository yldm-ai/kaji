package changelog

import (
	"io/fs"
	"slices"
	"strings"
)

// FragmentDir is the folder in which every pull request leaves the news it brings, in a file of its own.
const FragmentDir = "changelog.d"

// Fragments lists the files of news in fsys by name, without the README that describes them.
func Fragments(fsys fs.FS) ([]string, error) {
	names, err := fs.Glob(fsys, FragmentDir+"/*.md")
	return slices.DeleteFunc(names, func(name string) bool { return name == FragmentDir+"/README.md" }), err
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
	lines := strings.Split(releaseText, "\n")

	// Index existing "###" sections in the newest release once so fragment insertions run in O(1).
	type existingSec struct {
		title    string
		start    int
		insertAt int
		extra    []string
	}
	var existing []existingSec
	sectionIndex := make(map[string]int, 16) // >= 0: existing[i], < 0: newSections[-i-1]
	for i := 0; i < len(lines); i++ {
		if title, ok := headingMatch(lines[i], 3); ok {
			trimmed := strings.TrimSpace(title)
			idx := len(existing)
			existing = append(existing, existingSec{title: trimmed, start: i})
			if _, seen := sectionIndex[trimmed]; !seen {
				sectionIndex[trimmed] = idx
			}
		}
	}
	for i := range existing {
		secEnd := len(lines)
		if i+1 < len(existing) {
			secEnd = existing[i+1].start
		}
		for secEnd > 1 && strings.TrimSpace(lines[secEnd-1]) == "" {
			secEnd--
		}
		existing[i].insertAt = secEnd
	}
	releaseInsertAt := len(lines)
	for releaseInsertAt > 1 && strings.TrimSpace(lines[releaseInsertAt-1]) == "" {
		releaseInsertAt--
	}

	type newSec struct {
		title   string
		entries []string
	}
	var newSections []newSec
	extraBytes := 0
	for _, name := range names {
		text, err := fs.ReadFile(fsys, name)
		if err != nil {
			return "", err
		}
		for _, s := range parseFragment(string(text)) {
			if s.Body == "" {
				continue
			}
			if idx, ok := sectionIndex[s.Title]; ok {
				if idx >= 0 {
					existing[idx].extra = append(existing[idx].extra, s.Body)
				} else {
					ni := -idx - 1
					newSections[ni].entries = append(newSections[ni].entries, s.Body)
				}
				extraBytes += len(s.Body) + 1
			} else {
				ni := len(newSections)
				sectionIndex[s.Title] = -(ni + 1)
				newSections = append(newSections, newSec{title: s.Title, entries: []string{s.Body}})
				extraBytes += len(s.Title) + len(s.Body) + 8
			}
		}
	}
	if extraBytes == 0 {
		return docStr, nil
	}

	var b strings.Builder
	b.Grow(len(docStr) + extraBytes)
	b.WriteString(head)

	nextExisting := 0
	for nextExisting < len(existing) && len(existing[nextExisting].extra) == 0 {
		nextExisting++
	}
	emittedNew := false
	emitAt := func(lineIdx int) {
		for nextExisting < len(existing) && existing[nextExisting].insertAt == lineIdx {
			for _, body := range existing[nextExisting].extra {
				b.WriteByte('\n')
				b.WriteString(body)
			}
			nextExisting++
			for nextExisting < len(existing) && len(existing[nextExisting].extra) == 0 {
				nextExisting++
			}
		}
		if !emittedNew && len(newSections) > 0 && releaseInsertAt == lineIdx {
			for _, ns := range newSections {
				b.WriteString("\n\n### ")
				b.WriteString(ns.title)
				b.WriteByte('\n')
				for _, body := range ns.entries {
					b.WriteByte('\n')
					b.WriteString(body)
				}
			}
			emittedNew = true
		}
	}

	for i, line := range lines {
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(line)
		emitAt(i + 1)
	}
	b.WriteString(tail)
	return b.String(), nil
}

// parseFragment reads the "###" headings of a file of news and what stands under each. Text above the first one belongs to no heading and comes back as a section without a title.
func parseFragment(text string) []Section {
	releases := parseDoc(text, true)
	if len(releases) == 0 {
		return nil
	}
	r := releases[0]
	if r.Highlights == "" {
		return r.Sections
	}
	out := make([]Section, 0, 1+len(r.Sections))
	out = append(out, Section{Body: r.Highlights})
	return append(out, r.Sections...)
}
