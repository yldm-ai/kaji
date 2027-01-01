package state

import (
	"cmp"
	"slices"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// projectAgent is the agent of its own that p has for new sessions, nothing while the host does not offer it ready (tracked).
func (s *AppState) projectAgent(p *protocol.Project) protocol.ProjectAgent {
	providers := s.Providers.Get()
	if p == nil || p.Agent.Provider == "" || NewSessionProvider(ComposerPreferences{Provider: p.Agent.Provider}, providers) != p.Agent.Provider {
		return protocol.ProjectAgent{}
	}
	return p.Agent
}

// AgentAt is the agent of its own that the project holding the folder dir has on the active host (tracked).
func (s *AppState) AgentAt(dir string) protocol.ProjectAgent {
	s.Projects.Get()
	if dir == "" {
		return s.projectAgent(nil)
	}
	return s.projectAgent(s.projectHolding(dir))
}

// agentOf is the agent of its own that the project with id has.
func (s *AppState) agentOf(id string) protocol.ProjectAgent {
	projects := s.Projects.GetUntracked()
	for i := range projects {
		if projects[i].ID == id {
			return core.Untracked(s.Scope, func() protocol.ProjectAgent { return s.projectAgent(&projects[i]) })
		}
	}
	return protocol.ProjectAgent{}
}

// workspaceAgent is the agent of its own that the project of workspace id has.
func (s *AppState) workspaceAgent(id string) protocol.ProjectAgent {
	workspaces := s.Workspaces.GetUntracked()
	if i := s.wsIdx.findWorkspace(workspaces, id); i >= 0 {
		return s.agentOf(workspaces[i].ProjectID)
	}
	return protocol.ProjectAgent{}
}

// projectAgentFirst reports whether own, the agent of its own that a project has, goes before the agent of bot, who gets the new session. A bot picked in place of the primary one brings its own.
func projectAgentFirst(bot *protocol.Bot, own protocol.ProjectAgent) bool {
	return own.Provider != "" && (bot == nil || bot.IsPrimary)
}

// StartConfig is what a new session starts with where the user picks nothing: the project's own agent, else the host's (see DefaultNewSessionProvider).
func (s *AppState) StartConfig(own protocol.ProjectAgent) protocol.SessionConfig {
	return s.NewSessionConfig(cmp.Or(own.Provider, s.DefaultNewSessionProvider()), own)
}

// HostStart is StartConfig for a project without an agent of its own: what the guide sets up (tracked).
func (s *AppState) HostStart() protocol.SessionConfig {
	s.Chat.Preferences.Get()
	s.Providers.Get()
	return s.StartConfig(protocol.ProjectAgent{})
}

// draftWithItsAgent sets the new session's draft of the selected workspace up with the agent it runs on unless the user picks another, that of the bot who gets it or of the project, and reports whether there is one.
func (s *AppState) draftWithItsAgent() bool {
	own := s.workspaceAgent(s.SelectedWorkspaceID.GetUntracked())
	if b := core.Untracked(s.Scope, func() *protocol.Bot { return s.Bots.ProjectBot(s.Bots.WorkspaceProjectID()) }); b != nil && !projectAgentFirst(b, own) {
		if p := s.ProviderByID(b.Provider); p != nil {
			s.draftChosen = false
			s.modeChosen = false
			s.Scope.Batch(func() {
				s.SelectedProfileID.Set("")
				s.ComposerMode.Set("")
				s.composeWith(*p, b.Model)
			})
			return true
		}
	}
	return s.draftWithProjectAgent()
}

// draftWithProjectAgent sets the new session's draft of the selected workspace up with the agent of its project, and reports whether the project has one of its own. The mode is the one last used with that agent, else its default: the composer may still hold the mode of the session it showed before, which nobody chose for this one.
func (s *AppState) draftWithProjectAgent() bool {
	own := s.workspaceAgent(s.SelectedWorkspaceID.GetUntracked())
	p := s.ProviderByID(own.Provider)
	if p == nil {
		return false
	}
	s.draftChosen = false
	s.modeChosen = false
	s.Scope.Batch(func() {
		s.SelectedProfileID.Set("")
		s.ComposerMode.Set("")
		s.composeWith(*p, own.Model)
	})
	return true
}

// startNames is what names the agent of a new session, the one that goes first in front: its project, the bot who gets it and the host's preferences.
type startNames [3]protocol.ProjectAgent

// namesOfStart is what names the agent of a new session in the selected workspace now, also one that is not ready.
func (s *AppState) namesOfStart() startNames {
	return core.Untracked(s.Scope, func() startNames {
		names := startNames{2: {Provider: s.Chat.Preferences.Get().Provider}}
		project := s.Bots.WorkspaceProjectID()
		b := s.Bots.ProjectBot(project)
		if b != nil {
			names[1] = protocol.ProjectAgent{Provider: b.Provider, Model: b.Model}
		}
		projects := s.Projects.Get()
		if i := slices.IndexFunc(projects, func(p protocol.Project) bool { return p.ID == project }); i >= 0 && projectAgentFirst(b, projects[i].Agent) {
			names[0] = projects[i].Agent
		}
		return names
	})
}

// agentReady reports whether the host offers the agent id ready to run.
func (s *AppState) agentReady(id string) bool {
	p := s.ProviderByID(id)
	return p != nil && p.Enabled && p.Status == protocol.ProviderStatusReady
}

// noteStart remembers what the new session's draft was set up by.
func (s *AppState) noteStart() {
	s.draftSettled, s.draftNames = s.startKnown(), nil
	if s.agentReady(s.ComposerProvider.GetUntracked()) {
		names := s.namesOfStart()
		s.draftNames = &names
	}
}

// draftAgentAway reports whether the new session's draft waits for its agent, which was ready when the draft was set up and is not now, as while its program is updated. It does while the host still offers that agent and the same names stand, unless the agent only stood in for a named one that is ready now.
func (s *AppState) draftAgentAway() bool {
	p := s.ProviderByID(s.ComposerProvider.GetUntracked())
	if s.draftNames == nil || p == nil || !p.Enabled || p.Status == protocol.ProviderStatusReady {
		return false
	}
	names := s.namesOfStart()
	if *s.draftNames != names {
		return false
	}
	for _, named := range names {
		if named.Provider == p.Provider {
			return true
		}
		if s.agentReady(named.Provider) {
			return false
		}
	}
	return true
}

// draftSetup is what the new session's draft of a workspace is set up with, kept while another workspace is open.
type draftSetup struct {
	provider, model, mode, thinking, profile string
	options                                  map[string]any
	chosen, modeChosen, settled              bool
	names                                    *startNames
}

// draftSetup is what the new session's draft on screen is set up with, nil while a session is open.
func (s *AppState) draftSetup() *draftSetup {
	if s.SelectedSessionID.GetUntracked() != "" {
		return nil
	}
	return &draftSetup{
		provider: s.ComposerProvider.GetUntracked(), model: s.ComposerModel.GetUntracked(), mode: s.ComposerMode.GetUntracked(), thinking: s.ComposerThinking.GetUntracked(), profile: s.SelectedProfileID.GetUntracked(),
		options: s.ComposerOptions.GetUntracked(), chosen: s.draftChosen, modeChosen: s.modeChosen, settled: s.draftSettled, names: s.draftNames,
	}
}

// resumeDraft sets the new session's draft up as it was left, brings it up to what the host said since, and reports whether there was one with an agent that the host still has.
func (s *AppState) resumeDraft(d *draftSetup) bool {
	if d == nil || len(s.Providers.GetUntracked()) > 0 && s.ProviderByID(d.provider) == nil {
		return false
	}
	s.Scope.Batch(func() {
		s.ComposerProvider.Set(d.provider)
		s.ComposerModel.Set(d.model)
		s.ComposerMode.Set(d.mode)
		s.ComposerThinking.Set(d.thinking)
		s.ComposerOptions.Set(d.options)
		s.SelectedProfileID.Set(s.knownProfile(d.profile))
	})
	s.draftChosen, s.modeChosen, s.draftSettled, s.draftNames = d.chosen, d.modeChosen, d.settled, d.names
	s.followStartAgent()
	return true
}

// setUpDraft sets the new session's draft of the selected workspace up with what the session starts with unless the user picks something: the agent of the bot who gets it, that of the project, or else the host's (see DefaultNewSessionProvider). It never keeps what the composer held before, which is another session's or only stood for a host that had not answered.
func (s *AppState) setUpDraft() {
	if !s.draftWithItsAgent() {
		s.draftWithHostAgent()
	}
	s.noteStart()
}

// startKnown reports whether the host has said all that decides on the agent of a new session: its preferences, its agents and, where they get the sessions, its bots.
func (s *AppState) startKnown() bool {
	bots := core.Untracked(s.Scope, s.Bots.BotSessions)
	return s.Chat.heard && len(s.Providers.GetUntracked()) > 0 && (!bots || len(s.Bots.Bots.GetUntracked()) > 0)
}

// draftWithHostAgent sets the new session's draft up with the agent that the host starts new sessions with, and the model, mode and thinking level last used with it.
func (s *AppState) draftWithHostAgent() {
	id := s.DefaultNewSessionProvider()
	s.draftChosen = false
	s.modeChosen = false
	s.Scope.Batch(func() {
		s.SelectedProfileID.Set("")
		s.ComposerProvider.Set(id)
		s.ComposerModel.Set("")
		s.ComposerMode.Set(protocol.SessionModeDefault)
		s.ComposerThinking.Set("medium")
		s.Chat.applyProviderPreference(id)
		if p := s.ProviderByID(id); p != nil {
			s.ComposerOptions.Set(pruneOptions(s.ComposerOptions.GetUntracked(), ControlsForModel(*p, s.ComposerModel.GetUntracked())))
		}
	})
}

// hostAgentStands reports whether the draft keeps its agent because nobody has chosen one for the host and this one is still ready: another that became ready since is no reason to change it.
func (s *AppState) hostAgentStands() bool {
	id := s.ComposerProvider.GetUntracked()
	return s.Chat.Preferences.GetUntracked().Provider == "" && id != "demo" && NewSessionProvider(ComposerPreferences{Provider: id}, s.Providers.GetUntracked()) == id
}

// followStartAgent is setUpDraft for news from the host: its preferences, agents and bots come one after the other, in any order. Without the user a draft changes only when another agent is named for it, when the host no longer offers its agent, or when the named agent that another one stood in for gets ready. It never changes once the user has picked something for it, or has begun to write when all of the news were known.
func (s *AppState) followStartAgent() {
	if s.SelectedSessionID.GetUntracked() != "" || s.draftChosen || s.draftSettled && s.ComposerDraft.GetUntracked() != "" || s.draftAgentAway() {
		return
	}
	before := s.ComposerProvider.GetUntracked()
	if !s.draftWithItsAgent() && !(s.draftSettled && s.hostAgentStands()) {
		s.draftWithHostAgent()
	}
	s.noteStart()
	if s.ComposerProvider.GetUntracked() != before {
		s.RefreshComposerCommands()
	}
}
