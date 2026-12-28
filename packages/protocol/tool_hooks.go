package protocol

import (
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"time"
)

const (
	MsgToolHooksListReq    = "tool_hooks.list.request"
	MsgToolHooksListResp   = "tool_hooks.list.response"
	MsgToolHooksSaveReq    = "tool_hooks.save.request"
	MsgToolHooksSaveResp   = "tool_hooks.save.response"
	MsgToolHooksDeleteReq  = "tool_hooks.delete.request"
	MsgToolHooksDeleteResp = "tool_hooks.delete.response"
)

// When a ToolHook runs.
const (
	ToolHookBefore = "before"
	ToolHookAfter  = "after"
)

// Tools that a ToolHook names for every agent, whatever the agent calls them.
const (
	ToolHookCommands = "Bash"
	ToolHookEdits    = "Edit"
)

// DefaultToolHookTimeout is how long a ToolHook without a time of its own may take, and MaxToolHookTimeout the longest one can be given.
const (
	DefaultToolHookTimeout = time.Minute
	MaxToolHookTimeout     = 10 * time.Minute
)

// ToolHook is a command of the host's owner that runs before or after the tools of the sessions on that host. It gets the call as JSON on its standard input, in the shape of Claude Code's hooks. Before a tool, exit code 2 refuses the call with what the command wrote to its standard error; after one, it gives that text to the agent. Before a tool, a command that cannot start or takes too long refuses it as well. Any other failure is told in the conversation and changes nothing.
//
// The owner sets them in the app. They are part of the host's configuration and never read from a project.
type ToolHook struct {
	ID string `json:"id" yaml:"id"`
	// When is ToolHookBefore or ToolHookAfter.
	When string `json:"when" yaml:"when"`
	// Tools names the tools, separated by "|" and with "*" for any text; empty means every tool. ToolHookCommands and ToolHookEdits stand for every tool that runs a command or changes files.
	Tools   string `json:"tools,omitempty" yaml:"tools,omitempty"`
	Command string `json:"command" yaml:"command"`
	// TimeoutSec is how long the command may take, 0 for DefaultToolHookTimeout.
	TimeoutSec int  `json:"timeoutSec,omitempty" yaml:"timeout_sec,omitempty"`
	Disabled   bool `json:"disabled,omitempty" yaml:"disabled,omitempty"`
}

// Timeout is how long the hook's command may take.
func (h ToolHook) Timeout() time.Duration {
	if h.TimeoutSec <= 0 {
		return DefaultToolHookTimeout
	}
	return min(time.Duration(h.TimeoutSec)*time.Second, MaxToolHookTimeout)
}

// Validate reports what keeps the hook from being used.
func (h ToolHook) Validate() error {
	switch {
	case h.When != ToolHookBefore && h.When != ToolHookAfter:
		return fmt.Errorf("a hook runs %q or %q a tool, not %q", ToolHookBefore, ToolHookAfter, h.When)
	case strings.TrimSpace(h.Command) == "":
		return errors.New("a hook needs a command")
	case strings.ContainsRune(h.Command, 0):
		return errors.New("the command contains a NUL character")
	case !validToolPattern(h.Tools):
		return fmt.Errorf("%q is no pattern for tools", h.Tools)
	case h.TimeoutSec < 0 || time.Duration(h.TimeoutSec)*time.Second > MaxToolHookTimeout:
		return fmt.Errorf("a hook may take up to %d seconds", int(MaxToolHookTimeout.Seconds()))
	}
	return nil
}

// validToolPattern reports whether tools can match anything. One that cannot be read would leave its command silently without a tool.
func validToolPattern(tools string) bool {
	_, err := path.Match(tools, "")
	return err == nil
}

// ToolHooksFor returns the hooks that run at when, in the order they were set.
func ToolHooksFor(hooks []ToolHook, when string) []ToolHook {
	return slices.DeleteFunc(slices.Clone(hooks), func(h ToolHook) bool { return h.Disabled || h.When != when })
}

// ToolHooksResponse lists the host's hooks in the order they run.
type ToolHooksResponse struct {
	Hooks []ToolHook `json:"hooks"`
}

// ToolHookSaveRequest adds Hook, or replaces the one with its ID.
type ToolHookSaveRequest struct {
	Hook ToolHook `json:"hook"`
}

type ToolHookDeleteRequest struct {
	ID string `json:"id"`
}
