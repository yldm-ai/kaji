//go:build !js

// Package toolhooks runs the commands that the owner of the host set for before and after the tools of its sessions (protocol.ToolHook). Every agent names its tools and their input in its own way; the commands always get the same, in the shape of Claude Code's hooks.
package toolhooks

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unicode/utf8"

	jsonv2 "github.com/go-json-experiment/json"
	jsonv1 "github.com/go-json-experiment/json/v1"
	"github.com/yldm-ai/kaji/packages/daemon/agents/toolaction"
	"github.com/yldm-ai/kaji/packages/daemon/internal/childenv"
	"github.com/yldm-ai/kaji/packages/daemon/internal/procgroup"
	"github.com/yldm-ai/kaji/packages/protocol"
)

var hookJSONOpts = jsonv1.DefaultOptionsV1()

// blocked is the exit code with which a command refuses a tool, or tells the agent about one that ran.
const blocked = 2

// maxMessage is how much of what a command wrote is passed on.
const maxMessage = 8 << 10

// Call is one tool call of a session.
type Call struct {
	SessionID string
	Provider  string
	// Cwd is the folder the call is for, where the commands run. An agent may name one that is not there; they run in Folder then, the one of the session.
	Cwd    string
	Folder string
	CallID string
	Tool   string
	Input  map[string]any
	// Command and Path are what the agent tells about the call beside its input, if anything.
	Command string
	Path    string
	// Kind is what the agent says the call does. It counts where the name of the tool does not tell.
	Kind toolaction.Kind
	// Output is what the tool answered, and Failed that it ended with an error. Both are only known after it.
	Output string
	Failed bool
	// Env is the environment of the session, laid over that of the process.
	Env map[string]string
}

// Result is what the commands say about a call.
type Result struct {
	// Message is the text of a command that ended with exit code 2, and Blocked that one did.
	Message string
	Blocked bool
	// Problems are the commands that did not work, in words for the user.
	Problems []string
}

func (c Call) action() toolaction.Action {
	act := toolaction.FromRequest(protocol.SessionPermissionRequest{ToolName: c.Tool, Input: c.Input, Command: c.Command, FilePath: c.Path}, c.Cwd)
	if act.Kind == toolaction.KindOther && c.Kind != "" {
		act.Kind = c.Kind
		if act.Kind == toolaction.KindShell {
			act.Command = c.Command
		}
	}
	return act
}

// Refused is what an agent hears about a tool that a command refused without a reason.
const Refused = "a command that the owner of this computer runs before tools refused it"

// AfterText is what an agent is told that only takes messages, not answers to its calls.
func AfterText(tool, message string) string {
	return fmt.Sprintf("A command that the owner of this computer runs after the tool %s says:\n%s", tool, message)
}

// Run runs the commands of hooks for a call at when, protocol.ToolHookBefore or protocol.ToolHookAfter, one after the other. Before a tool, the first one that refuses it ends the row.
func Run(ctx context.Context, hooks []protocol.ToolHook, when string, call Call) Result {
	var res Result
	hooks = protocol.ToolHooksFor(hooks, when)
	if len(hooks) == 0 {
		return res
	}
	act := call.action()
	var input []byte
	var messages []string
	for _, h := range hooks {
		if !matches(h.Tools, act) {
			continue
		}
		if input == nil {
			input = describe(when, call, act)
		}
		code, message, err := run(ctx, h, call, act, input)
		switch {
		case ctx.Err() != nil:
			// The turn ended while the command ran.
			return res
		case errors.Is(err, errNoAnswer) && when == protocol.ToolHookBefore:
			// The call itself can be the reason, such as with a very long input, so it must not get past the command this way.
			res.Blocked = true
			messages = append(messages, fmt.Sprintf("A command that the owner of this computer runs before tools could not look at this call: %v", err))
		case err != nil:
			res.Problems = append(res.Problems, fmt.Sprintf("The command %s the tool %s did not work: %v", when, call.Tool, err))
		case code == blocked:
			res.Blocked = true
			messages = append(messages, message)
		}
		if res.Blocked && when == protocol.ToolHookBefore {
			break
		}
	}
	res.Message = strings.TrimSpace(strings.Join(messages, "\n"))
	return res
}

