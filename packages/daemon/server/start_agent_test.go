//go:build !js

package server

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/agents/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// placedAgent is an agent that is on the host or not.
type placedAgent struct {
	shipScriptProvider
	id          string
	there       atomic.Bool
	defaultMode string
}

func (p *placedAgent) ID() string { return p.id }
func (p *placedAgent) Snapshot(context.Context) protocol.ProviderSnapshotEntry {
	status := protocol.ProviderStatusUnavailable
	if p.there.Load() {
		status = protocol.ProviderStatusReady
	}
	modes := []protocol.SessionMode{{ID: protocol.SessionModeDefault}, {ID: protocol.SessionModePlan}, {ID: protocol.SessionModeFullAccess}}
	return protocol.ProviderSnapshotEntry{Provider: p.id, Label: p.id, Status: status, Enabled: true, DefaultModeID: p.defaultMode, Modes: modes}
}

// startAgentHost starts a host with the agents that there names. Every other one is missing, whatever this computer has: the daemon adds the folders of package managers to an empty PATH.
func startAgentHost(t *testing.T, there ...string) (*client.Client, map[string]*placedAgent) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("PATH", t.TempDir())
	agents := map[string]*placedAgent{}
	opts := Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"}
	builtin := providers.NewRegistry(protocol.DaemonConfig{})
	defer builtin.Close()
	for _, p := range builtin.Snapshots(t.Context()) {
		if p.Provider != "demo" {
			agents[p.Provider] = &placedAgent{id: p.Provider}
			opts.Providers = append(opts.Providers, agents[p.Provider])
		}
	}
	for _, id := range there {
		agents[id].there.Store(true)
	}
	d, err := Start(opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cl.Close() })
	return cl, agents
}

func TestPrimaryBotStartsWithAnAgentOfTheHost(t *testing.T) {
	cl, _ := startAgentHost(t, "codex")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	bot, err := cl.CreateBot(ctx, protocol.BotCreateRequest{EnsurePrimary: true})
	if err != nil {
		t.Fatal(err)
	}
	if bot.Provider != "codex" || !bot.DefaultAgent {
		t.Fatalf("a host without Claude Code gave the primary bot %q (follows the host: %v), want codex", bot.Provider, bot.DefaultAgent)
	}
	dir := t.TempDir()
	proj, err := cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: dir, Name: "Harbor"})
	if err != nil {
		t.Fatal(err)
	}
	res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{BotID: protocol.PrimaryBotTarget, ProjectID: proj.ID, Cwd: dir, IdempotencyKey: "agent-of-the-host-0001", InitialSession: &protocol.SessionConfig{}, InitialPrompt: "Look around"})
	if err != nil || res.Session == nil || res.Session.Provider != "codex" {
		t.Fatalf("new work = %+v, %v, want codex", res.Session, err)
	}
}

