//go:build !js

package worktree

import (
	"context"
	"errors"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/yldm-ai/kaji/packages/daemon/internal/childenv"
	"github.com/yldm-ai/kaji/packages/daemon/internal/procgroup"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// MaxCommandOutputBytes caps each command's retained log; longer output keeps its head and tail (Paseo MAX_WORKTREE_SETUP_COMMAND_OUTPUT_BYTES).
const MaxCommandOutputBytes = 64 * 1024

// TruncationMarker stands for the middle that a long output lost.
const TruncationMarker = "\n...<output truncated in the middle>...\n"

// EventType distinguishes progress events emitted while lifecycle commands run.
type EventType string

const (
	EventCommandStarted   EventType = "command_started"
	EventOutput           EventType = "output"
	EventCommandCompleted EventType = "command_completed"
)

// Event reports progress of one command (Index is 1-based).
type Event struct {
	Type     EventType
	Index    int
	Total    int
	Command  string
	Cwd      string
	Chunk    string
	ExitCode *int
	Duration time.Duration
}

// CommandResult is the outcome of one lifecycle command. ExitCode is nil when it could not start or was killed.
type CommandResult struct {
	Command  string
	Cwd      string
	Output   string
	ExitCode *int
	Duration time.Duration
}

// RunOptions configures a sequential lifecycle command run.
type RunOptions struct {
	Commands []string
	Cwd      string
	Env      map[string]string
	OnEvent  func(Event)
}

// CommandError reports the first failing command; Results holds every command that ran, including the failed one.
type CommandError struct {
	Command string
	Reason  string
	Results []CommandResult
}

func (e *CommandError) Error() string {
	if e.Reason == "" {
		return "command failed: " + e.Command
	}
	return "command failed: " + e.Command + "\n" + e.Reason
}

// Run executes commands one by one in Cwd through the platform shell and stops at the first failure, like Paseo's runWorktreeSetupCommands. Cancelling ctx kills the running command's process group.
func Run(ctx context.Context, opts RunOptions) ([]CommandResult, error) {
	var results []CommandResult
	env := childenv.Environ()
	for k, v := range opts.Env {
		if k != "" {
			env = append(env, k+"="+v)
		}
	}
	for i, command := range opts.Commands {
		if err := ctx.Err(); err != nil {
			return results, &CommandError{Command: command, Reason: "canceled before start", Results: results}
		}
		res := runOne(ctx, command, opts.Cwd, env, i+1, len(opts.Commands), opts.OnEvent)
		results = append(results, res)
		if res.ExitCode == nil || *res.ExitCode != 0 {
			reason := tailBytes(res.Output, 4096)
			if len(reason) < len(res.Output) {
				// The cut may have left the end of a secret, which nothing would recognize any more, so the reason begins with a whole line.
				if _, rest, whole := strings.Cut(reason, "\n"); whole {
					reason = rest
				}
			}
			reason = strings.TrimSpace(reason)
			if ctx.Err() != nil {
				if errors.Is(ctx.Err(), context.DeadlineExceeded) {
					reason = "timed out"
				} else {
					reason = "canceled"
				}
			}
			return results, &CommandError{Command: command, Reason: reason, Results: results}
		}
	}
	return results, nil
}

func runOne(ctx context.Context, command, cwd string, env []string, index, total int, onEvent func(Event)) CommandResult {
	emit := func(ev Event) {
		if onEvent != nil {
			ev.Index, ev.Total, ev.Command, ev.Cwd = index, total, command, cwd
			onEvent(ev)
		}
	}
	emit(Event{Type: EventCommandStarted})
	start := time.Now()
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.CommandContext(ctx, "cmd", "/C", command)
	} else {
		cmd = exec.CommandContext(ctx, "sh", "-c", command)
	}
	cmd.Dir = cwd
	cmd.Env = env
	procgroup.KillOnCancel(cmd)
	// Grandchildren that keep the pipes open must not hang Wait after the shell exits or is killed.
	cmd.WaitDelay = 2 * time.Second
	acc := &Accumulator{}
	w := &eventWriter{acc: acc, emit: emit}
	cmd.Stdout = w
	cmd.Stderr = w
	err := cmd.Run()
	res := CommandResult{Command: command, Cwd: cwd, Duration: time.Since(start)}
	var exitErr *exec.ExitError
	switch {
	// A process that the command left in the background, such as a server, may hold its output for as long as it lives, which is not the command's failure.
	case err == nil, errors.Is(err, exec.ErrWaitDelay):
		code := 0
		res.ExitCode = &code
	case errors.As(err, &exitErr) && exitErr.ExitCode() >= 0 && ctx.Err() == nil:
		code := exitErr.ExitCode()
		res.ExitCode = &code
	default:
		if ctx.Err() == nil {
			w.Write([]byte(err.Error()))
		}
	}
	res.Output = acc.String()
	emit(Event{Type: EventCommandCompleted, ExitCode: res.ExitCode, Duration: res.Duration})
	return res
}

