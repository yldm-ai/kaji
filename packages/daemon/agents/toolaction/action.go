//go:build !js

// Package toolaction says what a tool call of any agent does. Each harness names its tools and their input in its own way; a call is normalized into an Action.
package toolaction

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/yldm-ai/kaji/packages/protocol"
	"mvdan.cc/sh/v3/syntax"
)

// Kind classifies what a tool request does.
type Kind string

const (
	KindRead    Kind = "read"
	KindEdit    Kind = "edit"
	KindShell   Kind = "shell"
	KindNetwork Kind = "network"
	KindOther   Kind = "other"
)

// Action is a harness-independent view of one tool permission request.
type Action struct {
	Kind Kind
	Tool string
	// Paths are the files the tool reads or writes, as the harness reported them (relative paths resolve against Cwd).
	Paths []string
	// Command is the shell source of a KindShell action.
	Command string
	// Input is what a KindNetwork or KindOther tool is called with.
	Input map[string]any
	// Cwd is where the action runs: the folder that the call names, otherwise the agent's.
	Cwd string
}

// toolKinds maps normalized tool names (lowercased, separators stripped) to their Kind across harnesses
// (Claude Code, Codex, OpenCode, ACP agents and Pi).
var toolKinds = map[string]Kind{
	// Read-only tools
	"read": KindRead, "readfile": KindRead, "view": KindRead, "glob": KindRead, "grep": KindRead,
	"ls": KindRead, "list": KindRead, "listdir": KindRead, "listdirectory": KindRead,
	"notebookread": KindRead, "search": KindRead, "find": KindRead, "codebasesearch": KindRead, "filesearch": KindRead,
	"todowrite": KindRead, "todoread": KindRead, "task": KindRead, "bashoutput": KindRead, "killshell": KindRead, "killbash": KindRead,
	// Edit tools
	"edit": KindEdit, "write": KindEdit, "multiedit": KindEdit, "notebookedit": KindEdit,
	"writefile": KindEdit, "editfile": KindEdit, "create": KindEdit, "patch": KindEdit,
	"applypatch": KindEdit, "strreplace": KindEdit, "strreplaceeditor": KindEdit, "codexfilechange": KindEdit,
	// Shell tools
	"bash": KindShell, "shell": KindShell, "codexbash": KindShell, "exec": KindShell, "execute": KindShell,
	"runterminalcmd": KindShell, "terminal": KindShell, "runcommand": KindShell, "command": KindShell,
	// Network tools
	"webfetch": KindNetwork, "websearch": KindNetwork, "fetch": KindNetwork, "searchweb": KindNetwork,
}

// pathKeys are the input fields harnesses use for a tool's file path.
var (
	pathKeys         = [...]string{"file_path", "filePath", "filepath", "path", "Path", "notebook_path", "abs_path", "target_file", "grantRoot"}
	multiPathKeys    = [...]string{"changes", "files", "edits"}
	toolNameReplacer = strings.NewReplacer("_", "", "-", "", " ", "")
)

// FromRequest normalizes a provider's permission request; cwd is the agent's working directory.
func FromRequest(req protocol.SessionPermissionRequest, cwd string) Action {
	a := Action{Tool: req.ToolName, Cwd: cwd}
	input := req.Input
	meta, _ := input["metadata"].(map[string]any)
	if dir := firstString(input, "cwd", "Cwd"); dir != "" {
		a.Cwd = folder(dir, cwd)
	}
	command := strings.TrimSpace(req.Command)
	if command == "" {
		command = strings.TrimSpace(firstString(input, "command", "cmd"))
	}
	if command == "" {
		command = strings.TrimSpace(firstString(meta, "command"))
	}
	if command == "" {
		// Codex and some ACP agents send the command as an argv array.
		if argv, ok := input["command"].([]any); ok {
			command = joinArgv(argv)
		}
	}
	a.Paths = collectPaths(req, input, meta)

	kind, hasDoubleUnderscore := classifyTool(req.ToolName)
	switch kind {
	case KindRead, KindEdit, KindNetwork:
		a.Kind = kind
	case KindShell:
		a.Kind = KindShell
		if command == "" {
			// OpenCode puts a bash request's command in its patterns.
			command = strings.TrimSpace(firstString(input, "pattern"))
			if command == "" {
				if pats, ok := input["patterns"].([]any); ok && len(pats) == 1 {
					command, _ = pats[0].(string)
				}
			}
		}
	default:
		if command != "" && !hasDoubleUnderscore {
			// Harnesses that title their tools freely (ACP) still send a plain shell command; an MCP tool's (mcp__server__tool) command argument means whatever its server makes of it, possibly on another machine, so it is never classified as a local shell command.
			a.Kind = KindShell
		} else {
			a.Kind = KindOther
		}
	}
	switch a.Kind {
	case KindShell:
		a.Command = command
	case KindNetwork, KindOther:
		a.Input = input
	}
	return a
}