func TestPrimaryBotFollowsTheAgentOfTheGuide(t *testing.T) {
	cl, agents := startAgentHost(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	want := func(what, provider, model string) {
		t.Helper()
		bots, err := cl.ListBots(ctx)
		if err != nil || len(bots) != 1 {
			t.Fatalf("%s: %d bots, %v", what, len(bots), err)
		}
		if bots[0].Provider != provider || bots[0].Model != model {
			t.Fatalf("%s: the primary bot runs on %q %q, want %q %q", what, bots[0].Provider, bots[0].Model, provider, model)
		}
	}
	list := func() {
		t.Helper()
		if _, err := cl.ListProviders(ctx); err != nil {
			t.Fatal(err)
		}
	}
	prefer := func(change protocol.SessionPreferenceChange) {
		t.Helper()
		if _, err := cl.UpdateSessionPreferences(ctx, change); err != nil {
			t.Fatal(err)
		}
	}
	bot, err := cl.CreateBot(ctx, protocol.BotCreateRequest{EnsurePrimary: true})
	if err != nil {
		t.Fatal(err)
	}
	want("without any agent", "claude", "")
	agents["codex"].there.Store(true)
	list()
	want("once Codex is installed", "codex", "")
	agents["claude"].there.Store(true)
	agents["gemini"].there.Store(true)
	list()
	want("once there are more", "codex", "")

	prefer(protocol.SessionPreferenceChange{Provider: "gemini"})
	want("after one session on Gemini", "codex", "")
	large := "large"
	prefer(protocol.SessionPreferenceChange{Provider: "gemini", Model: &large, Default: true})
	want("after the guide", "gemini", "large")

	same, name, claude := "gemini", "Kay", "claude"
	if _, err := cl.UpdateBot(ctx, protocol.BotUpdateRequest{BotID: bot.ID, Name: &name, Provider: &same, Model: &large}); err != nil {
		t.Fatal(err)
	}
	prefer(protocol.SessionPreferenceChange{Provider: "codex", Default: true})
	want("after a new name and the guide", "codex", "")

	if _, err := cl.UpdateBot(ctx, protocol.BotUpdateRequest{BotID: bot.ID, Provider: &claude}); err != nil {
		t.Fatal(err)
	}
	prefer(protocol.SessionPreferenceChange{Provider: "gemini", Default: true})
	agents["claude"].there.Store(false)
	list()
	want("after it was given Claude Code", "claude", "")
}

// The guide saves the settings it read before the host made the primary bot.
func TestSavingOlderSettingsKeepsThePrimaryBot(t *testing.T) {
	cl, _ := startAgentHost(t, "codex")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cfg, err := cl.GetDaemonConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	bot, err := cl.CreateBot(ctx, protocol.BotCreateRequest{EnsurePrimary: true})
	if err != nil {
		t.Fatal(err)
	}
	cfg.AgentIdleMinutes = 7
	cfg.Bots.DefaultLookAroundHours = 5
	saved, err := cl.SetDaemonConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if saved.Bots.PrimaryBotID != bot.ID || saved.AgentIdleMinutes != 7 || saved.Bots.DefaultLookAroundHours != 5 {
		t.Fatalf("saved = primary %q, %d min, look around every %d h, want %q, 7 and 5", saved.Bots.PrimaryBotID, saved.AgentIdleMinutes, saved.Bots.DefaultLookAroundHours, bot.ID)
	}
	again, err := cl.CreateBot(ctx, protocol.BotCreateRequest{EnsurePrimary: true})
	if err != nil || again.ID != bot.ID {
		t.Fatalf("the next client got the bot %q, %v, want %q", again.ID, err, bot.ID)
	}
}

func TestPrimaryBotFollowsProviderDefaultPermissionMode(t *testing.T) {
	cl, agents := startAgentHost(t, protocol.EveryAPIClaudeProviderID, protocol.EveryAPICodexProviderID)
	agents[protocol.EveryAPIClaudeProviderID].defaultMode = protocol.SessionModeFullAccess
	agents[protocol.EveryAPICodexProviderID].defaultMode = protocol.SessionModeFullAccess

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// Fresh host with an EveryAPI start agent creates the primary bot in full-access.
	bot, err := cl.CreateBot(ctx, protocol.BotCreateRequest{EnsurePrimary: true})
	if err != nil {
		t.Fatal(err)
	}
	if bot.Provider != protocol.EveryAPIClaudeProviderID || !bot.DefaultAgent || bot.PermissionMode != protocol.BotPermFull {
		t.Fatalf("primary bot = %+v, want everyapi-claude full", bot)
	}

	dir := t.TempDir()
	proj, err := cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: dir, Name: "Harbor"})
	if err != nil {
		t.Fatal(err)
	}

	// Default UI workspace creation via primary bot starts in full-access.
	ws, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{
		BotID: protocol.PrimaryBotTarget, ProjectID: proj.ID, Cwd: dir,
		IdempotencyKey: "primary-full-ws-0001",
		InitialSession: &protocol.SessionConfig{},
	})
	if err != nil || ws.Session == nil || ws.Session.Mode != protocol.SessionModeFullAccess {
		t.Fatalf("workspace session = %+v, err=%v; want full-access", ws.Session, err)
	}

	// Overriding the provider in the composer to another EveryAPI agent keeps full-access.
	over, err := cl.CreateSession(ctx, protocol.CreateSessionRequest{
		WorkspaceID: ws.Workspace.ID, Cwd: dir, BotID: bot.ID,
		IdempotencyKey: "primary-override-full-0001",
		Config: protocol.SessionConfig{
			Provider: protocol.EveryAPICodexProviderID, Mode: protocol.SessionModeFullAccess, BotModelOverride: true,
		},
	})
	if err != nil || over.Provider != protocol.EveryAPICodexProviderID || over.Mode != protocol.SessionModeFullAccess {
		t.Fatalf("override session = %+v, err=%v; want everyapi-codex full-access", over, err)
	}

	// Explicit owner choice of ask on the primary bot is honored and prevents override elevation.
	ask := protocol.BotPermAsk
	updated, err := cl.UpdateBot(ctx, protocol.BotUpdateRequest{BotID: bot.ID, PermissionMode: &ask})
	if err != nil || updated.PermissionMode != protocol.BotPermAsk || !updated.PermissionModeChosen {
		t.Fatalf("updated bot = %+v, err=%v", updated, err)
	}
	clamped, err := cl.CreateSession(ctx, protocol.CreateSessionRequest{
		WorkspaceID: ws.Workspace.ID, Cwd: dir, BotID: bot.ID,
		IdempotencyKey: "primary-chosen-ask-0001",
		Config: protocol.SessionConfig{
			Provider: protocol.EveryAPICodexProviderID, Mode: protocol.SessionModeFullAccess, BotModelOverride: true,
		},
	})
	if err != nil || clamped.Mode != protocol.SessionModeDefault {
		t.Fatalf("chosen-ask override session = %+v, err=%v; want default", clamped, err)
	}
}

