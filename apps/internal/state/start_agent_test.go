package state

import (
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// startAgentHost is a host with two agents and the demo, whose news come one after the other.
type startAgentHost struct {
	*AppState
	providers []protocol.ProviderSnapshotEntry
}

func newStartAgentHost(ready ...string) *startAgentHost {
	h := &startAgentHost{AppState: newComposerTestState(mapBackend{})}
	h.Workspaces.Set([]protocol.Workspace{{ID: "ws-1", ProjectID: "p"}, {ID: "ws-2", ProjectID: "p"}})
	h.ComposerProvider.Set("demo") // as the app starts
	h.list(ready...)
	return h
}

func (h *startAgentHost) list(ready ...string) {
	h.providers = nil
	for _, id := range ready {
		h.providers = append(h.providers, protocol.ProviderSnapshotEntry{Provider: id, Enabled: true, Status: protocol.ProviderStatusReady, Models: []protocol.AgentModelDefinition{{ID: id + "-1"}}})
	}
}

func (h *startAgentHost) sayProviders() { h.setProviders(h.providers, h.providerReads) }

func (h *startAgentHost) sayPreferences(provider string) {
	h.Chat.receivePreferences(nil, ComposerPreferences{Provider: provider})
}

func (h *startAgentHost) is(t *testing.T, when, provider string) {
	t.Helper()
	if got := h.ComposerProvider.GetUntracked(); got != provider {
		t.Errorf("%s: the composer is set up for %q, want %q", when, got, provider)
	}
}

// What a host starts new sessions with does not depend on whether its preferences or its agents arrive first, also while a message that was kept is in the composer.
func TestStartAgentInAnyOrder(t *testing.T) {
	for _, saved := range []string{"", "codex", "demo"} {
		want := map[string]string{"": "claude", "codex": "codex", "demo": "demo"}[saved]
		for _, draft := range []string{"", "fix the build"} {
			for _, first := range []string{"preferences", "agents"} {
				h := newStartAgentHost("demo", "claude", "codex")
				h.ComposerDraft.Set(draft)
				if first == "agents" {
					h.sayProviders()
				}
				h.sayPreferences(saved)
				h.sayProviders()
				h.is(t, "saved "+saved+", draft "+draft+", first the "+first, want)
			}
		}
	}
}

// The bot who gets the new session brings the agent, also when the host names it last, and news about anything else change nothing about that.
func TestStartAgentIsTheOneOfTheBot(t *testing.T) {
	h := newStartAgentHost("demo", "claude", "codex")
	h.ServerInfo.Set(protocol.ServerInfoPayload{Features: protocol.ServerFeatures{BotSessions: true}})
	h.ComposerDraft.Set("fix the build")
	h.sayPreferences("claude")
	h.sayProviders()
	bot := protocol.Bot{ID: "kaji", IsPrimary: true, Provider: "codex"}
	h.Bots.ApplyBotChanged(protocol.BotChangedEvent{BotID: bot.ID, Bot: &bot})
	h.is(t, "the bots came last", "codex")
	h.ComposerDraft.Set("")
	h.sayPreferences("claude")
	h.is(t, "another preference was saved", "codex")
	h.sayProviders()
	h.is(t, "the agents were listed again", "codex")
}

// A draft keeps its agent when another gets ready, once it is being written, and after the user has picked one.
func TestStartAgentStaysAsItWas(t *testing.T) {
	h := newStartAgentHost("demo", "codex")
	h.sayPreferences("")
	h.sayProviders()
	h.is(t, "one agent is ready", "codex")
	h.list("demo", "claude", "codex")
	h.sayProviders()
	h.is(t, "another agent got ready", "codex")
	h.ComposerDraft.Set("fix the build")
	h.sayPreferences("claude")
	h.is(t, "another device chose while a message is written", "codex")
	h.ComposerDraft.Set("")
	h.SelectComposerProvider("demo")
	h.sayPreferences("claude")
	h.is(t, "another device chose after the user did", "demo")
}

// A workspace without a session does not take the agent of the session that was looked at before.
func TestStartAgentIsNotTheOneOfTheLastSession(t *testing.T) {
	h := newStartAgentHost("demo", "claude", "codex")
	h.sayPreferences("claude")
	h.sayProviders()
	h.Sessions.Set([]protocol.SessionSnapshot{{ID: "a", WorkspaceID: "ws-1", Provider: "demo"}})
	h.showSession("a")
	h.is(t, "a session of the demo", "demo")
	h.showSession("")
	h.setUpDraft()
	h.is(t, "a workspace without a session", "claude")
	h.list("demo", "codex")
	h.sayProviders()
	h.StartNewSessionDraft()
	h.is(t, "a new session while the agent of the host is away", "codex")
}

// away is the entry of an agent that the host still offers and cannot start for the moment, as while its program is updated.
func away(p protocol.ProviderSnapshotEntry) protocol.ProviderSnapshotEntry {
	p.Status, p.Models = protocol.ProviderStatusUnavailable, nil
	return p
}

// An agent that is away for a moment is no reason to change the draft that is set up for it, whoever named the agent.
func TestStartAgentStaysWhileItIsAway(t *testing.T) {
	for who, name := range map[string]func(h *startAgentHost){
		"the host": func(h *startAgentHost) { h.sayPreferences("codex") },
		"the project": func(h *startAgentHost) {
			h.Projects.Set([]protocol.Project{{ID: "p", Agent: protocol.ProjectAgent{Provider: "codex", Model: "codex-1"}}})
			h.sayPreferences("claude")
		},
		"the bot": func(h *startAgentHost) {
			h.ServerInfo.Set(protocol.ServerInfoPayload{Features: protocol.ServerFeatures{BotSessions: true}})
			bot := protocol.Bot{ID: "kaji", IsPrimary: true, Provider: "codex", Model: "codex-1"}
			h.Bots.ApplyBotChanged(protocol.BotChangedEvent{BotID: bot.ID, Bot: &bot})
			h.sayPreferences("claude")
		},
		"nobody": func(h *startAgentHost) {
			h.list("demo", "codex")
			h.sayPreferences("")
			h.sayProviders()
			h.list("demo", "claude", "codex")
		},
	} {
		t.Run(who, func(t *testing.T) {
			h := newStartAgentHost("demo", "claude", "codex")
			if who != "nobody" {
				h.sayProviders()
			}
			name(h)
			h.sayProviders()
			is := func(when string) {
				t.Helper()
				h.is(t, when, "codex")
				if got := h.ComposerModel.GetUntracked(); got != "codex-1" {
					t.Errorf("%s: the composer has the model %q", when, got)
				}
			}
			is("ready")
			back := h.providers[2]
			h.providers[2] = away(back)
			h.sayProviders()
			is("away in a list of all agents")
			h.upsertProvider(back)
			is("back by itself")
			h.upsertProvider(away(back))
			is("away by itself")
			h.providers[2] = back
			h.setProviders(h.providers, h.providerReads)
			is("back in a list of all agents")
		})
	}
}

// A draft that was opened while the agent of the host was away gets that agent once it is back, also when the host says so about this agent alone. One that the host no longer offers is not waited for.
func TestStartAgentComesBack(t *testing.T) {
	h := newStartAgentHost("demo", "claude", "codex")
	claude := h.providers[1]
	h.providers[1] = away(claude)
	h.sayPreferences("claude")
	h.sayProviders()
	h.is(t, "the agent of the host is away from the start", "codex")
	h.upsertProvider(claude)
	h.is(t, "it is back", "claude")
	h.list("demo", "codex")
	h.sayProviders()
	h.is(t, "it is gone", "codex")
}

// What the user sets with a command or an option is a choice like one made in a menu.
func TestStartAgentLeavesWhatTheUserSet(t *testing.T) {
	for what, c := range map[string]struct {
		set   func(h *startAgentHost)
		holds func(h *startAgentHost) bool
	}{
		"/mode plan":     {func(h *startAgentHost) { h.switchModeByName("/mode plan", "plan") }, func(h *startAgentHost) bool { return h.ComposerMode.GetUntracked() == "plan" }},
		"/handoff codex": {func(h *startAgentHost) { h.handOffByName("/handoff codex", "codex") }, func(h *startAgentHost) bool { return h.ComposerProvider.GetUntracked() == "codex" }},
		"an option":      {func(h *startAgentHost) { h.SetComposerOption("fast_mode", true) }, func(h *startAgentHost) bool { return h.ComposerOptions.GetUntracked()["fast_mode"] == true }},
	} {
		h := newStartAgentHost("demo", "claude", "codex")
		h.sayPreferences("claude")
		h.sayProviders()
		c.set(h)
		h.Bots.ApplyBotChanged(protocol.BotChangedEvent{BotID: "gone", Deleted: true})
		if !c.holds(h) {
			t.Errorf("a bot event undid %s", what)
		}
		h.sayProviders()
		if !c.holds(h) {
			t.Errorf("a list of agents undid %s", what)
		}
		h.sayPreferences("demo")
		if !c.holds(h) {
			t.Errorf("a choice on another device undid %s", what)
		}
	}
}

// The agent or model that a prompt link names is chosen, also when the composer had it already.
func TestStartAgentIsTheOneOfThePromptLink(t *testing.T) {
	for _, l := range []PromptLink{{Provider: "claude"}, {Model: "claude-1"}} {
		h := newStartAgentHost("demo", "claude", "codex")
		h.ActiveNav, h.ActivePane = core.NewSignal(h.Scope, NavWorkspace), core.NewSignal(h.Scope, PaneChat)
		h.sayProviders()
		h.is(t, "before the link", "claude")
		h.applyPromptLink(l, protocol.Workspace{ID: "ws-1"})
		h.ComposerDraft.Set("fix the build")
		h.sayPreferences("codex")
		h.is(t, "the preferences came after the link", "claude")
	}
}

// Each workspace keeps what its new session was set up with while another one is open. What nobody picked goes on following the host.
func TestStartAgentOfEachWorkspace(t *testing.T) {
	app, s, _ := startArchiveApp(t, "a", "b", "c")
	ready := func(id string) protocol.ProviderSnapshotEntry {
		return protocol.ProviderSnapshotEntry{Provider: id, Enabled: true, Status: protocol.ProviderStatusReady, Modes: []protocol.SessionMode{{ID: "default"}, {ID: "plan"}}, Models: []protocol.AgentModelDefinition{{ID: id + "-1"}, {ID: id + "-2"}}}
	}
	is := func(when, provider, model, mode string) {
		t.Helper()
		if p, m, d := s.ComposerProvider.GetUntracked(), s.ComposerModel.GetUntracked(), s.ComposerMode.GetUntracked(); p != provider || m != model || d != mode {
			t.Errorf("%s: the composer is set up for %s %s in %s, want %s %s in %s", when, p, m, d, provider, model, mode)
		}
	}
	do := func(f func()) {
		app.Post(f)
		app.Settle()
	}
	do(func() {
		s.Bots.Bots.Set(nil)
		s.Sessions.Set(nil)
		s.Projects.Set([]protocol.Project{{ID: "p", Agent: protocol.ProjectAgent{Provider: "claude"}}})
		list := slices.Clone(s.Workspaces.GetUntracked())
		for i := range list {
			list[i].ProjectID = "p"
		}
		s.Workspaces.Set(list)
		s.setProviders([]protocol.ProviderSnapshotEntry{ready("demo"), ready("claude"), ready("codex")}, s.providerReads)
		s.SelectWorkspace("a")
	})
	is("opened", "claude", "claude-1", "default")
	do(func() {
		s.SelectComposerProvider("codex")
		s.SelectComposerModel("codex-2")
		s.switchModeByName("/mode plan", "plan")
		s.SelectWorkspace("b")
	})
	is("another workspace", "claude", "claude-1", "default")
	do(func() { s.SelectWorkspace("a") })
	is("back in the first", "codex", "codex-2", "plan")
	do(func() {
		s.setProviders([]protocol.ProviderSnapshotEntry{ready("demo"), ready("claude"), ready("codex")}, s.providerReads)
	})
	is("news after that", "codex", "codex-2", "plan")
	do(func() {
		s.SelectWorkspace("c")
		s.Projects.Set([]protocol.Project{{ID: "p", Agent: protocol.ProjectAgent{Provider: "claude", Model: "claude-2"}}})
		s.SelectWorkspace("b")
	})
	is("back where nothing was picked, after the project got another model", "claude", "claude-2", "default")
	do(func() {
		s.setProviders([]protocol.ProviderSnapshotEntry{ready("demo"), ready("claude")}, s.providerReads)
		s.SelectWorkspace("a")
	})
	is("the picked agent was removed meanwhile", "claude", "claude-2", "default")
}

// A workspace whose last session is archived or removed shows a new one's draft, which is set up at once and not by the next news from the host.
func TestStartAgentAfterTheLastSession(t *testing.T) {
	for how, leave := range map[string]func(s *AppState){
		"archived": func(s *AppState) { s.ArchiveSession("tour") },
		"removed":  func(s *AppState) { s.removeSession("tour") },
	} {
		app, s, _ := startArchiveApp(t, "a")
		app.Post(func() {
			s.Bots.Bots.Set(nil)
			s.Chat.Preferences.Set(ComposerPreferences{Provider: "claude"})
			s.Providers.Set([]protocol.ProviderSnapshotEntry{{Provider: "demo", Enabled: true, Status: protocol.ProviderStatusReady}, {Provider: "claude", Enabled: true, Status: protocol.ProviderStatusReady}})
			s.Sessions.Set([]protocol.SessionSnapshot{{ID: "tour", WorkspaceID: "a", Provider: "demo"}})
			s.SelectWorkspace("a")
			leave(s)
			if session, got := s.SelectedSessionID.GetUntracked(), s.ComposerProvider.GetUntracked(); session != "" || got != "claude" {
				t.Errorf("%s: session %q is open and the composer is set up for %q, want the agent of the host", how, session, got)
			}
		})
		app.Settle()
	}
}

// An agent that only stood in for the named one is not waited for when the named one is ready.
func TestStartAgentDoesNotWaitForAStandIn(t *testing.T) {
	h := newStartAgentHost("demo", "claude", "codex")
	claude, codex := h.providers[1], h.providers[2]
	h.providers[1] = away(claude)
	h.sayPreferences("claude")
	h.sayProviders()
	h.is(t, "the agent of the host is away from the start", "codex")
	h.providers[1], h.providers[2] = claude, away(codex)
	h.sayProviders()
	h.is(t, "it is back and the other one is away", "claude")
}
