//go:build !js

package providers

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"slices"

	"github.com/yldm-ai/kaji/packages/daemon/agents/toolhooks"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// ToolHooks are the owner's commands around the tools of a turn.
type ToolHooks struct {
	Hooks []protocol.ToolHook `json:"hooks,omitempty"`
	// CLI is the kaji command line on this host, which Codex runs the commands with.
	CLI string `json:"cli,omitempty"`
	// Dir is where Codex's list of the commands is kept, out of the reach of its sandbox. Empty means the folder for temporary files.
	Dir string `json:"dir,omitempty"`
}

// any reports whether a command is turned on.
func (h ToolHooks) any() bool {
	return slices.ContainsFunc(h.Hooks, func(h protocol.ToolHook) bool { return !h.Disabled })
}

// guard reports whether a command may refuse a tool, so that the agent must not work without them.
func (h ToolHooks) guard() bool {
	return len(protocol.ToolHooksFor(h.Hooks, protocol.ToolHookBefore)) > 0
}

// Missing says that the commands do not run for a turn, for the reason why. A turn that they guard does not start then.
func (h ToolHooks) Missing(sink EventSink, why string) error {
	if !h.any() {
		return nil
	}
	text := "The commands around tools cannot run, because " + why
	if h.guard() {
		return errors.New(text + ". One of them may refuse tools, so the turn was not started.")
	}
	sink.OnNotice("warning", text+".")
	return nil
}

// ToolHookRunner is implemented by providers that run TurnRequest.ToolHooks for every tool of their agent. For any other the caller runs them for what the agent asks about and reports.
type ToolHookRunner interface {
	RunsToolHooks() bool
}

// RunsToolHooks reports whether p runs TurnRequest.ToolHooks by itself.
func RunsToolHooks(p Provider) bool {
	r, ok := p.(ToolHookRunner)
	return ok && r.RunsToolHooks()
}

func (c *ClaudeProvider) RunsToolHooks() bool  { return true }
func (c *CodexProvider) RunsToolHooks() bool   { return true }
func (p *KajiProvider) RunsToolHooks() bool    { return true }
func (p *profileProvider) RunsToolHooks() bool { return RunsToolHooks(p.turns) }

// runToolHooks runs the turn's commands for a call at when and tells sink, which may be nil, of those that did not work.
func (r TurnRequest) runToolHooks(ctx context.Context, sink EventSink, when string, call toolhooks.Call) toolhooks.Result {
	if len(r.ToolHooks.Hooks) == 0 {
		return toolhooks.Result{}
	}
	call.SessionID, call.Provider = r.SessionID, cmp.Or(r.Launch.ProfileID, call.Provider)
	call.Cwd, call.Folder = cmp.Or(call.Cwd, r.Cwd), r.Cwd
	call.Env = maps.Clone(r.Env)
	if call.Env == nil {
		call.Env = map[string]string{}
	}
	maps.Copy(call.Env, r.LaunchEnv)
	res := toolhooks.Run(ctx, r.ToolHooks.Hooks, when, call)
	if sink != nil {
		for _, p := range res.Problems {
			sink.OnNotice("warning", p)
		}
	}
	return res
}

// ToolRefusal is what the agent hears about a tool that a command refused.
func ToolRefusal(res toolhooks.Result) string {
	return cmp.Or(res.Message, toolhooks.Refused)
}

// claudeHookEvents are the events that Claude Code is told to call Kaji for, by when a hook runs. It has one event for a tool that worked and one for a tool that failed.
var claudeHookEvents = map[string][]string{
	protocol.ToolHookBefore: {"PreToolUse"},
	protocol.ToolHookAfter:  {"PostToolUse", "PostToolUseFailure"},
}

// claudeHookSeconds is how long Claude Code waits for the answer to one call. Each command has a shorter time of its own.
const claudeHookSeconds = 3600