// folder is where a call runs that names dir, which may be relative to cwd, the agent's working directory.
func folder(dir, cwd string) string {
	if dir == "~" || strings.HasPrefix(dir, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			dir = filepath.Join(home, dir[1:])
		}
	}
	switch {
	case filepath.IsAbs(dir):
		return dir
	case cwd == "":
		return ""
	}
	return filepath.Join(cwd, dir)
}

// KindOf returns what the tool that an agent calls name does, as far as the name alone tells.
func KindOf(name string) Kind {
	kind, _ := classifyTool(name)
	return kind
}

// classifyTool normalizes name onto a stack buffer for ASCII inputs and looks up toolKinds
// with zero allocations, also reporting whether the normalized name contains "__".
func classifyTool(name string) (Kind, bool) {
	name = strings.TrimSpace(name)
	var buf [64]byte
	if len(name) <= len(buf) {
		namespaced := false
		hasDoubleUnderscore := false
		needsEdit := false
		for i := 0; i < len(name); i++ {
			c := name[i]
			if c >= utf8.RuneSelf {
				goto slow
			}
			if c == '/' || c == '.' {
				namespaced = true
			} else if c == '_' && i+1 < len(name) && name[i+1] == '_' {
				namespaced = true
				hasDoubleUnderscore = true
			}
			if (c >= 'A' && c <= 'Z') || c == '_' || c == '-' || c == ' ' {
				needsEdit = true
			}
		}
		if namespaced {
			// Namespaced tools (containing '/', '.', or '__') never match built-in toolKinds keys.
			return KindOther, hasDoubleUnderscore
		}
		if !needsEdit {
			if k, ok := toolKinds[name]; ok {
				return k, false
			}
			return KindOther, false
		}
		n := 0
		for i := 0; i < len(name); i++ {
			c := name[i]
			if c == '_' || c == '-' || c == ' ' {
				continue
			}
			if c >= 'A' && c <= 'Z' {
				c += 'a' - 'A'
			}
			buf[n] = c
			n++
		}
		if k, ok := toolKinds[string(buf[:n])]; ok {
			return k, false
		}
		return KindOther, false
	}
slow:
	norm := normalizeTool(name)
	if k, ok := toolKinds[norm]; ok {
		return k, strings.Contains(norm, "__")
	}
	return KindOther, strings.Contains(norm, "__")
}

// Target is the command or first path an action names, on one line and shortened for display.
func (a Action) Target() string {
	if a.Kind == KindShell {
		return displayTarget(a.Command)
	}
	if len(a.Paths) > 0 {
		return displayTarget(a.Paths[0])
	}
	return ""
}

func collectPaths(req protocol.SessionPermissionRequest, input, meta map[string]any) []string {
	var out []string
	var seen map[string]bool
	add := func(p string) {
		p = strings.TrimSpace(p)
		if p == "" {
			return
		}
		if seen != nil {
			if seen[p] {
				return
			}
			seen[p] = true
			out = append(out, p)
			return
		}
		if slices.Contains(out, p) {
			return
		}
		out = append(out, p)
		if len(out) >= 4 {
			seen = make(map[string]bool, 8)
			for _, existing := range out {
				seen[existing] = true
			}
		}
	}
	if req.FilePath != "" {
		add(req.FilePath)
	}
	if len(input) > 0 {
		for _, k := range pathKeys {
			if s, ok := input[k].(string); ok && s != "" {
				add(s)
			}
		}
	}
	if len(meta) > 0 {
		for _, k := range pathKeys {
			if s, ok := meta[k].(string); ok && s != "" {
				add(s)
			}
		}
	}
	if len(input) > 0 {
		// Codex file change approvals and MultiEdit-style inputs list one entry per file.
		for _, key := range multiPathKeys {
			switch v := input[key].(type) {
			case map[string]any:
				for p := range v {
					add(p)
				}
			case []any:
				for _, item := range v {
					if m, ok := item.(map[string]any); ok {
						for _, k := range pathKeys {
							if s, ok := m[k].(string); ok && s != "" {
								add(s)
							}
						}
					}
				}
			}
		}
	}
	return out
}