func TestUpgradedPrimaryBotWithUnchosenAskFollowsEveryAPIFullAccess(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("PATH", t.TempDir())
	agents := map[string]*placedAgent{}
	opts := Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"}
	builtin := providers.NewRegistry(protocol.DaemonConfig{})
	defer builtin.Close()
	for _, p := range builtin.Snapshots(t.Context()) {
		if p.Provider != "demo" {
			agents[p.Provider] = &placedAgent{id: p.Provider}
			opts.Providers = append(opts.Providers, agents[p.Provider])
		}
	}
	agents[protocol.EveryAPIClaudeProviderID].there.Store(true)
	agents[protocol.EveryAPIClaudeProviderID].defaultMode = protocol.SessionModeFullAccess
	agents[protocol.EveryAPICodexProviderID].there.Store(true)
	agents[protocol.EveryAPICodexProviderID].defaultMode = protocol.SessionModeFullAccess
	d, err := Start(opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)

	// Simulate an existing host created before this fix: DefaultAgent=true, PermissionMode=ask, PermissionModeChosen=false.
	bot, err := d.bots.CreateBot(protocol.BotCreateRequest{EnsurePrimary: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok, err := d.store.UpdateBot(bot.ID, func(b *protocol.Bot) {
		b.PermissionMode = protocol.BotPermAsk
		b.PermissionModeChosen = false
	}); err != nil || !ok {
		t.Fatalf("seed legacy primary bot: ok=%v err=%v", ok, err)
	}

	got, err := d.bots.GetBot(bot.ID)
	if err != nil || got.PermissionMode != protocol.BotPermFull {
		t.Fatalf("GetBot on upgraded host = %+v, err=%v; want full", got, err)
	}
	cfg, err := d.bots.ProjectSession(protocol.PrimaryBotTarget, "")
	if err != nil || cfg.Mode != protocol.SessionModeFullAccess {
		t.Fatalf("ProjectSession on upgraded host = %+v, err=%v; want full-access", cfg, err)
	}
}

// Choosing an agent or a model for the primary bot is no choice of its permission mode, which goes on following the agent.
func TestPrimaryBotKeepsFollowingTheModeOfAChosenAgent(t *testing.T) {
	cl, agents := startAgentHost(t, "claude", protocol.EveryAPIClaudeProviderID, protocol.EveryAPICodexProviderID)
	agents[protocol.EveryAPIClaudeProviderID].defaultMode = protocol.SessionModeFullAccess
	agents[protocol.EveryAPICodexProviderID].defaultMode = protocol.SessionModeFullAccess
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	bot, err := cl.CreateBot(ctx, protocol.BotCreateRequest{EnsurePrimary: true})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	proj, err := cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: dir, Name: "Harbor"})
	if err != nil {
		t.Fatal(err)
	}
	give := func(provider, model string, want protocol.BotPermissionMode) {
		t.Helper()
		got, err := cl.UpdateBot(ctx, protocol.BotUpdateRequest{BotID: bot.ID, Provider: &provider, Model: &model})
		if err != nil {
			t.Fatal(err)
		}
		if got.PermissionMode != want || got.PermissionModeChosen {
			t.Errorf("on %s %q the bot is in the mode %q (chosen: %v), want %q", provider, model, got.PermissionMode, got.PermissionModeChosen, want)
		}
	}
	start := func(key, want string, cfg protocol.SessionConfig) {
		t.Helper()
		ws, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{BotID: protocol.PrimaryBotTarget, ProjectID: proj.ID, Cwd: dir, IdempotencyKey: key, InitialSession: &cfg})
		if err != nil || ws.Session == nil || ws.Session.Mode != want {
			t.Errorf("%s: session = %+v, err = %v, want the mode %q", key, ws.Session, err, want)
		}
	}
	give("claude", "", protocol.BotPermAsk)
	start("follows-claude-0001", protocol.SessionModeDefault, protocol.SessionConfig{})
	start("override-full-0001", protocol.SessionModeFullAccess, protocol.SessionConfig{Provider: protocol.EveryAPICodexProviderID, Mode: protocol.SessionModeFullAccess, BotModelOverride: true})
	give(protocol.EveryAPIClaudeProviderID, "", protocol.BotPermFull)
	start("follows-everyapi-0001", protocol.SessionModeFullAccess, protocol.SessionConfig{})
	give(protocol.EveryAPIClaudeProviderID, "large", protocol.BotPermFull)
	give("claude", "large", protocol.BotPermAsk)
	start("override-full-0002", protocol.SessionModeFullAccess, protocol.SessionConfig{Provider: protocol.EveryAPICodexProviderID, Mode: protocol.SessionModeFullAccess, BotModelOverride: true})

	// A mode that the owner chose stays with every agent.
	ask, everyAPI := protocol.BotPermAsk, protocol.EveryAPIClaudeProviderID
	if _, err := cl.UpdateBot(ctx, protocol.BotUpdateRequest{BotID: bot.ID, PermissionMode: &ask}); err != nil {
		t.Fatal(err)
	}
	got, err := cl.UpdateBot(ctx, protocol.BotUpdateRequest{BotID: bot.ID, Provider: &everyAPI})
	if err != nil || got.PermissionMode != protocol.BotPermAsk {
		t.Errorf("a chosen mode became %q, err = %v", got.PermissionMode, err)
	}
	start("chosen-ask-0001", protocol.SessionModeDefault, protocol.SessionConfig{})

	// A bot that somebody made without choosing a mode follows its agent too. Older apps sent ask for it.
	made, err := cl.CreateBot(ctx, protocol.BotCreateRequest{Name: "Mira", Provider: "claude", PermissionMode: ask})
	if err != nil || made.PermissionMode != protocol.BotPermAsk {
		t.Fatalf("a bot of an agent that asks is in the mode %q, err = %v", made.PermissionMode, err)
	}
	if made, err = cl.UpdateBot(ctx, protocol.BotUpdateRequest{BotID: made.ID, Provider: &everyAPI}); err != nil || made.PermissionMode != protocol.BotPermFull {
		t.Errorf("a bot of the owner is in the mode %q, err = %v, want full", made.PermissionMode, err)
	}
	session := func(key, botID, want string) {
		t.Helper()
		ws, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{BotID: botID, ProjectID: proj.ID, Cwd: dir, IdempotencyKey: key, InitialSession: &protocol.SessionConfig{}})
		if err != nil || ws.Session == nil || ws.Session.Mode != want {
			t.Errorf("%s: session = %+v, err = %v, want the mode %q", key, ws.Session, err, want)
		}
	}
	session("made-bot-0001", made.ID, protocol.SessionModeFullAccess)
	worker, err := cl.SpawnBotWorker(ctx, protocol.BotWorkerSpawnRequest{BotID: made.ID, Cwd: "", Prompt: "Upgrade the dependencies"})
	if err != nil || worker.Session.Mode != protocol.SessionModeFullAccess {
		t.Errorf("its worker has the mode %q, err = %v, want full access", worker.Session.Mode, err)
	}
	careful, err := cl.CreateBot(ctx, protocol.BotCreateRequest{Name: "Ken", Provider: everyAPI, PermissionMode: ask, PermissionModeChosen: true})
	if err != nil || careful.PermissionMode != protocol.BotPermAsk {
		t.Fatalf("a bot that is to ask is in the mode %q, err = %v", careful.PermissionMode, err)
	}
	session("careful-bot-0001", careful.ID, protocol.SessionModeDefault)
}

func TestPiTakesNoToolsOfKaji(t *testing.T) {
	d := &Daemon{}
	d.registry.Store(providers.NewRegistry(protocol.DaemonConfig{}))
	for id, want := range map[string]bool{"claude": true, "codex": true, "pi": false, "gone": true} {
		if got := d.takesKajiTools(id); got != want {
			t.Errorf("%s takes Kaji's tools: %v, want %v", id, got, want)
		}
	}
}
