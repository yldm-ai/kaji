package terminal

import (
	"bytes"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi/parser"
	"github.com/mattn/go-runewidth"
)

func isCleanTerminalString(s string) bool {
	return strings.IndexByte(s, 0x1b) < 0 &&
		strings.IndexByte(s, '\r') < 0 &&
		strings.IndexByte(s, '\b') < 0 &&
		utf8.ValidString(s)
}

func isCleanTerminalBytes(b []byte) bool {
	return bytes.IndexByte(b, 0x1b) < 0 &&
		bytes.IndexByte(b, '\r') < 0 &&
		bytes.IndexByte(b, '\b') < 0 &&
		utf8.Valid(b)
}

// stripANSI removes terminal escape sequences (7-bit and 8-bit C1 forms, via the VT parser table) and the carriage returns and backspaces raw output carries.
func stripANSI(s string) string {
	if isCleanTerminalString(s) {
		return s
	}
	bp, buf := getCaptureScratch(len(s))
	out := stripANSIVTString(s, buf)
	res := string(out)
	putCaptureScratch(bp, buf)
	return res
}

// stripANSIBytes appends the ANSI-stripped version of src into dst[:0], returning either src (when clean) or dst.
func stripANSIBytes(src, dst []byte) []byte {
	if isCleanTerminalBytes(src) {
		return src
	}
	return stripANSIVT(src, dst)
}

// cellWidth measures like the emulator: a character of unsure width takes one cell.
var cellWidth = &runewidth.Condition{StrictEmojiNeutral: true}

// eraseCells returns the length of b without the characters in its last cells, as backspaces take them back. They stop at the start of the line, and two of them go over one wide character.
func eraseCells(b []byte, cells int) int {
	w := len(b)
	for cells > 0 && w > 0 && b[w-1] != '\n' {
		r, sz := utf8.DecodeLastRune(b[:w])
		w -= sz
		if !unicode.In(r, unicode.Mn, unicode.Me, unicode.Cf) {
			cells -= max(1, cellWidth.RuneWidth(r))
		}
	}
	return w
}

// groundCopyByte and oscStayByte are derived directly from charmbracelet/x/ansi/parser.Table
// at init time so GroundState plain runs and ASCII OSC payloads can be skipped cleanly without
// re-implementing VT transition rules.
var (
	groundCopyByte [256]bool
	oscStayByte    [256]bool
	groundDropCR   bool
)

func init() {
	for b := range 256 {
		st, act := parser.Table.Transition(parser.GroundState, byte(b))
		if st == parser.GroundState && (act == parser.PrintAction || act == parser.ExecuteAction) {
			if b == '\r' {
				groundDropCR = true
			} else if b != '\b' {
				groundCopyByte[b] = true
			}
		}
		if b < utf8.RuneSelf {
			ost, oact := parser.Table.Transition(parser.OscStringState, byte(b))
			if ost == parser.OscStringState && oact != parser.CollectAction && oact != parser.PrintAction && oact != parser.ExecuteAction {
				oscStayByte[b] = true
			}
		}
	}
}

func stripANSIVT(s, dst []byte) []byte {
	if cap(dst) >= len(s) {
		dst = dst[:len(s)]
	} else {
		dst = make([]byte, len(s))
	}

	var (
		w      int
		ri     int
		rw     int
		pstate = parser.GroundState
	)

	n := len(s)
	for i := 0; i < n; {
		if pstate == parser.GroundState {
			start := i
			for i < n && groundCopyByte[s[i]] {
				i++
			}
			if i > start {
				w += copy(dst[w:], s[start:i])
			}
			if i >= n {
				break
			}
			if groundDropCR && s[i] == '\r' {
				i++
				continue
			}
		} else if pstate == parser.OscStringState {
			for i < n && oscStayByte[s[i]] {
				i++
			}
			if i >= n {
				break
			}
		}

		b := s[i]
		i++

		if pstate == parser.Utf8State {
			dst[w] = b
			w++
			ri++
			if ri < rw {
				continue
			}
			pstate = parser.GroundState
			ri = 0
			rw = 0
			continue
		}

		// A character's later bytes are no controls, though they may look like 8-bit ones (e.g. 本 holds 0x9c, which ends an OSC/DCS string).
		if (pstate == parser.OscStringState || pstate == parser.DcsStringState || pstate == parser.SosStringState || pstate == parser.PmStringState || pstate == parser.ApcStringState) && b >= 0xc2 && b <= 0xf4 {
			if r, sz := utf8.DecodeRune(s[i-1:]); r != utf8.RuneError && sz > 1 {
				i += sz - 1
				continue
			}
		}

		state, action := parser.Table.Transition(pstate, b)
		switch action {
		case parser.CollectAction:
			if state == parser.Utf8State {
				rw = utf8LeadLen(b)
				dst[w] = b
				w++
				ri++
			}
		case parser.PrintAction, parser.ExecuteAction:
			switch b {
			case '\r':
			case '\b':
				run := 1
				for i < n && s[i] == '\b' {
					run++
					i++
				}
				w = eraseCells(dst[:w], run)
			default:
				dst[w] = b
				w++
			}
		}
		if pstate != parser.Utf8State {
			pstate = state
		}
	}

	return dst[:w]
}