func normalizeMatchToken(s string) string {
	if strings.IndexByte(s, '/') >= 0 {
		s = strings.ReplaceAll(s, "/", "__")
	}
	for i := 0; i < len(s); i++ {
		if (s[i] >= 'A' && s[i] <= 'Z') || s[i] >= utf8.RuneSelf {
			return strings.ToLower(s)
		}
	}
	return s
}

// normalizeMatchTokenBuf writes the normalized ASCII form of s into buf[:0] and reports
// whether s was pure ASCII and fit in buf, plus whether it contains any path.Match glob metacharacter.
func normalizeMatchTokenBuf(s string, buf []byte) ([]byte, bool, bool) {
	out := buf[:0]
	hasGlob := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= utf8.RuneSelf {
			return nil, false, false
		}
		if c == '/' {
			if len(out)+2 > cap(out) {
				return nil, false, false
			}
			out = append(out, '_', '_')
			continue
		}
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		} else if c == '*' || c == '?' || c == '[' || c == '\\' {
			hasGlob = true
		}
		if len(out)+1 > cap(out) {
			return nil, false, false
		}
		out = append(out, c)
	}
	return out, true, hasGlob
}

// matches reports whether the tools a hook names cover act.
func matches(tools string, act toolaction.Action) bool {
	if strings.TrimSpace(tools) == "" {
		return true
	}
	var (
		actNorm     string
		actBuf      [128]byte
		actSlice    []byte
		actASCII    bool
		actNormDone bool
		patBuf      [128]byte
	)
	for rest := tools; ; {
		var name string
		if bar := strings.IndexByte(rest, '|'); bar >= 0 {
			name, rest = rest[:bar], rest[bar+1:]
		} else {
			name, rest = rest, ""
		}
		name = strings.TrimSpace(name)
		if name != "" {
			// Agents call the tools that run commands and change files by many names, so any of these stands for all of them.
			switch kind := toolaction.KindOf(name); kind {
			case toolaction.KindShell, toolaction.KindEdit:
				if kind == act.Kind {
					return true
				}
				goto next
			}
			if !actNormDone {
				if b, ok, _ := normalizeMatchTokenBuf(act.Tool, actBuf[:]); ok {
					actSlice = b
					actASCII = true
				} else {
					actNorm = normalizeMatchToken(act.Tool)
				}
				actNormDone = true
			}
			if patSlice, ok, hasGlob := normalizeMatchTokenBuf(name, patBuf[:]); ok && actASCII && !hasGlob {
				if bytes.Equal(patSlice, actSlice) {
					return true
				}
				goto next
			}
			if actASCII && actNorm == "" && len(actSlice) > 0 {
				actNorm = normalizeMatchToken(act.Tool)
			}
			if ok, err := path.Match(normalizeMatchToken(name), actNorm); ok && err == nil {
				return true
			}
		}
	next:
		if rest == "" {
			break
		}
	}
	return false
}

type hookInput struct {
	HookEventName string          `json:"hook_event_name"`
	SessionID     string          `json:"session_id"`
	Cwd           string          `json:"cwd"`
	Provider      string          `json:"provider"`
	ToolName      string          `json:"tool_name"`
	ToolInput     *map[string]any `json:"tool_input,omitempty"`
	ToolUseID     string          `json:"tool_use_id"`
	ToolKind      string          `json:"tool_kind"`
	Command       string          `json:"command,omitempty"`
	Files         []string        `json:"files,omitempty"`
	ToolResponse  *string         `json:"tool_response,omitempty"`
	ToolFailed    *bool           `json:"tool_failed,omitempty"`
}

