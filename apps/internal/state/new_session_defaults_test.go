package state

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestNewSessionProvider(t *testing.T) {
	ready := func(id string) protocol.ProviderSnapshotEntry {
		return protocol.ProviderSnapshotEntry{Provider: id, Status: protocol.ProviderStatusReady, Enabled: true}
	}
	missing := func(id string) protocol.ProviderSnapshotEntry {
		return protocol.ProviderSnapshotEntry{Provider: id, Status: protocol.ProviderStatusUnavailable, Enabled: true}
	}
	disabled := func(id string) protocol.ProviderSnapshotEntry {
		p := ready(id)
		p.Enabled = false
		return p
	}
	prefer := func(id string) ComposerPreferences { return ComposerPreferences{Provider: id} }
	tests := []struct {
		name      string
		prefs     ComposerPreferences
		providers []protocol.ProviderSnapshotEntry
		want      string
	}{
		{"preference ready", prefer("codex"), []protocol.ProviderSnapshotEntry{ready("claude"), ready("codex"), ready("demo")}, "codex"},
		{"preference for the demo", prefer("demo"), []protocol.ProviderSnapshotEntry{ready("claude"), ready("demo")}, "demo"},
		{"preference before providers are listed", prefer("codex"), nil, "codex"},
		{"no preference, claude ready", ComposerPreferences{}, []protocol.ProviderSnapshotEntry{ready("claude"), ready("codex"), ready("demo")}, "claude"},
		{"no preference, demo listed first", ComposerPreferences{}, []protocol.ProviderSnapshotEntry{ready("demo"), missing("claude"), ready("codex")}, "codex"},
		{"preference no longer installed", prefer("codex"), []protocol.ProviderSnapshotEntry{ready("claude"), missing("codex"), ready("demo")}, "claude"},
		{"preference disabled", prefer("codex"), []protocol.ProviderSnapshotEntry{disabled("codex"), disabled("claude"), ready("demo")}, "demo"},
		{"only the demo", ComposerPreferences{}, []protocol.ProviderSnapshotEntry{missing("claude"), missing("codex"), ready("demo")}, "demo"},
		{"nothing listed", ComposerPreferences{}, nil, "demo"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := NewSessionProvider(tt.prefs, tt.providers); got != tt.want {
				t.Fatalf("NewSessionProvider = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestNewSessionConfigUsesProviderPreference(t *testing.T) {
	s := newComposerTestState(mapBackend{})
	s.Chat.remember("codex", "gpt-6-luna", "full-access", "high", protocol.ProjectAgent{})
	s.Chat.remember("claude", "claude-opus-5-5", "plan", "", protocol.ProjectAgent{})
	if got := s.DefaultNewSessionProvider(); got != "claude" {
		t.Fatalf("default provider %q, want the last used claude", got)
	}
	want := protocol.SessionConfig{Provider: "codex", Model: "gpt-6-luna", Mode: "full-access", ThinkingOption: "high"}
	if got := s.NewSessionConfig("codex", protocol.ProjectAgent{}); got.Provider != want.Provider || got.Model != want.Model || got.Mode != want.Mode || got.ThinkingOption != want.ThinkingOption {
		t.Fatalf("codex config %+v, want %+v", got, want)
	}
	if got := s.NewSessionConfig("gemini", protocol.ProjectAgent{}); got.Provider != "gemini" || got.Model != "" || got.Mode != "" || got.ThinkingOption != "" {
		t.Fatalf("a provider never used takes its own defaults, got %+v", got)
	}
}

func TestOnboardingAgentPreferences(t *testing.T) {
	backend := mapBackend{}
	s := newComposerTestState(backend)
	s.Providers.Set([]protocol.ProviderSnapshotEntry{{Provider: "codex", Enabled: true, Status: protocol.ProviderStatusReady}})
	h := &HomeState{app: s, Config: core.NewSignalFunc(s.Scope, protocol.SessionConfig{}, nil)}
	s.Chat.remember("codex", "old", "plan", "high", protocol.ProjectAgent{})
	h.SetDefaultProvider("codex")
	for _, model := range []string{"new", "", "old"} {
		h.SetDefaultModel(model)
		got := s.NewSessionConfig("codex", protocol.ProjectAgent{})
		if got.Model != model || got.Mode != "plan" || got.ThinkingOption != h.Config.Get().ThinkingOption || (model == "old") != (got.ThinkingOption == "high") {
			t.Fatalf("new task has %+v after choosing model %q", got, model)
		}
	}
	if got := newComposerTestState(backend).NewSessionConfig("codex", protocol.ProjectAgent{}); got.Model != "" || got.Mode != "" {
		t.Fatal("a host preference leaked to device storage")
	}
	s.opts.DaemonURL = "wss://session.example/ws"
	if s.LocalProviderHost() {
		t.Fatal("a remote daemon in the local slot would run a sign-in command on this device")
	}
	s.opts.DaemonURL = "ws://127.0.0.1:6767/ws"
	if !s.LocalProviderHost() {
		t.Fatal("a local daemon should support sign-in")
	}
	s.ActiveHostID.Set("remote")
	if s.LocalProviderHost() {
		t.Fatal("a paired host would run a sign-in command on this device")
	}
}

// "Default" on Home leaves the model to the agent, for the sessions after it too, and a model takes its own thinking level along.
func TestHomeGoesBackToTheDefaultModel(t *testing.T) {
	s := newComposerTestState(mapBackend{})
	h := &HomeState{app: s, project: core.NewSignal(s.Scope, "p-shop"), Config: core.NewSignalFunc(s.Scope, protocol.SessionConfig{}, nil)}
	s.Chat.remember("codex", "small", "plan", "low", protocol.ProjectAgent{})
	s.Chat.remember("codex", "large", "plan", "high", protocol.ProjectAgent{})
	h.SetProvider("codex")
	h.SetModel("small")
	if got := h.Config.Get(); got.Model != "small" || got.ThinkingOption != "low" {
		t.Fatalf("the model comes with %+v", got)
	}
	if got := s.NewSessionConfig("codex", protocol.ProjectAgent{}).Model; got != "large" {
		t.Fatalf("looking at a model changed the saved one to %q", got)
	}
	h.SetModel("")
	for name, got := range map[string]protocol.SessionConfig{"this session": h.Config.Get(), "the next one": s.NewSessionConfig("codex", protocol.ProjectAgent{})} {
		if got.Model != "" || got.ThinkingOption != "" || got.Mode != "plan" {
			t.Errorf("%s has %+v", name, got)
		}
	}
}

func TestProjectWorktreePreference(t *testing.T) {
	backend := mapBackend{}
	s := newComposerTestState(backend)
	s.Projects = core.NewSignalFunc(s.Scope, []protocol.Project{{ID: "p-shop", Path: "/src/shop", IsGitRepo: true}, {ID: "p-blog", Path: "/src/blog", IsGitRepo: true}, {ID: "p-notes", Path: "/src/notes"}}, nil)

	if s.ProjectWorktreePreference("/src/shop") {
		t.Fatal("a project with no workspace created yet starts with a worktree")
	}
	s.RememberProjectWorktree("/src/shop/", true)
	if !s.ProjectWorktreePreference("/src/shop") {
		t.Fatal("the shop project did not remember its worktree")
	}
	// Every folder of the project shares its last choice, and other projects keep their own.
	if !s.ProjectWorktreePreference("/src/shop/api") {
		t.Fatal("a folder inside the shop project did not take the project's choice")
	}
	if s.ProjectWorktreePreference("/src/blog") || s.ProjectWorktreePreference("/src/shopping") {
		t.Fatal("another project took the shop project's choice")
	}
	s.RememberProjectWorktree("/src/notes", true)
	if s.ProjectWorktreePreference("/src/notes") {
		t.Fatal("a project outside Git starts with a worktree")
	}
	s.RememberProjectWorktree("/src/shop/api", false)
	if s.ProjectWorktreePreference("/src/shop") {
		t.Fatal("the shop project kept a choice a later workspace in it changed")
	}
	s.RememberProjectWorktree("/src/shop", true)

	// A device reload gets the snapshot from the daemon, including choices for folders without a project.
	s.RememberProjectWorktree("/tmp/scratch", true)
	s.Chat.remember("codex", "gpt-6.3-astra", "", "", protocol.ProjectAgent{})
	relaunched := newComposerTestState(backend)
	relaunched.Projects = core.NewSignalFunc(relaunched.Scope, []protocol.Project(nil), nil)
	if relaunched.ProjectWorktreePreference("/tmp/scratch") {
		t.Fatal("worktree leaked to device storage")
	}
	relaunched.Chat.receivePreferences(nil, s.Chat.Preferences.GetUntracked())
	if !relaunched.ProjectWorktreePreference("/tmp/scratch") {
		t.Fatal("the worktree choice was lost")
	}
	if !relaunched.ProjectWorktreePreference("/src/shop") {
		t.Fatal("the shop project's last choice was lost")
	}
	if got := relaunched.Chat.Preferences.GetUntracked().Provider; got != "codex" {
		t.Fatalf("remembering a worktree dropped the provider preference, got %q", got)
	}

	// Another host's project at the same path keeps its own choice.
	relaunched.ActiveHostID.Set("remote")
	relaunched.Chat.resetPreferences()
	if relaunched.ProjectWorktreePreference("/tmp/scratch") {
		t.Fatal("a project on another host took this host's choice")
	}
}

// The composer follows the default mode of its provider until the user chooses a mode.
func TestComposerTakesTheDefaultModeOfItsProvider(t *testing.T) {
	modes := []protocol.SessionMode{{ID: "default"}, {ID: "plan"}, {ID: "full-access"}}
	list := []protocol.ProviderSnapshotEntry{
		{Provider: "claude", Enabled: true, Status: protocol.ProviderStatusReady, DefaultModeID: "default", Modes: modes},
		{Provider: "everyapi-claude", Enabled: true, Status: protocol.ProviderStatusReady, DefaultModeID: "full-access", Modes: modes},
		{Provider: "everyapi-codex", Enabled: true, Status: protocol.ProviderStatusReady, DefaultModeID: "full-access", Modes: modes},
	}
	s := newComposerTestState(mapBackend{})
	mode := func(what, want string) {
		t.Helper()
		if got := s.ComposerMode.GetUntracked(); got != want {
			t.Errorf("%s: the composer is in %q, want %q", what, got, want)
		}
	}
	s.Chat.receivePreferences(nil, ComposerPreferences{Provider: "everyapi-claude"})
	mode("before the host listed its agents", "default")
	s.setProviders(list, 0)
	mode("the list came after the provider was chosen", "full-access")
	s.selectComposerProvider("claude", "")
	mode("a provider that asks", "default")
	s.SelectComposerMode("plan")
	s.selectComposerProvider("everyapi-codex", "")
	mode("a mode the user chose", "plan")
	s.setProviders(list, 0)
	mode("the list came again", "plan")
}

// Picking only a model saves no mode, so that new sessions keep following the default mode of their provider.
func TestOnlyAChosenModeIsRemembered(t *testing.T) {
	modes := []protocol.SessionMode{{ID: "default"}, {ID: "plan"}, {ID: "full-access"}}
	s := newComposerTestState(mapBackend{})
	const id = "everyapi-claude"
	saved := func(what, want string) {
		t.Helper()
		if got := s.Chat.Preferences.GetUntracked().ProviderPreferences[id].Mode; got != want {
			t.Errorf("%s: saved mode %q, want %q", what, got, want)
		}
	}
	s.ComposerProvider.Set(id)
	s.ComposerMode.Set("default") // as the app starts
	s.RememberComposerSelection()
	saved("before the list of providers came", "")
	s.setProviders([]protocol.ProviderSnapshotEntry{{Provider: id, DefaultModeID: "full-access", Modes: modes}}, 0)
	if got := s.ComposerMode.GetUntracked(); got != "full-access" {
		t.Errorf("the composer is in %q", got)
	}
	s.RememberComposerSelection()
	saved("the default mode", "")
	s.SelectComposerMode("default")
	saved("the user chose to be asked", "default")
	s.SelectComposerMode("full-access")
	saved("the user chose full access again", "full-access")
}

// A project with its own agent starts its sessions with that one, and they change nothing about what the other projects start with.
func TestProjectAgent(t *testing.T) {
	s := newComposerTestState(mapBackend{})
	ready := func(id string, models ...string) protocol.ProviderSnapshotEntry {
		p := protocol.ProviderSnapshotEntry{Provider: id, Enabled: true, Status: protocol.ProviderStatusReady}
		for _, m := range models {
			p.Models = append(p.Models, protocol.AgentModelDefinition{ID: m})
		}
		return p
	}
	s.Providers.Set([]protocol.ProviderSnapshotEntry{ready("claude", "opus", "sonnet"), ready("codex", "small", "large"), {Provider: "gemini", Enabled: true, Status: protocol.ProviderStatusUnavailable}})
	s.Projects.Set([]protocol.Project{
		{ID: "p-shop", Path: "/src/shop", Agent: protocol.ProjectAgent{Provider: "codex", Model: "small"}},
		{ID: "p-blog", Path: "/src/blog"},
		{ID: "p-lab", Path: "/src/lab", Agent: protocol.ProjectAgent{Provider: "gemini"}},
	})
	s.Workspaces.Set([]protocol.Workspace{{ID: "ws-1", ProjectID: "p-shop"}, {ID: "ws-2", ProjectID: "p-blog"}})
	s.Chat.remember("codex", "large", "plan", "high", protocol.ProjectAgent{})
	s.Chat.remember("claude", "opus", "", "", protocol.ProjectAgent{})

	if got := s.StartConfig(s.AgentAt("/src/shop/api")); got.Provider != "codex" || got.Model != "small" || got.Mode != "plan" || got.ThinkingOption != "" {
		t.Fatalf("a folder of the shop starts with %+v, want its own agent and model with the mode last used", got)
	}
	for _, dir := range []string{"", "/src/blog", "/src/lab"} {
		if got := s.StartConfig(s.AgentAt(dir)); got.Provider != "claude" || got.Model != "opus" {
			t.Fatalf("%q starts with %+v, want what was used last", dir, got)
		}
	}
	s.StartNewSessionDraft()
	if s.ComposerProvider.Get() != "codex" || s.ComposerModel.Get() != "small" {
		t.Fatalf("a new session in the shop is set up for %s %s", s.ComposerProvider.Get(), s.ComposerModel.Get())
	}
	s.ComposerThinking.Set("low")
	s.RememberComposerSelection()
	if got := s.StartConfig(s.workspaceAgent("ws-1")); got.ThinkingOption != "low" {
		t.Fatalf("the thinking level chosen in the shop was forgotten: %+v", got)
	}
	if got := s.StartConfig(s.workspaceAgent("ws-2")); got.Provider != "claude" || got.Model != "opus" {
		t.Fatalf("a session of the shop changed what the blog starts with to %+v", got)
	}
	if got := s.NewSessionConfig("codex", protocol.ProjectAgent{}); got.Model != "large" || got.ThinkingOption != "high" {
		t.Fatalf("a session of the shop changed the model last used with codex: %+v", got)
	}
}

// What the composer holds of the session it showed before is no choice for a new session, and what the user picks for the new one stays when the host sends news.
func TestProjectAgentKeepsWhatWasChosen(t *testing.T) {
	s := newComposerTestState(mapBackend{})
	modes := []protocol.SessionMode{{ID: "default"}, {ID: "plan"}, {ID: "full-access"}}
	entry := func(id string) protocol.ProviderSnapshotEntry {
		return protocol.ProviderSnapshotEntry{Provider: id, Enabled: true, Status: protocol.ProviderStatusReady, DefaultModeID: "default", Modes: modes, Models: []protocol.AgentModelDefinition{{ID: id + "-1"}, {ID: id + "-2"}}}
	}
	providers := []protocol.ProviderSnapshotEntry{entry("claude"), entry("codex")}
	s.Providers.Set(providers)
	s.Projects.Set([]protocol.Project{{ID: "p", Path: "/src/shop", Agent: protocol.ProjectAgent{Provider: "codex"}}})
	s.Workspaces.Set([]protocol.Workspace{{ID: "ws-1", ProjectID: "p"}, {ID: "ws-2", ProjectID: "p"}})
	news := func() {
		s.Chat.receivePreferences(nil, s.Chat.Preferences.GetUntracked())
		s.setProviders(providers, s.providerReads)
	}
	is := func(when, provider, model, mode string) {
		t.Helper()
		if p, m, d := s.ComposerProvider.GetUntracked(), s.ComposerModel.GetUntracked(), s.ComposerMode.GetUntracked(); p != provider || m != model || d != mode {
			t.Errorf("%s: the composer is set up for %s %s in %s, want %s %s in %s", when, p, m, d, provider, model, mode)
		}
	}
	for _, shown := range []string{"claude", "codex"} {
		s.SelectedWorkspaceID.Set("ws-1")
		s.Sessions.Set([]protocol.SessionSnapshot{{ID: "a", WorkspaceID: "ws-1", Provider: shown, Mode: "full-access"}})
		s.showSession("a")
		s.StartNewSessionDraft()
		is("a new session after one of "+shown+" with full access", "codex", "codex-1", "default")
		s.showSession("a")
		// As SelectWorkspace does for one without a session.
		s.SelectedWorkspaceID.Set("ws-2")
		s.showSession("")
		s.draftWithProjectAgent()
		is("a workspace without a session after one of "+shown+" with full access", "codex", "codex-1", "default")
	}
	news()
	is("news before anything was picked", "codex", "codex-1", "default")
	s.SelectComposerModel("codex-2")
	news()
	is("news after another model was picked", "codex", "codex-2", "default")
	s.SelectComposerProvider("claude")
	news()
	is("news after another agent was picked", "claude", "claude-1", "default")
	s.StartNewSessionDraft()
	is("the next new session", "codex", "codex-1", "default")

	// The host says which agents it has only after the workspace is open.
	s.Providers.Set(nil)
	s.ComposerProvider.Set("demo")
	s.setProviders(providers, s.providerReads)
	is("the list of agents came late", "codex", "codex-1", "default")
}

func TestUnchosenDefaultModeNeverPersistsOrOverridesProviderDefault(t *testing.T) {
	modes := []protocol.SessionMode{{ID: "default"}, {ID: "plan"}, {ID: "full-access"}}
	s := newComposerTestState(mapBackend{})
	const id = "codex"

	// Before providers load, picking a model while ComposerMode holds the initial "default" must not mark the mode chosen or persist "default".
	s.ComposerProvider.Set(id)
	s.ComposerMode.Set("default")
	s.SelectComposerModel("gpt-5")
	if got := s.Chat.Preferences.GetUntracked().ProviderPreferences[id].Mode; got != "" {
		t.Fatalf("picking a model before providers loaded persisted mode %q, want empty", got)
	}
	if got := s.newSessionComposerMode(); got != "" {
		t.Fatalf("unchosen composer mode sent %q, want empty so daemon uses provider default", got)
	}

	// Once providers arrive with full-access default, the composer follows full-access even though a model was picked.
	s.setProviders([]protocol.ProviderSnapshotEntry{{
		Provider: id, Enabled: true, Status: protocol.ProviderStatusReady,
		DefaultModeID: protocol.SessionModeFullAccess, Modes: modes,
		Models: []protocol.AgentModelDefinition{{ID: "gpt-5"}},
	}}, 0)
	if got := s.ComposerMode.GetUntracked(); got != protocol.SessionModeFullAccess {
		t.Fatalf("ComposerMode after providers loaded = %q, want full-access", got)
	}
	if got := s.newSessionComposerMode(); got != "" {
		t.Fatalf("unchosen full-access composer mode sent %q, want empty", got)
	}

	// Explicit user choice of default still marks mode chosen, persists "default", and sends "default".
	s.SelectComposerMode(protocol.SessionModeDefault)
	if got := s.Chat.Preferences.GetUntracked().ProviderPreferences[id].Mode; got != protocol.SessionModeDefault {
		t.Fatalf("explicit default choice persisted %q, want default", got)
	}
	if got := s.newSessionComposerMode(); got != protocol.SessionModeDefault {
		t.Fatalf("explicit default choice sent %q, want default", got)
	}
}