func stripANSIVTString(s string, dst []byte) []byte {
	if cap(dst) >= len(s) {
		dst = dst[:len(s)]
	} else {
		dst = make([]byte, len(s))
	}

	var (
		w      int
		ri     int
		rw     int
		pstate = parser.GroundState
	)

	n := len(s)
	for i := 0; i < n; {
		if pstate == parser.GroundState {
			start := i
			for i < n && groundCopyByte[s[i]] {
				i++
			}
			if i > start {
				w += copy(dst[w:], s[start:i])
			}
			if i >= n {
				break
			}
			if groundDropCR && s[i] == '\r' {
				i++
				continue
			}
		} else if pstate == parser.OscStringState {
			for i < n && oscStayByte[s[i]] {
				i++
			}
			if i >= n {
				break
			}
		}

		b := s[i]
		i++

		if pstate == parser.Utf8State {
			dst[w] = b
			w++
			ri++
			if ri < rw {
				continue
			}
			pstate = parser.GroundState
			ri = 0
			rw = 0
			continue
		}

		// A character's later bytes are no controls, though they may look like 8-bit ones (e.g. 本 holds 0x9c, which ends an OSC/DCS string).
		if (pstate == parser.OscStringState || pstate == parser.DcsStringState || pstate == parser.SosStringState || pstate == parser.PmStringState || pstate == parser.ApcStringState) && b >= 0xc2 && b <= 0xf4 {
			if r, sz := utf8.DecodeRuneInString(s[i-1:]); r != utf8.RuneError && sz > 1 {
				i += sz - 1
				continue
			}
		}

		state, action := parser.Table.Transition(pstate, b)
		switch action {
		case parser.CollectAction:
			if state == parser.Utf8State {
				rw = utf8LeadLen(b)
				dst[w] = b
				w++
				ri++
			}
		case parser.PrintAction, parser.ExecuteAction:
			switch b {
			case '\r':
			case '\b':
				run := 1
				for i < n && s[i] == '\b' {
					run++
					i++
				}
				w = eraseCells(dst[:w], run)
			default:
				dst[w] = b
				w++
			}
		}
		if pstate != parser.Utf8State {
			pstate = state
		}
	}

	return dst[:w]
}

const maxCaptureScratchBytes = 512 * 1024

var captureScratchPool = sync.Pool{
	New: func() any {
		b := make([]byte, 0, maxScrollbackBytes+4096)
		return &b
	},
}

func getCaptureScratch(need int) (*[]byte, []byte) {
	bp := captureScratchPool.Get().(*[]byte)
	buf := *bp
	if cap(buf) < need {
		buf = make([]byte, need)
	} else {
		buf = buf[:need]
	}
	return bp, buf
}

func putCaptureScratch(bp *[]byte, buf []byte) {
	if cap(buf) <= maxCaptureScratchBytes {
		*bp = buf[:0]
		captureScratchPool.Put(bp)
	} else if cap(*bp) <= maxCaptureScratchBytes {
		*bp = (*bp)[:0]
		captureScratchPool.Put(bp)
	}
}

func trimRightSpaceCR(b []byte) []byte {
	end := len(b)
	for end > 0 && (b[end-1] == ' ' || b[end-1] == '\r') {
		end--
	}
	return b[:end]
}

func isBlankUTF8(b []byte) bool {
	for i := 0; i < len(b); {
		c := b[i]
		if c < utf8.RuneSelf {
			if c != ' ' && c != '\t' && c != '\n' && c != '\v' && c != '\f' && c != '\r' {
				return false
			}
			i++
			continue
		}
		r, sz := utf8.DecodeRune(b[i:])
		if !unicode.IsSpace(r) {
			return false
		}
		i += sz
	}
	return true
}

var captureNL = []byte{'\n'}

