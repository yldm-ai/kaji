//go:build unix && !js

package providers

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/internal/stdiorpc"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestOpenCodeTurnsCarryTheSessionsMcpServers(t *testing.T) {
	bin := writeHelperWrapper(t, "opencode-v2")
	servers := map[string]protocol.McpServerConfig{"kaji": {Type: "http", URL: "http://127.0.0.1:1/mcp?callerSessionId=a", Headers: map[string]string{"Authorization": "Bearer token-a"}}}
	for name, tc := range map[string]struct {
		conf   protocol.ProviderUserConf
		launch LaunchOverride
	}{
		"default binary":  {conf: protocol.ProviderUserConf{BinaryPath: bin}},
		"profile command": {launch: LaunchOverride{Command: []string{bin}}},
	} {
		t.Run(name, func(t *testing.T) {
			res, err := NewOpenCodeProvider(tc.conf).RunTurn(context.Background(), TurnRequest{Cwd: t.TempDir(), Prompt: "hi", McpServers: servers, Launch: tc.launch}, newRecordingSink())
			want := "hi|kaji http://127.0.0.1:1/mcp?callerSessionId=a Authorization=Bearer token-a"
			if err != nil || res.LastText != want {
				t.Fatalf("reply = %q, %v; want %q", res.LastText, err, want)
			}
			if res.Persistence == nil || res.Persistence.Provider != "opencode" || res.Persistence.ProviderSessionID != "ses_2" {
				t.Fatalf("persistence = %+v", res.Persistence)
			}
		})
	}
}

func TestOpenCodeCompactRunsTheCompactCommand(t *testing.T) {
	oc := NewOpenCodeProvider(protocol.ProviderUserConf{BinaryPath: writeHelperWrapper(t, "opencode-v2")})
	session := &protocol.SessionPersistenceHandle{Provider: "opencode", ProviderSessionID: "ses_2"}
	res, err := oc.Compact(context.Background(), CompactRequest{TurnRequest: TurnRequest{Cwd: t.TempDir(), Resume: session, SystemPrompt: "rules"}}, newRecordingSink())
	if err != nil || res.LastText != "/compact|" {
		t.Fatalf("compact prompt = %q, %v", res.LastText, err)
	}
	if _, err := oc.Compact(context.Background(), CompactRequest{}, newRecordingSink()); err == nil {
		t.Fatal("a session without a provider session has nothing to compact")
	}
}

func TestOpenCodeRefusesVersion1(t *testing.T) {
	bin := writeHelperWrapper(t, "opencode-v2")
	oc := NewOpenCodeProvider(protocol.ProviderUserConf{BinaryPath: bin})
	req := TurnRequest{Cwd: t.TempDir(), Prompt: "hi"}
	t.Setenv("FAKE_VERSION", "1.19.6")
	if _, err := oc.RunTurn(context.Background(), req, newRecordingSink()); err == nil || !strings.Contains(err.Error(), "OpenCode 1.19.6 is not supported") {
		t.Fatalf("turn on version 1: %v", err)
	}
	if _, err := oc.FetchCatalog(context.Background(), LaunchOverride{}); err == nil {
		t.Fatal("the catalog of version 1 must be refused")
	}
	// Upgrading takes effect without a restart, and a version nobody can read is not held against the binary.
	for _, version := range []string{"opencode v2.5.1", "dev build"} {
		t.Setenv("FAKE_VERSION", version)
		if _, err := oc.RunTurn(context.Background(), req, newRecordingSink()); err != nil {
			t.Fatalf("turn on %q: %v", version, err)
		}
	}
}

// An upgrade made outside Kaji shows up in the provider list without a daemon restart.
func TestOpenCodeSnapshotFollowsAnUpgrade(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "opencode")
	oc := NewOpenCodeProvider(protocol.ProviderUserConf{BinaryPath: bin})
	for i, tc := range []struct {
		version string
		status  protocol.ProviderStatus
	}{{"1.19.6", protocol.ProviderStatusUnavailable}, {"opencode v2.5.1", protocol.ProviderStatusReady}} {
		if err := writeProgram(bin, "#!/bin/sh\necho '"+tc.version+"'\n"); err != nil {
			t.Fatal(err)
		}
		stamp := time.Now().Add(time.Duration(i) * time.Minute)
		if err := os.Chtimes(bin, stamp, stamp); err != nil {
			t.Fatal(err)
		}
		snap := oc.Snapshot(context.Background())
		for deadline := time.Now().Add(10 * time.Second); snap.Version == "" && time.Now().Before(deadline); snap = oc.Snapshot(context.Background()) {
			time.Sleep(10 * time.Millisecond)
		}
		if snap.Version != tc.version || snap.Status != tc.status || (snap.Error != "") != (tc.status == protocol.ProviderStatusUnavailable) {
			t.Fatalf("snapshot of %q = %q %s %q", tc.version, snap.Version, snap.Status, snap.Error)
		}
	}
}