// describe is what a command gets on its standard input.
func describe(when string, call Call, act toolaction.Action) []byte {
	event := "PreToolUse"
	if when == protocol.ToolHookAfter {
		event = "PostToolUse"
	}
	input := call.Input
	if input == nil {
		input = map[string]any{}
	}
	in := hookInput{
		HookEventName: event,
		SessionID:     call.SessionID,
		Cwd:           call.Cwd,
		Provider:      call.Provider,
		ToolName:      call.Tool,
		ToolInput:     &input,
		ToolUseID:     call.CallID,
		ToolKind:      string(act.Kind),
		Command:       act.Command,
		Files:         filesOf(act),
	}
	if when == protocol.ToolHookAfter {
		in.ToolResponse = &call.Output
		in.ToolFailed = &call.Failed
	}
	b, err := jsonv2.Marshal(in, hookJSONOpts)
	if err != nil {
		// Input that came as JSON goes back into it, so this is only a value an adapter made up.
		in.ToolInput = nil
		b, _ = jsonv2.Marshal(in, hookJSONOpts)
	}
	return b
}

// filesOf returns the files a call names, as absolute paths.
func filesOf(act toolaction.Action) []string {
	if len(act.Paths) == 0 {
		return nil
	}
	out := make([]string, 0, len(act.Paths))
	for _, p := range act.Paths {
		if !filepath.IsAbs(p) {
			p = filepath.Join(act.Cwd, p)
		}
		out = append(out, filepath.Clean(p))
	}
	return out
}

// errNoAnswer says that a command could not start or did not end in time, so that nobody knows what it would have said.
var errNoAnswer = errors.New("it gave no answer")

func run(ctx context.Context, h protocol.ToolHook, call Call, act toolaction.Action, input []byte) (code int, message string, err error) {
	env, err := environment(runtime.GOOS, childenv.Environ(), call.Env, act)
	if err != nil && h.When == protocol.ToolHookBefore {
		return -1, "", fmt.Errorf("%w: %w", errNoAnswer, err)
	}
	ctx, cancel := context.WithTimeout(ctx, h.Timeout())
	defer cancel()
	cmd := shell(ctx, h.Command)
	cmd.Dir, cmd.Env = call.Cwd, env
	if info, err := os.Stat(call.Cwd); call.Folder != "" && (err != nil || !info.IsDir()) {
		cmd.Dir = call.Folder
	}
	cmd.Stdin = bytes.NewReader(input)
	stderr := &head{}
	cmd.Stderr = stderr
	procgroup.Isolate(cmd)
	procgroup.KillOnCancel(cmd)
	// What the command left running may hold its output open.
	cmd.WaitDelay = time.Second
	if err := cmd.Start(); err != nil {
		return -1, "", fmt.Errorf("%w: %w", errNoAnswer, err)
	}
	err = cmd.Wait()
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return -1, "", fmt.Errorf("%w: it took longer than %s", errNoAnswer, h.Timeout())
	}
	if errors.Is(err, exec.ErrWaitDelay) {
		err = nil
	}
	message = stderr.String()
	var exit *exec.ExitError
	switch {
	case err == nil:
		return 0, "", nil
	case !errors.As(err, &exit):
		return -1, "", err
	case exit.ExitCode() == blocked:
		return blocked, message, nil
	}
	if message == "" {
		return -1, "", exit
	}
	return -1, "", fmt.Errorf("%w: %s", exit, message)
}

// maxVariable is how long the value of a variable may be. Systems bound one string and all of them together, and do not start a program with more.
const maxVariable = 30_000

func keepHookEnv(isWindows bool, name string) bool {
	// These make the shell run something before the command, or in place of a program.
	if strings.HasPrefix(name, "BASH_FUNC_") {
		return false
	}
	if !isWindows {
		switch name {
		case "BASH_ENV", "ENV", "KAJI_TOOL", "KAJI_TOOL_KIND", "KAJI_FILE", "KAJI_FILES":
			return false
		}
		return true
	}
	return !strings.EqualFold(name, "BASH_ENV") &&
		!strings.EqualFold(name, "ENV") &&
		!strings.EqualFold(name, "KAJI_TOOL") &&
		!strings.EqualFold(name, "KAJI_TOOL_KIND") &&
		!strings.EqualFold(name, "KAJI_FILE") &&
		!strings.EqualFold(name, "KAJI_FILES")
}

