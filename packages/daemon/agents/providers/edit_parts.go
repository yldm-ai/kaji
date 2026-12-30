//go:build !js

package providers

import (
	"slices"
	"strconv"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// editPartBytes is what one side of an edit weighs in a conversation, well within the budget of a tool call.
	editPartBytes = protocol.TimelineToolCallBudget / 4
	// editContext is how many unchanged lines stay around a change.
	editContext = 3
	// editGap stands on both sides for the lines left out between two changes.
	editGap = "⋯"
)

// editPart is the changed lines of one file with a few around them, before and after.
type editPart struct {
	file          string
	before, after []string
}

// joinEditParts gives an edit's text before and after. Each of several files begins with its path. What no longer fits is left out.
func joinEditParts(parts []editPart) (before, after string) {
	var a, b strings.Builder
	var aGrow, bGrow int
	multi := len(parts) > 1
	for _, p := range parts {
		pa, pb := editLinesSize(p.before), editLinesSize(p.after)
		if aGrow+pa+len(p.file) > editPartBytes || bGrow+pb+len(p.file) > editPartBytes {
			aGrow += len(editGap) + 1
			bGrow += len(editGap) + 1
			break
		}
		if multi {
			aGrow += len(p.file) + 1
			bGrow += len(p.file) + 1
		}
		aGrow += pa
		bGrow += pb
	}
	if aGrow > 0 {
		a.Grow(aGrow)
	}
	if bGrow > 0 {
		b.Grow(bGrow)
	}
	write := func(out *strings.Builder, line string) {
		if out.Len() > 0 {
			out.WriteByte('\n')
		}
		out.WriteString(line)
	}
	for _, p := range parts {
		if a.Len()+editLinesSize(p.before)+len(p.file) > editPartBytes || b.Len()+editLinesSize(p.after)+len(p.file) > editPartBytes {
			write(&a, editGap)
			write(&b, editGap)
			break
		}
		if multi {
			write(&a, p.file)
			write(&b, p.file)
		}
		for _, l := range p.before {
			write(&a, l)
		}
		for _, l := range p.after {
			write(&b, l)
		}
	}
	return a.String(), b.String()
}

func editLinesSize(lines []string) int {
	n := 0
	for _, l := range lines {
		n += len(l) + 1
	}
	return n
}

// changedPart leaves of a whole file before and after only what changed, with a few lines around it.
func changedPart(file, before, after string) editPart {
	if before == "" || after == "" {
		return editPart{file: file, before: splitLines(before), after: splitLines(after)}
	}
	aStr := strings.TrimSuffix(before, "\n")
	bStr := strings.TrimSuffix(after, "\n")

	// Find first differing byte between aStr and bStr.
	minLen := min(len(aStr), len(bStr))
	diff := 0
	for diff < minLen && aStr[diff] == bStr[diff] {
		diff++
	}
	// If all lines are identical, match original behavior: start = max(0, len(a)-editContext), end = 0.
	if diff == len(aStr) && diff == len(bStr) {
		winStart := backLines(aStr, len(aStr), editContext)
		tail := strings.Split(aStr[winStart:], "\n")
		return editPart{file: file, before: tail, after: slices.Clone(tail)}
	}

	// Determine the start of the first differing line in aStr and bStr.
	if (diff == len(aStr) && bStr[diff] == '\n') || (diff == len(bStr) && aStr[diff] == '\n') {
		// One string is a complete line-prefix of the other; no suffix lines can be trimmed.
		winStart := backLines(aStr, diff, editContext)
		return editPart{
			file:   file,
			before: strings.Split(aStr[winStart:], "\n"),
			after:  strings.Split(bStr[winStart:], "\n"),
		}
	}

	lineStart := strings.LastIndexByte(aStr[:diff], '\n') + 1
	winStart := 0
	if lineStart > 0 {
		winStart = backLines(aStr, lineStart-1, editContext)
	}

	// Scan common suffix lines strictly inside aStr[lineStart:] and bStr[lineStart:].
	aRem := aStr[lineStart:]
	bRem := bStr[lineStart:]
	minRem := min(len(aRem), len(bRem))
	suf := 0
	for suf < minRem && aRem[len(aRem)-1-suf] == bRem[len(bRem)-1-suf] {
		suf++
	}

	// Compute the byte length of matched complete suffix lines (exclusive of their leading '\n', or full string).
	var aSufStart, bSufStart int
	switch {
	case suf == len(aRem) && len(aRem) < len(bRem) && bRem[len(bRem)-1-suf] == '\n':
		// Every remaining line of aRem matched the tail of bRem.
		aSufStart = len(aRem) - suf // 0
		bSufStart = len(bRem) - suf
	case suf == len(bRem) && len(bRem) < len(aRem) && aRem[len(aRem)-1-suf] == '\n':
		// Every remaining line of bRem matched the tail of aRem.
		aSufStart = len(aRem) - suf
		bSufStart = len(bRem) - suf // 0
	default:
		// Find the first '\n' inside the matched byte suffix; complete matched lines start right after it.
		matchedSuf := aRem[len(aRem)-suf:]
		if nl := strings.IndexByte(matchedSuf, '\n'); nl >= 0 {
			trimBytes := suf - nl - 1
			aSufStart = len(aRem) - trimBytes
			bSufStart = len(bRem) - trimBytes
		} else {
			aSufStart = len(aRem)
			bSufStart = len(bRem)
		}
	}

	// Include up to editContext lines of the matched suffix.
	aWinEnd := len(aStr)
	bWinEnd := len(bStr)
	if aSufStart < len(aRem) {
		aWinEnd = lineStart + forwardLines(aRem, aSufStart, editContext)
		bWinEnd = lineStart + forwardLines(bRem, bSufStart, editContext)
	}
	return editPart{
		file:   file,
		before: strings.Split(aStr[winStart:aWinEnd], "\n"),
		after:  strings.Split(bStr[winStart:bWinEnd], "\n"),
	}
}