// The installer that the message about an old OpenCode names leaves the old one in place, where it may stay first on the PATH.
func TestOpenCodeRunsTheVersion2BehindAnOldOne(t *testing.T) {
	old, dir := t.TempDir(), t.TempDir()
	first, second := filepath.Join(old, "opencode"), filepath.Join(dir, "opencode")
	if err := writeProgram(first, "#!/bin/sh\necho 1.19.6\n"); err != nil {
		t.Fatal(err)
	}
	// Only the folders of the system beside them, as the computer may have a real OpenCode.
	t.Setenv("PATH", old+":"+systemPath(t))
	oc := NewOpenCodeProvider(protocol.ProviderUserConf{})
	req := TurnRequest{Cwd: t.TempDir(), Prompt: "hi"}
	if _, err := oc.RunTurn(context.Background(), req, newRecordingSink()); err == nil || !strings.Contains(err.Error(), "OpenCode 1.19.6 is not supported") {
		t.Fatalf("turn with version 1 alone: %v", err)
	}
	if err := os.Symlink(writeHelperWrapper(t, "opencode-v2"), second); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", old+":"+dir+":"+systemPath(t))
	if res, err := oc.RunTurn(context.Background(), req, newRecordingSink()); err != nil || !strings.HasPrefix(res.LastText, "hi|") {
		t.Fatalf("turn with version 2 behind it = %q, %v", res.LastText, err)
	}
	if _, err := oc.ListProviderSessions(context.Background(), t.TempDir()); err != nil {
		t.Fatalf("sessions: %v", err)
	}
	snap := oc.Snapshot(context.Background())
	for deadline := time.Now().Add(10 * time.Second); snap.BinaryPath != second && time.Now().Before(deadline); snap = oc.Snapshot(context.Background()) {
		time.Sleep(10 * time.Millisecond)
	}
	if snap.BinaryPath != second || snap.Version != "opencode v2.5.1" || snap.Status != protocol.ProviderStatusReady || snap.Error != "" {
		t.Fatalf("snapshot = %q %q %s %q", snap.BinaryPath, snap.Version, snap.Status, snap.Error)
	}
	// A program that the user names is the one that runs.
	if _, err := NewOpenCodeProvider(protocol.ProviderUserConf{BinaryPath: first}).RunTurn(context.Background(), req, newRecordingSink()); err == nil {
		t.Fatal("the named version 1 ran as version 2")
	}
}

func TestOpenCodeListsAndReadsSessions(t *testing.T) {
	oc := NewOpenCodeProvider(protocol.ProviderUserConf{BinaryPath: writeHelperWrapper(t, "opencode-v2")})
	list, err := oc.ListProviderSessions(context.Background(), t.TempDir())
	if err != nil || len(list) != 1 || list[0].ProviderSessionID != "ses_2" || list[0].Title != "Repo tour" || list[0].UpdatedAt.IsZero() {
		t.Fatalf("sessions = %+v, %v; want the parent session only", list, err)
	}
	items, err := oc.ReadSessionHistory(context.Background(), "ses_2", t.TempDir())
	if err != nil || len(items) != 4 {
		t.Fatalf("history = %+v, %v", items, err)
	}
	if items[1].Type != protocol.TimelineUserMessage || items[1].Text != "Explain this repo" || items[3].Type != protocol.TimelineAssistantMessage || items[3].Text != "It is Kaji." {
		t.Fatalf("messages = %+v", items)
	}
	if tool := items[2]; tool.Type != protocol.TimelineToolCall || tool.ToolStatus != protocol.ToolCallCompleted || tool.Detail == nil || tool.Detail.Output != "# Kaji" {
		t.Fatalf("tool = %+v", tool)
	}
}

// An import of a conversation that OpenCode does not have is refused, and any other failure is not taken for that.
func TestOpenCodeHistoryOfAConversationThatThereIsNot(t *testing.T) {
	p := NewOpenCodeProvider(protocol.ProviderUserConf{BinaryPath: writeHelperWrapper(t, "opencode-v2")})
	if _, err := p.ReadSessionHistory(t.Context(), "nosuch", t.TempDir()); !errors.Is(err, ErrNoSuchConversation) {
		t.Errorf("err = %v, want ErrNoSuchConversation", err)
	}
	if acpNoSuchSession(&stdiorpc.Error{Code: -32603, Message: "Internal error"}) {
		t.Error("an internal error counts as a missing conversation")
	}
}