// claudeHooks is what Claude Code has to be told about the turn's commands when it starts, nil without any. Which tools they are for is Kaji's to decide, call by call, so a changed command needs no new process.
func claudeHooks(req TurnRequest) map[string]any {
	out := map[string]any{}
	for when, events := range claudeHookEvents {
		if len(protocol.ToolHooksFor(req.ToolHooks.Hooks, when)) == 0 {
			continue
		}
		for _, event := range events {
			out[event] = []any{map[string]any{"hookCallbackIds": []string{when}, "timeout": claudeHookSeconds}}
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// claudeHookAnswer runs the turn's commands for a call that Claude Code tells of and returns its answer.
func claudeHookAnswer(ctx context.Context, req TurnRequest, sink EventSink, when string, in map[string]any) map[string]any {
	call := toolhooks.Call{Provider: "claude"}
	call.Cwd, _ = in["cwd"].(string)
	call.Tool, _ = in["tool_name"].(string)
	call.CallID, _ = in["tool_use_id"].(string)
	call.Input, _ = in["tool_input"].(map[string]any)
	if when == protocol.ToolHookAfter {
		if text, ok := in["error"].(string); ok {
			call.Output, call.Failed = text, true
		} else if text, ok := in["tool_response"].(string); ok {
			call.Output = text
		} else if b, err := json.Marshal(in["tool_response"]); err == nil {
			call.Output = string(b)
		}
	}
	res := req.runToolHooks(ctx, sink, when, call)
	switch {
	case !res.Blocked:
		return map[string]any{}
	case when == protocol.ToolHookBefore:
		return map[string]any{"hookSpecificOutput": map[string]any{"hookEventName": "PreToolUse", "permissionDecision": "deny", "permissionDecisionReason": ToolRefusal(res)}}
	case res.Message == "":
		return map[string]any{}
	case call.Failed:
		return map[string]any{"hookSpecificOutput": map[string]any{"hookEventName": "PostToolUseFailure", "additionalContext": res.Message}}
	}
	return map[string]any{"decision": "block", "reason": res.Message}
}

// codexHooks are the hooks that Codex is started with for the turn's commands, by its name of the event, and the file they read. remove deletes the file.
func codexHooks(req TurnRequest, sink EventSink) (hooks map[string]any, remove func(), err error) {
	remove = func() {}
	if !req.ToolHooks.any() {
		return nil, remove, nil
	}
	if req.ToolHooks.CLI == "" {
		return nil, remove, req.ToolHooks.Missing(sink, "the kaji command is not installed")
	}
	content, err := json.Marshal(toolhooks.CodexSession{SessionID: req.SessionID, Provider: cmp.Or(req.Launch.ProfileID, "codex"), Cwd: req.Cwd, Hooks: req.ToolHooks.Hooks})
	if err != nil {
		return nil, remove, err
	}
	if req.ToolHooks.Dir != "" {
		if err := os.MkdirAll(req.ToolHooks.Dir, 0o700); err != nil {
			return nil, remove, err
		}
	}
	f, err := os.CreateTemp(req.ToolHooks.Dir, "kaji-tool-hooks-*.json")
	if err != nil {
		return nil, remove, err
	}
	remove = func() { _ = os.Remove(f.Name()) }
	_, err = f.Write(content)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		remove()
		return nil, func() {}, err
	}
	hooks = map[string]any{}
	for when, event := range map[string]string{protocol.ToolHookBefore: "PreToolUse", protocol.ToolHookAfter: "PostToolUse"} {
		if len(protocol.ToolHooksFor(req.ToolHooks.Hooks, when)) > 0 {
			hooks[event] = []any{map[string]any{"hooks": []any{map[string]any{"type": "command", "command": toolhooks.CodexCommand(req.ToolHooks.CLI, when, f.Name(), toolhooks.Sum(content)), "timeout": claudeHookSeconds}}}}
		}
	}
	return hooks, remove, nil
}

// codexHookFlags gives Codex the hooks when it starts, which is where hooks/list reads them from.
func codexHookFlags(hooks map[string]any) []string {
	if len(hooks) == 0 {
		return nil
	}
	// A trusted project can turn all hooks off in its .codex/config.toml, which counts less than this.
	args := []string{"-c", "features.hooks=true"}
	for _, event := range slices.Sorted(maps.Keys(hooks)) {
		if v, ok := tomlValue(hooks[event]); ok {
			args = append(args, "-c", "hooks."+event+"="+v)
		}
	}
	return args
}

// trustCodexHooks puts the hooks in the thread's config with Codex's trust in them. Codex runs no hook that was not looked at, and this names just Kaji's own by their hash: those of the project, or of the user, stay as they are.
func trustCodexHooks(ctx context.Context, call func(context.Context, string, any) (json.RawMessage, error), cwd string, hooks, config map[string]any) error {
	raw, err := call(ctx, "hooks/list", map[string]any{"cwds": []string{cwd}})
	if err != nil {
		return err
	}
	var list struct {
		Data []struct {
			Hooks []struct {
				Key    string `json:"key"`
				Source string `json:"source"`
				Hash   string `json:"currentHash"`
			} `json:"hooks"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &list); err != nil {
		return err
	}
	off, err := codexUserHooksOff(ctx, call, cwd)
	if err != nil {
		return err
	}
	state := map[string]any{}
	trusted := 0
	for _, entry := range list.Data {
		for _, h := range entry.Hooks {
			switch {
			case h.Source == "sessionFlags" && h.Hash != "":
				state[h.Key] = map[string]any{"enabled": true, "trusted_hash": h.Hash}
				trusted++
			case off:
				state[h.Key] = map[string]any{"enabled": false}
			}
		}
	}
	if trusted < len(hooks) {
		return errors.New("it does not know them")
	}
	own, _ := config["hooks"].(map[string]any)
	merged := maps.Clone(own)
	if merged == nil {
		merged = map[string]any{}
	}
	for event, groups := range hooks {
		// Kaji's come first: Codex names a hook by its place.
		theirs, _ := own[event].([]any)
		merged[event] = append(slices.Clone(groups.([]any)), theirs...)
	}
	if theirs, ok := own["state"].(map[string]any); ok {
		theirs = maps.Clone(theirs)
		maps.Copy(theirs, state)
		state = theirs
	}
	merged["state"] = state
	config["hooks"] = merged
	return nil
}

// codexUserHooksOff reports whether the user turned Codex's hooks off, so that turning them on for Kaji's does not bring back the others.
func codexUserHooksOff(ctx context.Context, call func(context.Context, string, any) (json.RawMessage, error), cwd string) (bool, error) {
	raw, err := call(ctx, "config/read", map[string]any{"cwd": cwd, "includeLayers": true})
	if err != nil {
		return false, err
	}
	var read struct {
		Layers []struct {
			Name struct {
				Type string `json:"type"`
			} `json:"name"`
			Config struct {
				Features map[string]any `json:"features"`
			} `json:"config"`
		} `json:"layers"`
	}
	if err := json.Unmarshal(raw, &read); err != nil {
		return false, err
	}
	for _, l := range read.Layers {
		if on, ok := l.Config.Features["hooks"].(bool); ok && !on && l.Name.Type == "user" {
			return true, nil
		}
	}
	return false, nil
}

// codexHookProblems returns what Codex says went wrong with one of Kaji's hooks.
func codexHookProblems(params map[string]any) []string {
	run, _ := params["run"].(map[string]any)
	if source, _ := run["source"].(string); source != "sessionFlags" {
		return nil
	}
	var out []string
	entries, _ := run["entries"].([]any)
	for _, e := range entries {
		entry, _ := e.(map[string]any)
		if kind, _ := entry["kind"].(string); kind == "warning" || kind == "error" {
			if text, _ := entry["text"].(string); text != "" {
				out = append(out, text)
			}
		}
	}
	return out
}
