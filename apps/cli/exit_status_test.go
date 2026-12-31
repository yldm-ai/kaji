//go:build !js

package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A command whose work failed says so with its exit status, which is all a script sees.
func TestCommandsFailWhenTheirWorkFailed(t *testing.T) {
	proposal := &protocol.PluginUpdateProposal{PluginID: "notes", Kind: "git"}
	for _, tc := range []struct {
		name    string
		replies map[string]any
		want    string
		args    []string
	}{
		{"hub status without an answer", nil, "unexpected request", []string{"hub", "status"}},
		{"cleanup that failed", map[string]any{
			protocol.MsgWorkspaceCleanupRunReq: protocol.WorkspaceCleanupRun{Failed: 1, Rows: []protocol.WorkspaceCleanupRunRow{{WorkspaceID: "ws-1", Outcome: protocol.CleanupFailed, Error: "worktree is locked"}}},
		}, "worktree is locked", []string{"workspace", "cleanup", "run"}},
		{"cleanup that kept a named workspace", map[string]any{
			protocol.MsgWorkspaceCleanupRunReq: protocol.WorkspaceCleanupRun{Kept: 1, Rows: []protocol.WorkspaceCleanupRunRow{{WorkspaceID: "ws-1", Outcome: protocol.CleanupKept, Keep: protocol.KeepWorkspaceMissing}}},
		}, "ws-1", []string{"workspace", "cleanup", "run", "ws-1"}},
		{"plugin update that failed", map[string]any{
			protocol.MsgPluginUpdatePreviewReq: []protocol.PluginUpdatePreview{{PluginID: "notes", Kind: "git", Outcome: "available", Proposal: proposal}},
			protocol.MsgPluginUpdateApplyReq:   []protocol.PluginUpdateResult{{PluginID: "notes", Outcome: "failed", Error: "clone failed"}},
		}, "clone failed", []string{"plugin", "update", "notes", "--yes"}},
		{"plugin update that could not be checked", map[string]any{
			protocol.MsgPluginUpdatePreviewReq: []protocol.PluginUpdatePreview{{PluginID: "notes", Kind: "git", Outcome: "error", Error: "no route to host"}},
		}, "no route to host", []string{"plugin", "update", "notes", "--yes"}},
		{"swarm message that not everyone got", map[string]any{
			protocol.MsgSwarmMessageReq: protocol.SwarmMessageResponse{Told: []string{"Fix the parser"}, Missed: []string{"Write docs: its work has just ended"}},
		}, "Write docs: its work has just ended", []string{"swarm", "tell", "fg-1", "use tabs"}},
		{"control sessions in a state that there is not", map[string]any{protocol.MsgControlSessionsReq: protocol.ControlSessionsResponse{}}, "waiting_input", []string{"control", "sessions", "--state", "waiting-input"}},
		{"project suggestions of a provider that there is not", map[string]any{
			protocol.MsgProvidersListReq:  []protocol.ProviderSnapshotEntry{{Provider: "claude"}},
			protocol.MsgProjectSuggestReq: protocol.ProjectSuggestionsResponse{},
		}, `unknown provider "cluade"`, []string{"project", "suggest", "--provider", "claude,cluade"}},
		{"control sessions of an ID that no session has", map[string]any{
			protocol.MsgControlSessionsReq: protocol.ControlSessionsResponse{Sessions: []protocol.ControlSessionReport{{SessionID: "se-1a2b3c4d"}}},
		}, "archived: se-9f", []string{"control", "sessions", "1a2b", "se-9f"}},
		{"review that ended without a verdict", map[string]any{
			protocol.MsgReviewRunReq:      protocol.ReviewRunResponse{Run: protocol.ReviewRun{ID: "rev-1", WorkspaceID: "ws-1", ReviewerSessionID: "se-9", Status: protocol.ReviewStatusStopped}},
			protocol.MsgReviewNoteListReq: protocol.ReviewNotesUpdate{},
		}, "kaji logs se-9", []string{"review", "--session", "se-1", "--wait"}},
		{"search in a workspace that there is not", map[string]any{
			protocol.MsgSessionSearchReq:   protocol.SearchSessionsResponse{},
			protocol.MsgFetchWorkspacesReq: []protocol.Workspace{{ID: "ws-1"}},
		}, "workspace not found: ws-l", []string{"search", "auth", "--workspace", "ws-l"}},
		{"studio staff of a room that there is not", map[string]any{protocol.MsgStudioStaffReq: []protocol.StudioEmployee{}}, `unknown room "enginering"`, []string{"studio", "staff", "--room", "enginering"}},
		{"cleanup preview of a project that there is not", map[string]any{
			protocol.MsgWorkspaceCleanupPreviewReq: protocol.WorkspaceCleanupPreview{},
			protocol.MsgProjectListReq:             []protocol.Project{{ID: "pr-1"}},
		}, "project not found: pr-l", []string{"workspace", "cleanup", "preview", "--project", "pr-l"}},
		{"disk usage of a project that there is not", map[string]any{
			protocol.MsgWorkspaceSpaceScanReq: protocol.WorkspaceSpaceScanResult{},
			protocol.MsgProjectListReq:        []protocol.Project{{ID: "pr-1"}},
		}, "project not found: pr-l", []string{"workspace", "space", "--project", "pr-l"}},
		{"search for a file with a query", nil, "--file goes without a query", []string{"search", "auth", "--file", "a.go"}},
		{"search for a file with an offset", nil, "--file goes without a query", []string{"search", "--file", "a.go", "--offset", "30"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cliFails(t, startScriptedDaemon(t, "", tc.replies), tc.want, tc.args...)
		})
	}
}