type eventWriter struct {
	mu   sync.Mutex
	acc  *Accumulator
	emit func(Event)
}

func (w *eventWriter) Write(p []byte) (int, error) {
	chunk := string(p)
	w.mu.Lock()
	w.acc.Append(chunk)
	w.mu.Unlock()
	w.emit(Event{Type: EventOutput, Chunk: chunk})
	return len(p), nil
}

// Accumulator keeps the first and last bytes of a stream within Limit, Paseo's middle-truncation accumulator.
type Accumulator struct {
	// Limit is how many bytes are kept with the marker, MaxCommandOutputBytes when it is 0. It does not change once something was added.
	Limit int

	head      []byte
	tail      []byte // circular buffer of size tailBudget once truncated
	tailHead  int
	tailLen   int
	truncated bool
}

// budgets returns the limit and how much of it the start and the end get once the middle is lost.
func (a *Accumulator) budgets() (limit, head, tail int) {
	limit = a.Limit
	if limit == 0 {
		limit = MaxCommandOutputBytes
	}
	avail := limit - len(TruncationMarker)
	return limit, avail / 2, avail - avail/2
}

// Write adds a chunk of output, for a command that writes to a.
func (a *Accumulator) Write(p []byte) (int, error) {
	a.Append(string(p))
	return len(p), nil
}

// Append adds a chunk of output in O(len(chunk)) time without periodic tail compactions.
func (a *Accumulator) Append(chunk string) {
	if chunk == "" {
		return
	}
	limit, headBudget, tailBudget := a.budgets()
	if !a.truncated {
		need := len(a.head) + len(chunk)
		if need <= limit {
			if cap(a.head) < need {
				nextCap := 1024
				switch {
				case need > 16384:
					nextCap = min(max(2*need, MaxCommandOutputBytes), limit)
				case need > 4096:
					nextCap = 16384
				case need > 1024:
					nextCap = 4096
				}
				buf := make([]byte, len(a.head), nextCap)
				copy(buf, a.head)
				a.head = buf
			}
			a.head = append(a.head, chunk...)
			return
		}
		// Transition once from un-truncated to head + fixed-size circular tail.
		// When oldHead already has backing capacity >= headEnd+tailBudget (e.g. 64 KiB),
		// split it in-place into head and tail with zero extra allocation.
		oldHead := a.head
		if len(oldHead) >= headBudget {
			headEnd := headBytesLen(oldHead, headBudget)
			if cap(oldHead) >= headEnd+tailBudget && cap(oldHead) <= limit {
				backing := oldHead[:cap(oldHead)]
				a.head = backing[:headEnd:headEnd]
				a.tail = backing[headEnd : headEnd+tailBudget : headEnd+tailBudget]
			} else {
				backing := make([]byte, headEnd+tailBudget)
				copy(backing, oldHead[:headEnd])
				a.head = backing[:headEnd:headEnd]
				a.tail = backing[headEnd : headEnd+tailBudget : headEnd+tailBudget]
			}
		} else {
			backing := make([]byte, headBudget+tailBudget)
			n := copy(backing[:headBudget], oldHead)
			copy(backing[n:headBudget], chunk[:headBudget-n])
			headEnd := headBytesLen(backing[:headBudget], headBudget)
			a.head = backing[:headEnd:headEnd]
			a.tail = backing[headEnd : headEnd+tailBudget : headEnd+tailBudget]
		}
		if tailBudget > 0 {
			if len(chunk) >= tailBudget {
				copy(a.tail, chunk[len(chunk)-tailBudget:])
			} else {
				fromHead := tailBudget - len(chunk)
				copy(a.tail, oldHead[len(oldHead)-fromHead:])
				copy(a.tail[fromHead:], chunk)
			}
			a.tailHead = 0
			a.tailLen = tailBudget
		}
		a.truncated = true
		return
	}
	if tailBudget == 0 {
		return
	}
	if len(chunk) >= tailBudget {
		copy(a.tail, chunk[len(chunk)-tailBudget:])
		a.tailHead = 0
		a.tailLen = tailBudget
		return
	}
	first := min(len(chunk), tailBudget-a.tailHead)
	copy(a.tail[a.tailHead:], chunk[:first])
	if rem := len(chunk) - first; rem > 0 {
		copy(a.tail, chunk[first:])
	}
	a.tailHead += len(chunk)
	if a.tailHead >= tailBudget {
		a.tailHead -= tailBudget
	}
}