// captureRawLines strips ANSI (unless keepANSI), drops trailing blank lines, and extracts only
// the [start..end] line slice into a single output string without splitting all lines into []string.
func captureRawLines(raw []byte, keepANSI bool, start, end *int) (output string, selected []string, totalLines int) {
	var data []byte
	var stripBP *[]byte
	var stripBuf []byte
	if !keepANSI {
		stripBP, stripBuf = getCaptureScratch(len(raw))
		defer func() { putCaptureScratch(stripBP, stripBuf) }()
		data = stripANSIBytes(raw, stripBuf)
	} else {
		data = raw
	}

	// Trim trailing blank lines (matching splitTerminalLines semantics).
	var lineScratch [512]byte
	endPos := len(data)
	for {
		nl := bytes.LastIndexByte(data[:endPos], '\n')
		line := trimRightSpaceCR(data[nl+1 : endPos])
		blank := len(line) == 0
		if !blank {
			if keepANSI {
				stripped := stripANSIBytes(line, lineScratch[:0])
				blank = isBlankUTF8(stripped)
			} else {
				blank = isBlankUTF8(line)
			}
		}
		if !blank {
			break
		}
		if nl < 0 {
			return "", []string{}, 0
		}
		endPos = nl
	}
	data = data[:endPos]

	totalLines = bytes.Count(data, captureNL) + 1
	from := captureLineIndex(start, totalLines, true)
	to := captureLineIndex(end, totalLines, false)
	if from > to {
		return "", []string{}, totalLines
	}

	rangeStart, rangeEnd := locateLineByteRange(data, totalLines, from, to)
	output, selected = buildSelectedLinesPair(data[rangeStart:rangeEnd], to-from+1)
	return output, selected, totalLines
}

func locateLineByteRange(data []byte, totalLines, from, to int) (rangeStart, rangeEnd int) {
	if from <= totalLines-1-to {
		pos := 0
		for lineIdx := 0; lineIdx < from; lineIdx++ {
			nl := bytes.IndexByte(data[pos:], '\n')
			pos += nl + 1
		}
		rangeStart = pos
		endScan := pos
		for lineIdx := from; lineIdx < to; lineIdx++ {
			nl := bytes.IndexByte(data[endScan:], '\n')
			endScan += nl + 1
		}
		if nl := bytes.IndexByte(data[endScan:], '\n'); nl >= 0 {
			rangeEnd = endScan + nl
		} else {
			rangeEnd = len(data)
		}
		return rangeStart, rangeEnd
	}
	pos := len(data)
	for lineIdx := totalLines - 1; lineIdx > to; lineIdx-- {
		nl := bytes.LastIndexByte(data[:pos], '\n')
		pos = nl
	}
	rangeEnd = pos
	startScan := pos
	for lineIdx := to; lineIdx > from; lineIdx-- {
		nl := bytes.LastIndexByte(data[:startScan], '\n')
		startScan = nl
	}
	if nl := bytes.LastIndexByte(data[:startScan], '\n'); nl >= 0 {
		rangeStart = nl + 1
	} else {
		rangeStart = 0
	}
	return rangeStart, rangeEnd
}

func buildSelectedLinesPair(sub []byte, count int) (output string, selected []string) {
	var sb strings.Builder
	sb.Grow(len(sub))
	selected = make([]string, count)
	var spanStack [64][2]int
	spans := spanStack[:0]
	if count > len(spanStack) {
		spans = make([][2]int, 0, count)
	}

	rest := sub
	for k := range count {
		var line []byte
		if nl := bytes.IndexByte(rest, '\n'); nl >= 0 {
			line, rest = rest[:nl], rest[nl+1:]
		} else {
			line, rest = rest, nil
		}
		line = trimRightSpaceCR(line)
		if k > 0 {
			sb.WriteByte('\n')
		}
		sOff := sb.Len()
		sb.Write(line)
		spans = append(spans, [2]int{sOff, sb.Len()})
	}

	if sb.Len() > 0 {
		output = sb.String()
		for k, sp := range spans {
			selected[k] = output[sp[0]:sp[1]]
		}
	}
	return output, selected
}

func utf8LeadLen(b byte) int {
	if b <= 0x7f {
		return 1
	}
	if b >= 0xc0 && b <= 0xdf {
		return 2
	}
	if b >= 0xe0 && b <= 0xef {
		return 3
	}
	if b >= 0xf0 && b <= 0xf7 {
		return 4
	}
	return -1
}

// captureLineIndex resolves a capture bound as Paseo's resolveCaptureLineIndex: nil is the first or last line, negative counts from the end, and out-of-range values clamp.
func captureLineIndex(n *int, total int, isStart bool) int {
	if total == 0 {
		if isStart {
			return 0
		}
		return -1
	}
	if n == nil {
		if isStart {
			return 0
		}
		return total - 1
	}
	idx := *n
	if idx < 0 {
		idx = total + idx
	}
	return min(max(idx, 0), total-1)
}

// selectCaptureLines returns lines[start..end] (inclusive) with Paseo's capture bounds.
func selectCaptureLines(lines []string, start, end *int) []string {
	total := len(lines)
	from := captureLineIndex(start, total, true)
	to := captureLineIndex(end, total, false)
	if total == 0 || from > to {
		return []string{}
	}
	return append([]string(nil), lines[from:to+1]...)
}