// A cleanup by the rules keeps what the rules keep.
func TestCommandsSucceedWhenTheyDidTheirWork(t *testing.T) {
	addr := startScriptedDaemon(t, "", map[string]any{
		protocol.MsgWorkspaceCleanupRunReq: protocol.WorkspaceCleanupRun{Kept: 1, Rows: []protocol.WorkspaceCleanupRunRow{{WorkspaceID: "ws-1", Outcome: protocol.CleanupKept}}},
		protocol.MsgScriptTunnelCloseReq:   map[string]any{"closed": true},
	})
	runCLICapture(t, addr, "workspace", "cleanup", "run")
	if got := cliJSON[map[string]any](t, addr, "tunnel", "script", "ws-1", "web", "--close"); got["action"] != "closed" || got["id"] != "web" {
		t.Errorf("tunnel script --close = %v", got)
	}
}

// Following prints the lines of this computer's log file as they come, so it can neither reach another daemon nor print one document.
func TestDaemonLogsRefusesToFollowWhatItCannot(t *testing.T) {
	addr := startScriptedDaemon(t, "", map[string]any{protocol.MsgDaemonLogsReq: protocol.DaemonLogsResponse{Lines: []string{"started"}}})
	cliFails(t, addr, "--follow", "daemon", "logs", "--follow")
	if out, err := runCLI(t, "--home", t.TempDir(), "-o", "json", "daemon", "logs", "--follow"); err == nil || !strings.Contains(err.Error(), "--follow") {
		t.Errorf("daemon logs --follow --json = %q, %v", out, err)
	}
}

func TestGroupMessagesShowLocalTime(t *testing.T) {
	// The daemon's clock is in another zone than this computer's, whichever that is. Changing time.Local instead would race with the connections of earlier tests.
	at := time.Date(2026, 3, 1, 1, 30, 0, 0, time.UTC).Local()
	_, offset := at.Zone()
	sent := at.In(time.FixedZone("", offset-3*60*60))
	addr := startScriptedDaemon(t, "", map[string]any{
		protocol.MsgBotGroupMessagesReq: map[string]any{"messages": []protocol.BotGroupMessage{{SenderName: "Mika", Content: "hi", CreatedAt: sent}}},
	})
	if out, err := runCLI(t, "--host", addr, "-o", "table", "bot", "group", "messages", "g-1"); err != nil || !strings.Contains(out, "["+at.Format(time.Kitchen)+"] Mika: hi") {
		t.Errorf("messages = %q, %v", out, err)
	}
}

// --every together with --timezone used to change only the zone of a cron schedule.
func TestScheduleUpdateDoesNotDropEvery(t *testing.T) {
	d := startCLIDaemon(t)
	sc := cliJSON[protocol.Schedule](t, d.Addr(), "schedule", "create", "hello", "--cron", "0 9 * * *", "--provider", "demo", "--cwd", t.TempDir())
	cliFails(t, d.Addr(), "--timezone can only be used with --cron", "schedule", "update", sc.ID, "--every", "2h", "--timezone", "Asia/Tokyo")
}

// A running daemon keeps the address it listens on until it restarts.
func TestOnboardSaysWhenTheAddressNeedsARestart(t *testing.T) {
	t.Setenv("KAJI_HOST", "")
	t.Setenv("KAJI_HOME", "")
	home := t.TempDir()
	d, err := server.Start(server.Options{HomeDir: home, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	for _, start := range []string{"--start=true", "--start=false"} {
		listen := "127.0.0.1:1" + map[string]string{"--start=true": "7001", "--start=false": "7002"}[start]
		out, err := runCLI(t, "--home", home, "-o", "table", "onboard", start, "--listen", listen)
		if err != nil || !strings.Contains(out, "kaji daemon restart") {
			t.Errorf("onboard %s = %q, %v", start, out, err)
		}
	}
}

// Another program on the local port answered the readiness check, so the tunnel was reported ready and registered as a host although ssh could not open it.
func TestSSHTunnelNeedsItsLocalPort(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake ssh is a shell script")
	}
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "ssh"), []byte("#!/bin/sh\nexit 255\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer other.Close()
	port := other.URL[strings.LastIndex(other.URL, ":")+1:]
	if out, err := runCLI(t, "ssh-tunnel", "dev@example.com", "--local-port", port); err == nil || strings.Contains(out, "ready") {
		t.Errorf("a taken port: %q, %v", out, err)
	}
	start := time.Now()
	if out, err := runCLI(t, "ssh-tunnel", "dev@example.com"); err == nil || strings.Contains(out, "Press Ctrl+C") {
		t.Errorf("ssh that failed: %q, %v", out, err)
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("noticed only after %s that ssh had failed", took)
	}
}

func TestSubagentsWithoutChildSessionsAreAList(t *testing.T) {
	addr := startScriptedDaemon(t, "", map[string]any{
		protocol.MsgFetchSessionReq:          protocol.SessionSnapshot{ID: "se-1"},
		protocol.MsgFetchSessionsReq:         []protocol.SessionSnapshot{{ID: "se-1"}},
		protocol.MsgProviderSubagentsListReq: protocol.ProviderSubagentListResponse{},
	})
	if got := cliJSON[map[string]any](t, addr, "session", "subagents", "ls", "se-1"); got["sessions"] == nil {
		t.Errorf("subagents ls = %v, want a list of sessions", got)
	}
}