// Truncated reports whether output was dropped from the middle.
func (a *Accumulator) Truncated() bool { return a.truncated }

// String renders the retained output with the truncation marker when needed.
func (a *Accumulator) String() string {
	if !a.truncated {
		return string(a.head)
	}
	p1 := a.tail[a.tailHead:]
	p2 := a.tail[:a.tailHead]
	skip := 0
	for skip < a.tailLen {
		var c byte
		if skip < len(p1) {
			c = p1[skip]
		} else {
			c = p2[skip-len(p1)]
		}
		if utf8.RuneStart(c) {
			break
		}
		skip++
	}
	if skip >= len(p1) {
		p2 = p2[skip-len(p1):]
		p1 = nil
	} else {
		p1 = p1[skip:]
	}
	total := len(a.head) + len(TruncationMarker) + len(p1) + len(p2)
	var sb strings.Builder
	sb.Grow(total)
	sb.Write(a.head)
	sb.WriteString(TruncationMarker)
	sb.Write(p1)
	sb.Write(p2)
	return sb.String()
}

// headBytesLen returns the largest byte length <= n that does not split a UTF-8 sequence.
func headBytesLen(b []byte, n int) int {
	if len(b) <= n {
		return len(b)
	}
	for n > 0 && !utf8.RuneStart(b[n]) {
		n--
	}
	return n
}

// tailBytes keeps at most the last n bytes of s without splitting a UTF-8 sequence.
func tailBytes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	i := len(s) - n
	for i < len(s) && !utf8.RuneStart(s[i]) {
		i++
	}
	return s[i:]
}

const crScratchMaxPoolCap = 256 * 1024

var crScratchPool = sync.Pool{
	New: func() any {
		b := make([]byte, 0, 8*1024)
		return &b
	},
}

// ProcessCarriageReturns renders progress bars that redraw a line with \r as their final state, like Paseo's processCarriageReturns.
func ProcessCarriageReturns(text string) string {
	if strings.IndexByte(text, '\r') < 0 {
		return text
	}
	bp := crScratchPool.Get().(*[]byte)
	out := (*bp)[:0]
	defer func() {
		if cap(out) <= crScratchMaxPoolCap {
			*bp = out[:0]
			crScratchPool.Put(bp)
		} else if cap(*bp) <= crScratchMaxPoolCap {
			*bp = (*bp)[:0]
			crScratchPool.Put(bp)
		}
	}()

	var runeBuf []rune
	for len(text) > 0 {
		var line string
		hasNL := false
		if nl := strings.IndexByte(text, '\n'); nl >= 0 {
			line = text[:nl]
			text = text[nl+1:]
			hasNL = true
		} else {
			line = text
			text = ""
		}
		if len(line) > 0 && line[len(line)-1] == '\r' && hasNL {
			line = line[:len(line)-1]
		}
		lastCR, asciiOK := prevCRCheckASCII(line)
		if lastCR < 0 {
			out = append(out, line...)
		} else if asciiOK {
			// Scan \r-delimited segments right-to-left directly into out while checking ASCII in the
			// same pass: each output column is written at most once and earlier progress
			// frames covered by later frames are skipped without double-copying.
			outLineStart := len(out)
			seg := line[lastCR+1:]
			out = append(out, seg...)
			written := len(seg)
			end := lastCR
			for end > 0 {
				var prevCR int
				prevCR, asciiOK = prevCRCheckASCII(line[:end])
				if !asciiOK {
					out = out[:outLineStart]
					break
				}
				segStart := prevCR + 1
				segLen := end - segStart
				if segLen > written {
					out = append(out, line[segStart+written:end]...)
					written = segLen
				}
				if prevCR < 0 {
					break
				}
				end = prevCR
			}
			if !asciiOK {
				out = appendCRLineRunes(out, line, &runeBuf)
			}
		} else {
			out = appendCRLineRunes(out, line, &runeBuf)
		}
		if hasNL {
			out = append(out, '\n')
		}
	}
	return string(out)
}

