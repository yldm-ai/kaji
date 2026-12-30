//go:build !js && !ios && !android

package errtrack

import (
	"errors"
	"path"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"

	"github.com/getsentry/sentry-go"
)

// maxFrames bounds a report's stack.
const maxFrames = 60

var (
	// goFile is the line of a Go stack that says where the function named on the line before is.
	goFile = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(`^\t(.+):(\d+)(?: \+0x[0-9a-f]+)?$`) })
	// objcFrame is a line of an Objective-C exception's callStackSymbols: its number, the binary, the address and the symbol.
	objcFrame = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(`^(\d+) +(\S.*?) +0x[0-9a-f]+ (.+) \+ \d+$`) })
	objcName  = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(`^NS[A-Za-z]+Exception$`) })
	sehCode   = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(`^Unhandled exception (0x[0-9A-F]{8}) at `) })
)

// problems are what the Go runtime calls the errors it finds itself. A report names a crash with one of these and never with the trace's own words, as an app's panic may start like the runtime's.
var problems = []string{
	"invalid memory address or nil pointer dereference",
	"slice bounds out of range",
	"index out of range",
	"integer divide by zero",
	"makeslice: len out of range",
	"makeslice: cap out of range",
	"assignment to entry in nil map",
	"interface conversion",
	"hash of unhashable type",
	"comparing uncomparable type",
	"send on closed channel",
	"close of closed channel",
	"close of nil channel",
	"negative WaitGroup counter",
	"concurrent map writes",
	"concurrent map read and map write",
	"concurrent map iteration and map write",
	"unlock of unlocked mutex",
	"Unlock of unlocked RWMutex",
	"all goroutines are asleep - deadlock!",
	"stack overflow",
	"out of memory",
	"cannot allocate memory",
	"unexpected signal during runtime execution",
}

func nextTraceLine(s string) (line, rest string, ok bool) {
	if s == "" {
		return "", "", false
	}
	nl := strings.IndexByte(s, '\n')
	if nl < 0 {
		return strings.TrimSuffix(s, "\r"), "", true
	}
	line = s[:nl]
	if len(line) > 0 && line[len(line)-1] == '\r' {
		line = line[:len(line)-1]
	}
	return line, s[nl+1:], true
}

// parseCrash is what a report says of the trace NSGo kept of a crash of kind (core.CrashReport), and false for a trace it cannot read.
func parseCrash(kind, trace string) (sentry.Exception, bool) {
	switch kind {
	case "go":
		return parseGo(trace)
	case "objective-c":
		return parseObjC(trace), true
	case "seh":
		first, _, _ := nextTraceLine(trace)
		if strings.HasPrefix(first, "Unhandled exception 0x") {
			if m := sehCode().FindStringSubmatch(first); m != nil {
				return sentry.Exception{Type: "unhandled exception", Value: m[1]}, true
			}
		}
	}
	return sentry.Exception{}, false
}

func parseGo(trace string) (sentry.Exception, bool) {
	// Scan line-by-line without copying or splitting the rest of the trace after the crashing goroutine.
	rest := trace
	e := sentry.Exception{Type: "crash"}
	headerDone := false
	foundGoroutine := false

	for {
		line, next, ok := nextTraceLine(rest)
		if !ok {
			break
		}
		rest = next
		if strings.HasPrefix(line, "goroutine ") {
			foundGoroutine = true
			break
		}
		if !headerDone {
			kind, said, hasColon := strings.Cut(line, ": ")
			if hasColon && (kind == "panic" || kind == "fatal error") {
				e.Type = kind
				if i := slices.IndexFunc(problems, func(p string) bool { return strings.Contains(said, p) }); i >= 0 {
					e.Value = problems[i]
				}
				headerDone = true
			} else if strings.HasPrefix(line, "SIG") {
				e.Type = "signal"
				headerDone = true
			}
		}
	}
	if !foundGoroutine {
		return sentry.Exception{}, false
	}

	var frameBuf [maxFrames]sentry.Frame
	nFrames := 0
	for nFrames < maxFrames {
		callLine, afterCall, ok := nextTraceLine(rest)
		if !ok || callLine == "" {
			break
		}
		fileLine, afterFile, ok2 := nextTraceLine(afterCall)
		if !ok2 {
			break
		}
		if file, line, ok := parseGoFileLine(fileLine); ok {
			frameBuf[nFrames] = goFrame(callLine, file, line)
			nFrames++
			rest = afterFile
			continue
		}
		rest = afterCall
	}
	if nFrames > 0 {
		// Sentry takes frames outermost first, so copy reversed directly into one exact-sized slice.
		out := make([]sentry.Frame, nFrames)
		for i := range nFrames {
			out[i] = frameBuf[nFrames-1-i]
		}
		e.Stacktrace = &sentry.Stacktrace{Frames: out}
	}
	return e, true
}

