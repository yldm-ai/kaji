//go:build !js

package toolhooks

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"

	jsonv2 "github.com/go-json-experiment/json"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Codex asks no client before a tool that its mode allows; only its own hooks see every call. So Kaji gives it one for before and one for after a tool, which run the kaji command line with the session's hooks from a file (ServeCodex).

// CodexSession is the file that ServeCodex reads.
type CodexSession struct {
	SessionID string `json:"sessionId"`
	Provider  string `json:"provider"`
	// Cwd is the folder of the session.
	Cwd   string              `json:"cwd"`
	Hooks []protocol.ToolHook `json:"hooks"`
}

// CodexSubcommand is the command of the kaji command line that calls ServeCodex.
const CodexSubcommand = "_tool-hook"

// Sum names the content of the file of a CodexSession.
func Sum(content []byte) string {
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:])
}

// CodexCommand is the command that Codex runs for the hooks at when. cli is the kaji command line, file a CodexSession and sum the Sum of it. Codex runs this outside the sandbox of the agent, which may be able to write to the file; it trusts the command as it stands here, so that the sum makes the trust cover the content.
func CodexCommand(cli, when, file, sum string) string {
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
	if runtime.GOOS == "windows" {
		// No path contains a double quote there.
		quote = func(s string) string { return `"` + s + `"` }
	}
	return quote(cli) + " " + CodexSubcommand + " " + when + " " + quote(file) + " " + sum
}

// ServeCodex runs the hooks of file, whose content has sum, for the call that Codex describes on in, and returns the exit code that tells Codex the answer. A tool whose hooks cannot be read does not run.
func ServeCodex(ctx context.Context, when, file, sum string, in io.Reader, out, errOut io.Writer) int {
	problem := func(text string) int {
		// Codex passes this on as a warning and goes on.
		_ = jsonv2.MarshalWrite(out, struct {
			SystemMessage string `json:"systemMessage"`
		}{SystemMessage: text}, hookJSONOpts)
		return 0
	}
	unread := func(err error) int {
		text := fmt.Sprintf("The commands that the owner of this computer runs %s tools did not run: %v", when, err)
		if when == protocol.ToolHookAfter {
			return problem(text)
		}
		fmt.Fprintln(errOut, text)
		return blocked
	}
	var session CodexSession
	raw, err := os.ReadFile(file)
	if err == nil && Sum(raw) != sum {
		err = fmt.Errorf("%s was changed", file)
	}
	if err == nil {
		err = jsonv2.Unmarshal(raw, &session, hookJSONOpts)
	}
	if err != nil {
		return unread(err)
	}
	var call struct {
		Cwd      string          `json:"cwd"`
		Tool     string          `json:"tool_name"`
		Input    map[string]any  `json:"tool_input"`
		ID       string          `json:"tool_use_id"`
		Response json.RawMessage `json:"tool_response"`
	}
	if err := jsonv2.UnmarshalRead(in, &call, hookJSONOpts); err != nil {
		return unread(err)
	}
	c := Call{SessionID: session.SessionID, Provider: session.Provider, Cwd: call.Cwd, Folder: session.Cwd, CallID: call.ID, Tool: call.Tool, Input: call.Input}
	if patch, ok := call.Input["command"].(string); ok && strings.HasPrefix(strings.TrimSpace(patch), "*** Begin Patch") {
		files := patchedFiles(patch)
		c.Input = map[string]any{"patch": patch, "files": files}
	}
	if jsonv2.Unmarshal(call.Response, &c.Output, hookJSONOpts) != nil {
		c.Output = string(call.Response)
	}
	res := Run(ctx, session.Hooks, when, c)
	if res.Blocked && (res.Message != "" || when == protocol.ToolHookBefore) {
		// Codex takes the code for a failure and goes on when there is no text.
		fmt.Fprintln(errOut, cmp.Or(res.Message, Refused))
		return blocked
	}
	if len(res.Problems) > 0 {
		return problem(strings.Join(res.Problems, "\n"))
	}
	return 0
}

var patchFileHeaders = [...]string{"*** Add File: ", "*** Update File: ", "*** Move to: ", "*** Delete File: "}

// patchedFiles returns the files that a patch of Codex names, in the shape of the edits of other agents.
func patchedFiles(patch string) []any {
	var out []any
	for line := range strings.Lines(patch) {
		if !strings.HasPrefix(line, "*** ") {
			continue
		}
		trimmed := strings.TrimRight(line, "\r\n")
		for _, head := range patchFileHeaders {
			if name, ok := strings.CutPrefix(trimmed, head); ok {
				out = append(out, map[string]any{"path": strings.TrimSpace(name)})
				break
			}
		}
	}
	return out
}