func appendCRLineRunes(out []byte, line string, runeBuf *[]rune) []byte {
	buf := (*runeBuf)[:0]
	cursor := 0
	for _, r := range line {
		if r == '\r' {
			cursor = 0
			continue
		}
		if cursor < len(buf) {
			buf[cursor] = r
		} else {
			buf = append(buf, r)
		}
		cursor++
	}
	*runeBuf = buf
	for _, r := range buf {
		out = utf8.AppendRune(out, r)
	}
	return out
}

// prevCRCheckASCII returns the index of the rightmost '\r' in s (or -1 if none) and reports whether
// all bytes in s[prevCR+1:] (or all of s when prevCR < 0) are pure ASCII.
func prevCRCheckASCII(s string) (int, bool) {
	idx := strings.LastIndexByte(s, '\r')
	tail := s
	if idx >= 0 {
		tail = s[idx+1:]
	}
	for i := 0; i < len(tail); i++ {
		if tail[i] >= 0x80 {
			return idx, false
		}
	}
	return idx, true
}

// Progress accumulates setup events into the protocol snapshot detail.
type Progress struct {
	mu           sync.Mutex
	worktreePath string
	branch       string
	commands     map[int]*progressCommand
	order        []int
	shared       []protocol.WorktreeSharedDirectory
}

type progressCommand struct {
	cmd       protocol.WorktreeSetupCommand
	acc       Accumulator
	ver       uint64
	cachedVer uint64
	cachedLog string
	hasCache  bool
}

// NewProgress starts an empty progress record for a worktree.
func NewProgress(worktreePath, branch string) *Progress {
	return &Progress{worktreePath: worktreePath, branch: branch, commands: make(map[int]*progressCommand)}
}

// Apply folds one event into the progress record.
func (p *Progress) Apply(ev Event) {
	p.mu.Lock()
	defer p.mu.Unlock()
	pc, ok := p.commands[ev.Index]
	if !ok {
		pc = &progressCommand{cmd: protocol.WorktreeSetupCommand{Index: ev.Index, Command: ev.Command, Cwd: ev.Cwd, Status: protocol.SetupCommandRunning}}
		p.commands[ev.Index] = pc
		p.order = append(p.order, ev.Index)
	}
	switch ev.Type {
	case EventOutput:
		pc.acc.Append(ev.Chunk)
		pc.ver++
	case EventCommandCompleted:
		pc.cmd.ExitCode = ev.ExitCode
		pc.cmd.DurationMs = ev.Duration.Milliseconds()
		if ev.ExitCode != nil && *ev.ExitCode == 0 {
			pc.cmd.Status = protocol.SetupCommandCompleted
		} else {
			pc.cmd.Status = protocol.SetupCommandFailed
		}
	}
}

// SetSharedDirectories records how the worktree's shared directories were linked.
func (p *Progress) SetSharedDirectories(dirs []protocol.WorktreeSharedDirectory) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.shared = append([]protocol.WorktreeSharedDirectory(nil), dirs...)
}

// Detail renders the current state as Paseo's worktree_setup detail.
func (p *Progress) Detail() protocol.WorktreeSetupDetail {
	type pendingRender struct {
		pos int
		idx int
		ver uint64
		raw string
	}
	p.mu.Lock()
	d := protocol.WorktreeSetupDetail{
		Type:         "worktree_setup",
		WorktreePath: p.worktreePath,
		BranchName:   p.branch,
		Commands:     make([]protocol.WorktreeSetupCommand, 0, len(p.order)),
	}
	if len(p.shared) > 0 {
		d.SharedDirectories = append([]protocol.WorktreeSharedDirectory(nil), p.shared...)
	}
	var pending []pendingRender
	for _, idx := range p.order {
		pc := p.commands[idx]
		c := pc.cmd
		if pc.acc.Truncated() {
			d.Truncated = true
		}
		if pc.hasCache && pc.cachedVer == pc.ver {
			c.Log = pc.cachedLog
		} else {
			pending = append(pending, pendingRender{
				pos: len(d.Commands),
				idx: idx,
				ver: pc.ver,
				raw: pc.acc.String(),
			})
		}
		d.Commands = append(d.Commands, c)
	}
	p.mu.Unlock()

	if len(pending) > 0 {
		rendered := make([]string, len(pending))
		for i, item := range pending {
			rendered[i] = ProcessCarriageReturns(item.raw)
			d.Commands[item.pos].Log = rendered[i]
		}
		p.mu.Lock()
		for i, item := range pending {
			if pc, ok := p.commands[item.idx]; ok && pc.ver == item.ver {
				pc.cachedLog = rendered[i]
				pc.cachedVer = item.ver
				pc.hasCache = true
			}
		}
		p.mu.Unlock()
	}
	return d
}