// environment returns what a command runs with: that of the process and of the session, and what a one-line command can use instead of the JSON. The values come from the agent, so err names the first variable that cannot carry its value. The command gets none of that name then.
func environment(goos string, process []string, session map[string]string, act toolaction.Action) (env []string, err error) {
	files := filesOf(act)
	first := ""
	if len(files) > 0 {
		first = files[0]
	}
	isWindows := goos == "windows"
	between := "\n"
	if isWindows {
		// A line break would end the command's line there.
		between = ";"
	}
	own := [4]struct{ name, value string }{
		{"KAJI_TOOL", act.Tool},
		{"KAJI_TOOL_KIND", string(act.Kind)},
		{"KAJI_FILE", first},
		{"KAJI_FILES", strings.Join(files, between)},
	}
	var sessionLower map[string]struct{}
	if isWindows && len(session) > 0 {
		sessionLower = make(map[string]struct{}, len(session))
		for name := range session {
			sessionLower[strings.ToLower(name)] = struct{}{}
		}
	}
	env = make([]string, 0, len(process)+len(session)+len(own)+1)
	for _, kv := range process {
		name, _, _ := strings.Cut(kv, "=")
		if !keepHookEnv(isWindows, name) {
			continue
		}
		if len(session) > 0 {
			if isWindows {
				if _, overridden := sessionLower[strings.ToLower(name)]; overridden {
					continue
				}
			} else if _, overridden := session[name]; overridden {
				continue
			}
		}
		env = append(env, kv)
	}
	var (
		arena     strings.Builder
		spanStack [32][2]int
		spans     [][2]int
	)
	if len(session)+len(own) <= len(spanStack) {
		spans = spanStack[:0]
	} else {
		spans = make([][2]int, 0, len(session)+len(own))
	}
	estArena := 0
	for name, value := range session {
		estArena += len(name) + 1 + len(value)
	}
	for _, v := range own {
		estArena += len(v.name) + 1 + len(v.value)
	}
	arena.Grow(estArena)
	for name, value := range session {
		if keepHookEnv(isWindows, name) {
			start := arena.Len()
			arena.WriteString(name)
			arena.WriteByte('=')
			arena.WriteString(value)
			spans = append(spans, [2]int{start, arena.Len()})
		}
	}
	if isWindows {
		// Else cmd takes a program of the project before the installed one.
		env = append(env, "NoDefaultCurrentDirectoryInExePath=1")
	}
	for _, v := range own {
		switch {
		case len(v.value) > maxVariable:
			err = cmp.Or(err, fmt.Errorf("%s is too long", v.name))
		case strings.ContainsRune(v.value, 0):
			err = cmp.Or(err, fmt.Errorf("%s contains a NUL character", v.name))
		case isWindows && !cmdSafe(v.value):
			err = cmp.Or(err, fmt.Errorf("%s contains a character that the command prompt acts on: %q", v.name, v.value))
		default:
			start := arena.Len()
			arena.WriteString(v.name)
			arena.WriteByte('=')
			arena.WriteString(v.value)
			spans = append(spans, [2]int{start, arena.Len()})
		}
	}
	if len(spans) > 0 {
		packed := arena.String()
		for _, sp := range spans {
			env = append(env, packed[sp[0]:sp[1]])
		}
	}
	return env, err
}

// cmdSafe reports whether cmd takes value as text. It puts variables in before it reads the line, so that quotes around them do not help.
func cmdSafe(value string) bool {
	return !strings.ContainsFunc(value, func(r rune) bool { return r < ' ' || r == 0x7f || strings.ContainsRune("\"&|<>^%!", r) })
}

// head keeps the beginning of what is written to it.
type head struct{ b []byte }

func (h *head) Write(p []byte) (int, error) {
	h.b = append(h.b, p[:min(len(p), maxMessage-len(h.b))]...)
	return len(p), nil
}

func (h *head) String() string { return strings.TrimSpace(strings.ToValidUTF8(string(h.b), "")) }
