package state

import (
	"cmp"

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
	s.Scope.Batch(func() {
		s.SelectedProfileID.Set("")
		s.ComposerMode.Set("")
		s.composeWith(*p, own.Model)
	})
	return true
}

// followProjectAgent is draftWithProjectAgent for news from the host, which leaves a draft alone that the user has begun to write or has picked something for.
func (s *AppState) followProjectAgent() bool {
	if s.SelectedSessionID.GetUntracked() != "" || s.workspaceAgent(s.SelectedWorkspaceID.GetUntracked()).Provider == "" {
		return false
	}
	return s.draftChosen || s.ComposerDraft.GetUntracked() != "" || s.draftWithProjectAgent()
}