// goFrame is the frame of a line such as github.com/a/b.(*T).run(0x1400), without its arguments, and of its file, without its folder.
func goFrame(call, file, line string) sentry.Frame {
	name := call
	if rest, ok := strings.CutPrefix(call, "created by "); ok {
		name, _, _ = strings.Cut(rest, " in goroutine ")
	}
	if len(name) > 0 && name[len(name)-1] == ')' {
		if i := strings.LastIndexByte(name, '('); i > 0 {
			name = name[:i]
		}
	}
	// The package ends at the first dot after the last slash; a generic function's type arguments may hold both.
	pkg := name
	if br := strings.IndexByte(name, '['); br >= 0 {
		pkg = name[:br]
	}
	module, slash := "", strings.LastIndexByte(pkg, '/')+1
	if dot := strings.IndexByte(pkg[slash:], '.'); dot >= 0 {
		module, name = name[:slash+dot], name[slash+dot+1:]
	}
	if strings.IndexByte(file, '\\') >= 0 {
		file = strings.ReplaceAll(file, `\`, "/")
	}
	lineno, _ := strconv.Atoi(line)
	return sentry.Frame{
		Function: name,
		Module:   module,
		Filename: path.Base(file),
		Lineno:   lineno,
		InApp:    module == "main" || strings.HasPrefix(module, "github.com/yldm-ai/kaji/"),
	}
}

// parseGoFileLine matches `^\t(.+):(\d+)(?: \+0x[0-9a-f]+)?$` without regexp overhead.
func parseGoFileLine(line string) (file, lineno string, ok bool) {
	if len(line) < 4 || line[0] != '\t' {
		return "", "", false
	}
	s := line[1:]
	// Strip optional trailing " +0x[0-9a-f]+".
	hexStart := len(s)
	for hexStart > 0 && isLowerHex(s[hexStart-1]) {
		hexStart--
	}
	if hexStart < len(s) && hexStart >= 4 && s[hexStart-4:hexStart] == " +0x" {
		s = s[:hexStart-4]
	}
	colon := strings.LastIndexByte(s, ':')
	if colon <= 0 || colon+1 >= len(s) {
		return "", "", false
	}
	num := s[colon+1:]
	for i := range len(num) {
		if num[i] < '0' || num[i] > '9' {
			return "", "", false
		}
	}
	return s[:colon], num, true
}

// parseObjCFrameLine matches `^(\d+) +(\S.*?) +0x[0-9a-f]+ (.+) \+ \d+$` without regexp overhead.
func parseObjCFrameLine(line string) (index, module, fn string, ok bool) {
	n := len(line)
	i := 0
	for i < n && line[i] >= '0' && line[i] <= '9' {
		i++
	}
	if i == 0 {
		return "", "", "", false
	}
	index = line[:i]
	sp := i
	for sp < n && line[sp] == ' ' {
		sp++
	}
	if sp == i || sp >= n || isASCIIWhitespace(line[sp]) {
		return "", "", "", false
	}
	modStart := sp
	search := modStart + 1
	for search < n {
		rel := strings.Index(line[search:], " 0x")
		if rel < 0 {
			return "", "", "", false
		}
		addrPos := search + rel + 1
		hexStart := addrPos + 2
		h := hexStart
		for h < n && isLowerHex(line[h]) {
			h++
		}
		if h == hexStart || h >= n || line[h] != ' ' {
			search = addrPos + 2
			continue
		}
		modEnd := addrPos - 1
		for modEnd > modStart && line[modEnd-1] == ' ' {
			modEnd--
		}
		if modEnd <= modStart {
			search = addrPos + 2
			continue
		}
		rest := line[h+1:]
		plus := strings.LastIndex(rest, " + ")
		if plus <= 0 || plus+3 >= len(rest) {
			return "", "", "", false
		}
		off := rest[plus+3:]
		for j := range len(off) {
			if off[j] < '0' || off[j] > '9' {
				return "", "", "", false
			}
		}
		return index, line[modStart:modEnd], rest[:plus], true
	}
	return "", "", "", false
}

func isLowerHex(c byte) bool {
	return (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')
}

func isASCIIWhitespace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f'
}

// parseObjC reads "name: reason" and the stack after it. The reason may span lines and quote anything, so the stack is read from its end, back to its frame 0.
func parseObjC(trace string) sentry.Exception {
	e := sentry.Exception{Type: "NSException"}
	first, body, ok := nextTraceLine(trace)
	if !ok {
		return e
	}
	if name, _, _ := strings.Cut(first, ":"); strings.HasPrefix(name, "NS") && strings.HasSuffix(name, "Exception") && objcName().MatchString(name) {
		e.Type = name
	}
	// Trim trailing empty lines without splitting the whole trace.
	end := len(body)
	for end > 0 && (body[end-1] == '\n' || body[end-1] == '\r') {
		end--
	}
	body = body[:end]

	// Bottom-up scanning yields frames outermost-first (highest index down to 0).
	// Keeping the last maxFrames pushed into a fixed ring buffer matches taking the innermost maxFrames and ordering outermost-first for Sentry, in a single exact-sized allocation.
	var ring [maxFrames]sentry.Frame
	total := 0
	for len(body) > 0 {
		nl := strings.LastIndexByte(body, '\n')
		var line string
		if nl < 0 {
			line = body
			body = ""
		} else {
			line = body[nl+1:]
			body = body[:nl]
		}
		if len(line) > 0 && line[len(line)-1] == '\r' {
			line = line[:len(line)-1]
		}
		if len(line) == 0 || line[0] < '0' || line[0] > '9' {
			break
		}
		idx, mod, fn, matched := parseObjCFrameLine(line)
		if !matched {
			break
		}
		ring[total%maxFrames] = sentry.Frame{Function: fn, Module: mod}
		total++
		if idx == "0" {
			break
		}
	}
	if total > 0 {
		count := min(total, maxFrames)
		out := make([]sentry.Frame, count)
		if total <= maxFrames {
			copy(out, ring[:count])
		} else {
			start := total % maxFrames
			first := copy(out, ring[start:])
			copy(out[first:], ring[:start])
		}
		e.Stacktrace = &sentry.Stacktrace{Frames: out}
	}
	return e
}

// errorTypes are the Go types of err and of what it wraps, with a system call's error number, and none of their text.
func errorTypes(err error) string {
	if err == nil {
		return ""
	}
	var b strings.Builder
	for count := 0; err != nil && count < 10; err, count = errors.Unwrap(err), count+1 {
		if count > 0 {
			b.WriteString(": ")
		}
		b.WriteString(reflect.TypeOf(err).String())
		if errno, ok := err.(syscall.Errno); ok {
			b.WriteByte('(')
			var numBuf [24]byte
			b.Write(strconv.AppendInt(numBuf[:0], int64(errno), 10))
			b.WriteByte(')')
		}
	}
	return b.String()
}