// The conversations are where the environment of the provider has OpenCode keep them, as for the sessions that run.
func TestOpenCodeReadsSessionsInTheEnvironmentOfTheProvider(t *testing.T) {
	calls := filepath.Join(t.TempDir(), "calls")
	r := NewRegistry(protocol.DaemonConfig{Providers: map[string]protocol.ProviderUserConf{
		"opencode": {BinaryPath: writeHelperWrapper(t, "opencode-v2"), Env: map[string]string{"FAKE_CALLS": calls}},
	}})
	defer r.Close()
	p, _ := r.Get("opencode")
	if _, err := p.ListProviderSessions(t.Context(), t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if _, err := p.(HistoryReader).ReadSessionHistory(t.Context(), "ses_2", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(calls)
	if want := "initialize\nsession/list\ninitialize\nsession/load\n"; string(got) != want {
		t.Fatalf("calls in the environment of the provider = %q, want %q", got, want)
	}
}

func TestOpenCodeRewindFallsBackToTheTranscript(t *testing.T) {
	p := newProfileProvider("opencode", "opencode", NewOpenCodeProvider(protocol.ProviderUserConf{}), protocol.ProviderUserConf{})
	session := &protocol.SessionPersistenceHandle{Provider: "opencode", ProviderSessionID: "ses_2"}
	if _, err := p.RewindConversation(context.Background(), RewindRequest{Mode: "both", ProviderSession: session, DropTurns: 1}); !errors.Is(err, ErrRewindUnsupported) {
		t.Fatalf("rewind err = %v, want ErrRewindUnsupported", err)
	}
}

// Reopening a session must not repeat the earlier conversation as output of the new turn, whichever call the agent offers.
func TestACPResumeDoesNotRepeatHistory(t *testing.T) {
	for name, tc := range map[string]struct{ noResume, method string }{
		"resume":    {"", "session/resume"},
		"load only": {"1", "session/load"},
	} {
		t.Run(name, func(t *testing.T) {
			calls := filepath.Join(t.TempDir(), "calls")
			t.Setenv("FAKE_CALLS", calls)
			t.Setenv("FAKE_NO_RESUME", tc.noResume)
			p := NewACPProvider(ACPProviderSpec{ID: "x", Label: "X", Command: writeHelperWrapper(t, "opencode-v2"), Args: []string{"acp"}}, protocol.ProviderUserConf{})
			sink := newRecordingSink()
			res, err := p.RunTurn(context.Background(), TurnRequest{Cwd: t.TempDir(), Prompt: "next", Resume: &protocol.SessionPersistenceHandle{ProviderSessionID: "ses_2"}}, sink)
			if err != nil || res.LastText != "next|" || sink.assistant != "next|" {
				t.Fatalf("reply = %q, streamed %q, %v", res.LastText, sink.assistant, err)
			}
			got, _ := os.ReadFile(calls)
			if want := "initialize\n" + tc.method + "\nsession/prompt\n"; string(got) != want {
				t.Fatalf("calls = %q, want %q", got, want)
			}
		})
	}
}

func TestOpenCodeFullAccessSkipsPermissionPrompts(t *testing.T) {
	bin := writeHelperWrapper(t, "opencode-v2")
	oc := NewOpenCodeProvider(protocol.ProviderUserConf{BinaryPath: bin})
	snap := oc.Snapshot(context.Background())
	if !hasMode(snap.Modes, protocol.SessionModeFullAccess) {
		t.Fatalf("openCodeModes missing full-access: %+v", snap.Modes)
	}
	t.Setenv("FAKE_ASK_PERMISSION", "1")
	asked := false
	res, err := oc.RunTurn(context.Background(), TurnRequest{
		Cwd: t.TempDir(), Prompt: "run bash", Mode: protocol.SessionModeFullAccess,
		AskPermission: func(context.Context, protocol.SessionPermissionRequest) (protocol.PermissionDecision, error) {
			asked = true
			return protocol.PermissionDeny, nil
		},
	}, newRecordingSink())
	if err != nil || asked || res.LastText != "perm=allow_once|run bash|" {
		t.Fatalf("full-access OpenCode turn: asked=%v reply=%q err=%v", asked, res.LastText, err)
	}
}

// OpenCode's ACP session/new advertises only its native modes (build, plan); catalog discovery must keep Kaji's synthetic full-access mode.
func TestOpenCodeCatalogKeepsFullAccess(t *testing.T) {
	t.Setenv("FAKE_ACP_MODES", "1")
	bin := writeHelperWrapper(t, "opencode-v2")
	oc := NewOpenCodeProvider(protocol.ProviderUserConf{BinaryPath: bin})
	cat, err := oc.FetchCatalogIn(context.Background(), LaunchOverride{}, t.TempDir())
	if err != nil {
		t.Fatalf("FetchCatalogIn: %v", err)
	}
	if !hasMode(cat.Modes, protocol.SessionModeFullAccess) || !hasMode(cat.Modes, protocol.SessionModeAuto) || !hasMode(cat.Modes, "build") {
		t.Fatalf("catalog modes = %+v, want build, auto, and full-access", cat.Modes)
	}
	pp := newProfileProvider("opencode", "opencode", oc, protocol.ProviderUserConf{BinaryPath: bin})
	snap := pp.snapshot(context.Background(), &cat)
	if !hasMode(snap.Modes, protocol.SessionModeFullAccess) || snap.DefaultModeID != protocol.SessionModeFullAccess {
		t.Fatalf("snapshot default=%q modes=%+v", snap.DefaultModeID, snap.Modes)
	}
}