// backLines returns the byte start offset of the line that is up to n lines before the line ending at endPos in s.
// endPos points to the end of the last included line (so s[:endPos] ends with that line, without its trailing '\n').
func backLines(s string, endPos, n int) int {
	pos := endPos
	for range n {
		nl := strings.LastIndexByte(s[:pos], '\n')
		if nl < 0 {
			return 0
		}
		pos = nl
	}
	return pos + 1
}

// forwardLines returns the byte end offset (exclusive, before the next '\n') after including up to n lines starting at startPos in s.
func forwardLines(s string, startPos, n int) int {
	pos := startPos
	for i := 0; i < n; i++ {
		nl := strings.IndexByte(s[pos:], '\n')
		if nl < 0 {
			return len(s)
		}
		if i == n-1 {
			return pos + nl
		}
		pos += nl + 1
	}
	return startPos
}

// hunksPart reads the hunks of a unified diff of file.
func hunksPart(file, diff string) editPart {
	p := editPart{file: file}
	if diff == "" {
		return p
	}
	rest := strings.TrimSuffix(diff, "\n")
	var oldLeft, newLeft int
	first := true
	for {
		var line string
		nl := strings.IndexByte(rest, '\n')
		if nl >= 0 {
			line = rest[:nl]
			rest = rest[nl+1:]
		} else {
			line = rest
		}
		if oldLeft <= 0 && newLeft <= 0 {
			if o, n, ok := hunkSize(line); ok {
				oldLeft, newLeft = o, n
				if !first {
					p.before, p.after = append(p.before, editGap), append(p.after, editGap)
				}
				first = false
			}
		} else {
			mark, text := byte(' '), ""
			if line != "" {
				mark, text = line[0], line[1:]
			}
			switch mark {
			case '-':
				p.before = append(p.before, text)
				oldLeft--
			case '+':
				p.after = append(p.after, text)
				newLeft--
			case ' ':
				p.before, p.after = append(p.before, text), append(p.after, text)
				oldLeft--
				newLeft--
			}
		}
		if nl < 0 {
			break
		}
	}
	return p
}

// hunkSize reads how many lines a hunk has before and after from its header, "@@ -1,4 +1,6 @@".
func hunkSize(line string) (before, after int, ok bool) {
	f0, rest := nextASCIIField(line)
	if f0 != "@@" {
		return 0, 0, false
	}
	f1, rest := nextASCIIField(rest)
	if !strings.HasPrefix(f1, "-") {
		return 0, 0, false
	}
	f2, rest := nextASCIIField(rest)
	if !strings.HasPrefix(f2, "+") {
		return 0, 0, false
	}
	f3, _ := nextASCIIField(rest)
	if f3 == "" {
		return 0, 0, false
	}
	count := func(r string) (int, bool) {
		_, n, ok := strings.Cut(r[1:], ",")
		if !ok {
			return 1, true
		}
		v, err := strconv.Atoi(n)
		return v, err == nil
	}
	before, okBefore := count(f1)
	after, okAfter := count(f2)
	return before, after, okBefore && okAfter
}

func nextASCIIField(s string) (field, rest string) {
	i := 0
	for i < len(s) && (s[i] == ' ' || s[i] == '\t' || s[i] == '\r' || s[i] == '\n' || s[i] == '\v' || s[i] == '\f') {
		i++
	}
	if i >= len(s) {
		return "", ""
	}
	start := i
	for i < len(s) && s[i] != ' ' && s[i] != '\t' && s[i] != '\r' && s[i] != '\n' && s[i] != '\v' && s[i] != '\f' {
		i++
	}
	return s[start:i], s[i:]
}

func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(s, "\n"), "\n")
}

// codexEditParts are the changes of a file change. The app-server gives each a diff, which is the whole file for one that is new or deleted, and a rollout file names the parts apart.
func codexEditParts(item map[string]any) []editPart {
	var parts []editPart
	add := func(file, kind, diff string) {
		if file == "" || diff == "" {
			return
		}
		switch kind {
		case "add":
			parts = append(parts, editPart{file: file, after: splitLines(diff)})
		case "delete":
			parts = append(parts, editPart{file: file, before: splitLines(diff)})
		default:
			parts = append(parts, hunksPart(file, diff))
		}
	}
	switch changes := item["changes"].(type) {
	case []any:
		for _, c := range changes {
			if m, _ := c.(map[string]any); m != nil {
				kind := firstString(m, "kind")
				if k, _ := m["kind"].(map[string]any); k != nil {
					kind = firstString(k, "type")
				}
				add(firstString(m, "path"), kind, firstString(m, "diff"))
			}
		}
	case map[string]any:
		for _, file := range sortedKeys(changes) {
			if m, _ := changes[file].(map[string]any); m != nil {
				add(file, firstString(m, "type"), firstString(m, "unified_diff", "content"))
			}
		}
	}
	return slices.DeleteFunc(parts, func(p editPart) bool { return len(p.before) == 0 && len(p.after) == 0 })
}

// acpEditParts are the changes that a call's content shows as diffs, each with the whole file before and after.
func acpEditParts(content any) []editPart {
	var parts []editPart
	blocks, _ := content.([]any)
	for _, b := range blocks {
		m, _ := b.(map[string]any)
		if m == nil || firstString(m, "type") != "diff" {
			continue
		}
		before, _ := m["oldText"].(string)
		after, _ := m["newText"].(string)
		if before != after {
			parts = append(parts, changedPart(firstString(m, "path"), before, after))
		}
	}
	return parts
}
