//go:build !js

package main

import (
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// failOn answers requests whose field is not bad.
func failOn(field, bad string, reply func(value string) any) scriptedReply {
	return func(req json.RawMessage) (any, error) {
		var fields map[string]json.RawMessage
		_ = json.Unmarshal(req, &fields)
		var value string
		_ = json.Unmarshal(fields[field], &value)
		if value == bad {
			return nil, errors.New("it is locked")
		}
		return reply(value), nil
	}
}

// A command over several things that ends at one of them says what it did before, which one failed and how many are left.
func TestACommandThatStopsHalfwaySaysWhatItDid(t *testing.T) {
	loop := func(id string) protocol.Schedule {
		return protocol.Schedule{ID: id, TargetSessionID: "se-1", EveryMs: 60000}
	}
	addr := startScriptedDaemon(t, "", map[string]any{
		protocol.MsgFetchSessionsReq:    []protocol.SessionSnapshot{{ID: "se-1"}, {ID: "se-2"}, {ID: "se-3"}},
		protocol.MsgFetchSessionReq:     protocol.SessionSnapshot{ID: "se-1"},
		protocol.MsgDeleteSessionReq:    failOn("sessionId", "se-2", func(string) any { return map[string]any{} }),
		protocol.MsgScheduleListReq:     []protocol.Schedule{loop("sch-1"), loop("sch-2"), loop("sch-3")},
		protocol.MsgScheduleLoopStopReq: failOn("scheduleId", "sch-2", func(id string) any { return loop(id) }),
		protocol.MsgMcpServerSetReq: scriptedReply(func(req json.RawMessage) (any, error) {
			var set protocol.McpServerSetRequest
			if err := json.Unmarshal(req, &set); err != nil || set.Server.Name == "beta" {
				return nil, errors.New("it is locked")
			}
			return protocol.McpServerSetResponse{Server: set.Server}, nil
		}),
	})
	servers := filepath.Join(t.TempDir(), "mcp.json")
	if err := os.WriteFile(servers, []byte(`{"mcpServers": {"alpha": {"command": "a"}, "beta": {"command": "b"}, "gamma": {"command": "c"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		args         []string
		done, failed string
	}{
		{[]string{"delete", "--all"}, "se-1", "se-2"},
		{[]string{"loop", "stop", "--session", "se-1"}, "sch-1", "sch-2"},
		{[]string{"mcp", "import", servers}, "alpha", "beta"},
	} {
		for _, format := range []string{"table", "json"} {
			out, err := runCLI(t, append([]string{"--host", addr, "-o", format}, tc.args...)...)
			if err == nil || !strings.Contains(err.Error(), tc.failed+": ") || !strings.Contains(err.Error(), "it is locked") || !strings.Contains(err.Error(), "1 more not tried") {
				t.Errorf("kaji %v: error %v", tc.args, err)
			}
			if !strings.Contains(out, tc.done) || strings.Contains(out, tc.failed) {
				t.Errorf("kaji %v -o %s printed %q, want only %s", tc.args, format, out, tc.done)
			}
			if format == "json" && !json.Valid([]byte(out)) {
				t.Errorf("kaji %v printed no JSON: %q", tc.args, out)
			}
		}
	}
	// Nothing was done, so there is nothing to print.
	if out, err := runCLI(t, "--host", addr, "-o", "table", "loop", "stop", "sch-2"); err == nil || out != "" {
		t.Errorf("loop stop printed %q, %v", out, err)
	}
}

// Without the saved prompt the editor would open the template of a new one, and saving it would replace the prompt.
func TestPromptEditNeedsItsLookup(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the editor is a Unix command")
	}
	t.Setenv("VISUAL", "true")
	saved := 0
	replies := map[string]any{protocol.MsgPromptUpsertReq: scriptedReply(func(json.RawMessage) (any, error) {
		saved++
		return protocol.PromptUpsertResponse{Prompt: protocol.SavedPrompt{Name: "ship"}}, nil
	})}
	cliFails(t, startScriptedDaemon(t, "", replies), protocol.MsgPromptListReq, "prompt", "edit", "ship")
	if saved != 0 {
		t.Error("the prompt was replaced")
	}
	replies[protocol.MsgPromptListReq] = protocol.PromptListResponse{}
	runCLICapture(t, startScriptedDaemon(t, "", replies), "prompt", "edit", "ship")
	if saved != 1 {
		t.Errorf("a new prompt was saved %d times", saved)
	}
}

// An empty text used to print the memory, and --append won over --set without a word.
func TestGroupMemoryRefusesUnclearText(t *testing.T) {
	addr := startScriptedDaemon(t, "", map[string]any{
		protocol.MsgBotGroupMemoryGetReq: protocol.BotGroupMemorySnapshot{GroupID: "g-1"},
		protocol.MsgBotGroupMemorySetReq: protocol.BotGroupMemorySnapshot{GroupID: "g-1"},
	})
	memory := []string{"bot", "group", "memory", "g-1"}
	cliFails(t, addr, "--set needs a text", append(memory, "--set", "")...)
	cliFails(t, addr, "--append needs a text", append(memory, "--append", " ")...)
	cliFails(t, addr, "[append set]", append(memory, "--set", "new", "--append", "more")...)
	runCLICapture(t, addr, memory...)
	runCLICapture(t, addr, append(memory, "--set", "new")...)
}

func TestTerminalTitleWinsOverAnIDPrefix(t *testing.T) {
	var killed []string
	addr := startScriptedDaemon(t, "", map[string]any{
		protocol.MsgTerminalListReq: []protocol.TerminalInfo{{ID: "term-12", Title: "build"}, {ID: "term-34", Title: "term-1"}},
		protocol.MsgTerminalKillReq: failOn("terminalId", "", func(id string) any {
			killed = append(killed, id)
			return map[string]any{}
		}),
	})
	for _, arg := range []string{"term-1", "term-12", "term-3"} {
		runCLICapture(t, addr, "terminal", "kill", arg)
	}
	if want := []string{"term-34", "term-12", "term-34"}; !slices.Equal(killed, want) {
		t.Errorf("killed %v, want %v", killed, want)
	}
}

func TestSSHTunnelTargetIsNoOption(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake ssh is a shell script")
	}
	bin := t.TempDir()
	log := filepath.Join(bin, "args")
	if err := os.WriteFile(filepath.Join(bin, "ssh"), []byte("#!/bin/sh\nprintf '%s\\n' \"$@\" > '"+log+"'\nexit 255\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	for _, target := range []string{"dev@example.com", "-V"} {
		if _, err := runCLI(t, "ssh-tunnel", "--", target); err == nil {
			t.Error("ssh failed, but the command did not")
		}
		args, err := os.ReadFile(log)
		if err != nil || !strings.HasSuffix(string(args), "\n--\n"+target+"\n") {
			t.Errorf("ssh got %q, %v", args, err)
		}
	}
}

// A result that cannot be written as data used to print nothing and end with success.
func TestAResultThatCannotBeWrittenFails(t *testing.T) {
	for _, format := range []string{"json", "yaml"} {
		root := newRootCmd()
		root.AddCommand(&cobra.Command{Use: "odd", Run: func(*cobra.Command, []string) {
			cmdutil.PrintOutput(map[string]any{"cost": math.NaN()}, func() {})
		}})
		root.SetArgs([]string{"-o", format, "odd"})
		if err := root.Execute(); err == nil || !strings.Contains(err.Error(), "NaN") {
			t.Errorf("%s: %v", format, err)
		}
	}
	runCLICapture(t, startScriptedDaemon(t, "", map[string]any{protocol.MsgPromptListReq: protocol.PromptListResponse{}}), "prompt", "ls")
}

// The daemon lists only a workspace's newest reviews, so a run can go from the list before it ends.
func TestReviewWaitEndsWhenTheRunIsGone(t *testing.T) {
	addr := startScriptedDaemon(t, "", map[string]any{
		protocol.MsgReviewRunReq:  protocol.ReviewRunResponse{Run: protocol.ReviewRun{ID: "rev-1", WorkspaceID: "ws-1", ReviewerSessionID: "se-9", Status: protocol.ReviewStatusRunning}},
		protocol.MsgReviewListReq: protocol.ReviewListResponse{Runs: []protocol.ReviewRun{{ID: "rev-2"}}},
	})
	start := time.Now()
	cliFails(t, addr, "no longer among", "review", "--session", "se-1", "--wait", "--wait-timeout", "8s")
	if took := time.Since(start); took > 7*time.Second {
		t.Errorf("noticed only after %s", took)
	}
}

// The list of modes used to be empty, with success, when the daemon did not answer for the providers or no longer had the session's.
func TestModeListSaysWhyThereIsNone(t *testing.T) {
	session := protocol.SessionSnapshot{ID: "se-1", Provider: "claude"}
	addr := startScriptedDaemon(t, "", map[string]any{
		protocol.MsgFetchSessionReq:  session,
		protocol.MsgProvidersListReq: failOn("", "", func(string) any { return nil }),
	})
	cliFails(t, addr, "it is locked", "session", "mode", "se-1", "--list")
	addr = startScriptedDaemon(t, "", map[string]any{
		protocol.MsgFetchSessionReq:  session,
		protocol.MsgProvidersListReq: []protocol.ProviderSnapshotEntry{{Provider: "codex"}},
	})
	cliFails(t, addr, `unknown provider "claude"`, "session", "mode", "se-1", "--list")
}