func normalizeTool(name string) string {
	name = strings.TrimSpace(name)
	// Fast path for ASCII tool names without allocating strings.NewReplacer.
	var buf [64]byte
	if len(name) <= len(buf) {
		namespaced := false
		needsEdit := false
		for i := 0; i < len(name); i++ {
			c := name[i]
			if c >= utf8.RuneSelf {
				goto slow
			}
			if c == '/' || c == '.' || (c == '_' && i+1 < len(name) && name[i+1] == '_') {
				namespaced = true
			}
			if (c >= 'A' && c <= 'Z') || c == '_' || c == '-' || c == ' ' {
				needsEdit = true
			}
		}
		if !needsEdit {
			return name
		}
		if namespaced {
			hasUpper := false
			for i := 0; i < len(name); i++ {
				c := name[i]
				if c >= 'A' && c <= 'Z' {
					c += 'a' - 'A'
					hasUpper = true
				}
				buf[i] = c
			}
			if !hasUpper {
				return name
			}
			return string(buf[:len(name)])
		}
		n := 0
		for i := 0; i < len(name); i++ {
			c := name[i]
			if c == '_' || c == '-' || c == ' ' {
				continue
			}
			if c >= 'A' && c <= 'Z' {
				c += 'a' - 'A'
			}
			buf[n] = c
			n++
		}
		return string(buf[:n])
	}
slow:
	name = strings.ToLower(name)
	// MCP tools (mcp__server__tool) and namespaced tools are never mistaken for built-in ones.
	if strings.Contains(name, "__") || strings.Contains(name, "/") || strings.Contains(name, ".") {
		return name
	}
	return toolNameReplacer.Replace(name)
}

func firstString(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if s, ok := m[k].(string); ok && s != "" {
			return s
		}
	}
	return ""
}

func joinArgv(argv []any) string {
	parts := make([]string, 0, len(argv))
	for _, v := range argv {
		s, ok := v.(string)
		if !ok {
			return ""
		}
		parts = append(parts, s)
	}
	// A ["bash", "-lc", "<script>"] wrapper reviews the script itself.
	if len(parts) == 3 && (parts[1] == "-lc" || parts[1] == "-c") && (filepath.Base(parts[0]) == "bash" || filepath.Base(parts[0]) == "sh" || filepath.Base(parts[0]) == "zsh") {
		return parts[2]
	}
	quoted := make([]string, len(parts))
	for i, p := range parts {
		// An argument Bash cannot carry (a NUL byte) leaves the command unreadable, which the classifier sends to review.
		q, err := syntax.Quote(p, syntax.LangBash)
		if err != nil {
			return ""
		}
		quoted[i] = q
	}
	return strings.Join(quoted, " ")
}

// maxDisplayTargetRunes is how much of a command or path Target shows.
const maxDisplayTargetRunes = 160

func displayTarget(s string) string {
	// Fast path: clean ASCII single-spaced string within maxDisplayTargetRunes needs zero allocations.
	if n := len(s); n > 0 && n <= maxDisplayTargetRunes && s[0] != ' ' && s[n-1] != ' ' {
		clean := true
		prevSpace := false
		for i := 0; i < n; i++ {
			c := s[i]
			if c >= utf8.RuneSelf || c < 0x20 || c == 0x7f {
				clean = false
				break
			}
			if c == ' ' {
				if prevSpace {
					clean = false
					break
				}
				prevSpace = true
			} else {
				prevSpace = false
			}
		}
		if clean {
			return s
		}
	}
	var b strings.Builder
	b.Grow(min(len(s), maxDisplayTargetRunes+4))
	runeCount := 0
	pendingSpace := false
	wroteAny := false
	for _, r := range s {
		if unicode.IsSpace(r) {
			if wroteAny {
				pendingSpace = true
			}
			continue
		}
		if pendingSpace {
			if runeCount == maxDisplayTargetRunes {
				b.WriteString("…")
				return b.String()
			}
			b.WriteByte(' ')
			runeCount++
			pendingSpace = false
		}
		if runeCount == maxDisplayTargetRunes {
			b.WriteString("…")
			return b.String()
		}
		b.WriteRune(r)
		wroteAny = true
		runeCount++
	}
	return b.String()
}
