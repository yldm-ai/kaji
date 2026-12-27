//go:build !js

package main

import (
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// --no-headers is a global flag, so a script can rely on every table to leave its header out.
func TestNoHeadersAppliesToEveryTable(t *testing.T) {
	addr := startScriptedDaemon(t, "", map[string]any{
		protocol.MsgProvidersListReq:       []protocol.ProviderSnapshotEntry{{Provider: "claude", Status: protocol.ProviderStatusReady, Models: []protocol.AgentModelDefinition{{ID: "opus", Label: "Opus"}}}},
		protocol.MsgProviderUpdateCheckReq: protocol.ProviderUpdateCheck{Provider: "claude", InstalledVersion: "1.0"},
		protocol.MsgACPCatalogListReq:      []protocol.ACPCatalogEntry{{ID: "goose", Title: "Goose"}},
		protocol.MsgProviderCommandsReq:    []protocol.SlashCommand{{Name: "review", ArgsHint: "[pr]", Description: "Review a change"}},
		protocol.MsgSubagentDefinitionsReq: []protocol.SubagentDefinition{{Mention: "@reviewer", Source: "project", Description: "Reviews a change"}},
		protocol.MsgUsageHistoryReq:        protocol.UsageHistory{Since: new(time.Now()), Rows: []protocol.UsageHistoryRow{{Start: time.Now(), Provider: "claude", Turns: 1}}},
		protocol.MsgScheduleListReq:        []protocol.Schedule{{ID: "sch-1", Name: "Nightly", Cron: "0 3 * * *"}},
		protocol.MsgScheduleHooksReq:       []protocol.WebhookEndpoint{{ID: "wh-1", TargetName: "Nightly", Preset: "github"}},
	})
	for header, args := range map[string][]string{
		"MODEL":     {"provider", "models", "claude"},
		"INSTALLED": {"provider", "check-update"},
		"COMMAND":   {"provider", "acp", "ls"},
		"ARGUMENTS": {"provider", "commands", "claude"},
		"SOURCE":    {"provider", "agents", "claude", "--cwd", t.TempDir()},
		"TURNS":     {"usage", "history", "--by", "provider"},
		"CADENCE":   {"schedule", "ls"},
		"ENDPOINT":  {"schedule", "hooks"},
	} {
		if out, err := runCLI(t, append([]string{"--host", addr, "-o", "table"}, args...)...); err != nil || !strings.Contains(out, header) {
			t.Errorf("kaji %v = %q, %v", args, out, err)
		}
		if out, err := runCLI(t, append([]string{"--host", addr, "-o", "table", "--no-headers"}, args...)...); err != nil || strings.Contains(out, header) {
			t.Errorf("kaji %v --no-headers = %q, %v", args, out, err)
		}
	}
}

// Projects can have names in any language, and the numbers beside them stay in line.
func TestUsageHistoryAlignsWideNames(t *testing.T) {
	now := time.Now()
	addr := startScriptedDaemon(t, "", map[string]any{
		protocol.MsgUsageHistoryReq: protocol.UsageHistory{Since: &now, Rows: []protocol.UsageHistoryRow{
			{Start: now, Provider: "水杉输入法", Turns: 2, InputTokens: 300},
			{Start: now, Provider: "claude", Turns: 1, InputTokens: 20},
		}},
	})
	want := "  水杉输入法  2  300  0  0  -\n      claude  1   20  0  0  -\n       total  3  320  0  0  -\n"
	if out, err := runCLI(t, "--host", addr, "-o", "table", "--no-headers", "usage", "history", "--by", "provider"); err != nil || !strings.HasPrefix(out, want) {
		t.Errorf("usage:\n%s%v, want:\n%s", out, err, want)
	}
}

// A repository prompt shows the path of its file, whose name may be in any language.
func TestPromptListAlignsWideFileNames(t *testing.T) {
	addr := startScriptedDaemon(t, "", map[string]any{
		protocol.MsgPromptListReq: protocol.PromptListResponse{Prompts: []protocol.SavedPrompt{
			{Name: "fix", Title: "Fix it", Scope: protocol.PromptScopeRepo, Source: "修复登录.md"},
			{Name: "plan", Title: "Plan it", Scope: protocol.PromptScopeRepo, Source: "long-plan.md"},
		}},
	})
	want := "fix   repo 修复登录.md   -  Fix it\nplan  repo long-plan.md  -  Plan it\n"
	if out, err := runCLI(t, "--host", addr, "-o", "table", "--no-headers", "prompt", "ls"); err != nil || out != want {
		t.Errorf("prompts:\n%s%v, want:\n%s", out, err, want)
	}
}
