//go:build !js

package main

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// A flag that cannot do what it says is refused instead of answered with "Updated".
func TestCLIScheduleRefusesFlagsWithoutEffect(t *testing.T) {
	d := startCLIDaemon(t)
	runCLICapture(t, d.Addr(), "bot", "create", "Helper", "--provider", "demo")
	ofBot := cliJSON[protocol.Schedule](t, d.Addr(), "schedule", "create", "Report", "--cron", "0 0 1 1 *", "--bot", "helper")
	for _, flag := range [][]string{{"--provider", "demo"}, {"--profile", "x"}, {"--model", "kaji-fast"}, {"--mode", "plan"}, {"--thinking", "high"}, {"--cwd", t.TempDir()}, {"--isolation", "worktree"}, {"--archive-on-finish"}} {
		cliFails(t, d.Addr(), "do not apply to the schedule of a bot", append([]string{"schedule", "update", ofBot.ID}, flag...)...)
	}
	if sc := cliJSON[protocol.Schedule](t, d.Addr(), "schedule", "update", ofBot.ID, "--name", "Yearly"); sc.Name != "Yearly" || sc.BotID != ofBot.BotID {
		t.Errorf("renamed %+v", sc)
	}

	sc := cliJSON[protocol.Schedule](t, d.Addr(), "schedule", "create", "hello", "--provider", "demo", "--cwd", t.TempDir(), "--every", "1d")
	for _, flag := range []string{"--every", "--cron", "--at", "--expires-in"} {
		cliFails(t, d.Addr(), "the value is empty", "schedule", "update", sc.ID, flag, "")
	}
	cliFails(t, d.Addr(), "no-max-runs", "schedule", "update", sc.ID, "--max-runs", "3", "--no-max-runs")
	cliFails(t, d.Addr(), "no-expires-in", "schedule", "update", sc.ID, "--expires-in", "2d", "--no-expires-in")
	// Without the value the session would run as another agent, or without an end.
	cliFails(t, d.Addr(), "the value is empty", "schedule", "create", "hello", "--every", "1d", "--cwd", t.TempDir(), "--provider", "demo", "--expires-in", "")
	cliFails(t, d.Addr(), "the value is empty", "schedule", "create", "hello", "--every", "1d", "--bot", "")
	cliFails(t, d.Addr(), "the value is empty", "heartbeat", "create", "hello", "--session", "se-1", "--every", "1h", "--expires-in", "")
	if list := cliJSON[[]protocol.Schedule](t, d.Addr(), "schedule", "ls"); len(list) != 2 {
		t.Errorf("%d schedules, want the two that were created", len(list))
	}
}

func TestCLITerminalCaptureTakesOneStart(t *testing.T) {
	cliFails(t, "127.0.0.1:1", "scrollback", "terminal", "capture", "term-1", "--scrollback", "--start", "5")
}
