//go:build !js

package server

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// placedAgent is an agent that is on the host or not.
type placedAgent struct {
	shipScriptProvider
	id    string
	there atomic.Bool
}

func (p *placedAgent) ID() string { return p.id }
func (p *placedAgent) Snapshot(context.Context) protocol.ProviderSnapshotEntry {
	status := protocol.ProviderStatusUnavailable
	if p.there.Load() {
		status = protocol.ProviderStatusReady
	}
	return protocol.ProviderSnapshotEntry{Provider: p.id, Label: p.id, Status: status, Enabled: true}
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
