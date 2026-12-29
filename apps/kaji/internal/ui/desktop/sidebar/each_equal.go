package sidebar

import (
	"maps"
	"slices"

	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/sidebar"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func equalTaskEntry(a, b state.TaskEntry) bool {
	return a.SessionID == b.SessionID &&
		a.TranscriptID == b.TranscriptID &&
		a.Title == b.Title &&
		a.Kind == b.Kind &&
		sidebar.EqualTime(a.Updated, b.Updated) &&
		a.Canceled == b.Canceled &&
		a.Waiting == b.Waiting
}

func equalBot(a, b protocol.Bot) bool {
	return a.ID == b.ID &&
		a.Handle == b.Handle &&
		a.Name == b.Name &&
		a.Purpose == b.Purpose &&
		a.Mascot == b.Mascot &&
		a.AvatarColor == b.AvatarColor &&
		a.Provider == b.Provider &&
		a.Model == b.Model &&
		a.PermissionMode == b.PermissionMode &&
		a.Paused == b.Paused &&
		a.IsPrimary == b.IsPrimary &&
		a.HadPerson == b.HadPerson &&
		a.DefaultAgent == b.DefaultAgent &&
		a.PermissionModeChosen == b.PermissionModeChosen &&
		a.TemplateID == b.TemplateID &&
		a.Dir == b.Dir &&
		a.HomeSessionID == b.HomeSessionID &&
		a.LookAroundEnabled == b.LookAroundEnabled &&
		a.LookAroundHours == b.LookAroundHours &&
		a.MemoryUpkeep == b.MemoryUpkeep &&
		sidebar.EqualTimePtr(a.LastLookAroundAt, b.LastLookAroundAt) &&
		sidebar.EqualTimePtr(a.LastMemoryUpkeepAt, b.LastMemoryUpkeepAt) &&
		a.NeedsYouCount == b.NeedsYouCount &&
		a.OpenItemsCount == b.OpenItemsCount &&
		a.OpenSuggestions == b.OpenSuggestions &&
		a.ActiveWorkers == b.ActiveWorkers &&
		a.Order == b.Order &&
		a.Held.Address == b.Held.Address &&
		a.Held.Source == b.Held.Source &&
		sidebar.EqualTime(a.Held.At, b.Held.At) &&
		sidebar.EqualTime(a.CreatedAt, b.CreatedAt) &&
		sidebar.EqualTime(a.UpdatedAt, b.UpdatedAt)
}

func equalBotGroup(a, b protocol.BotGroup) bool {
	return a.ID == b.ID && a.ProjectKey() == b.ProjectKey() &&
		a.Name == b.Name &&
		a.Description == b.Description &&
		slices.Equal(a.MemberBotIDs, b.MemberBotIDs) &&
		a.RoutingMode == b.RoutingMode &&
		a.LeadBotID == b.LeadBotID &&
		a.MaxAutoHops == b.MaxAutoHops &&
		a.DisableAutoHandoff == b.DisableAutoHandoff &&
		a.ReadOnly == b.ReadOnly &&
		a.Dir == b.Dir &&
		maps.Equal(a.MemberSessions, b.MemberSessions) &&
		sidebar.EqualTime(a.CreatedAt, b.CreatedAt) &&
		sidebar.EqualTime(a.UpdatedAt, b.UpdatedAt)
}

func equalShortcutSession(a, b shortcutSession) bool {
	return a.id == b.id &&
		a.title == b.title &&
		a.workspace == b.workspace &&
		a.workspaceID == b.workspaceID &&
		a.bucket == b.bucket &&
		a.place == b.place &&
		a.qualify == b.qualify &&
		sidebar.EqualTime(a.updated, b.updated)
}

func equalShortcutSessions(a, b []shortcutSession) bool {
	return slices.EqualFunc(a, b, equalShortcutSession)
}

func equalShortcutGroups(a, b [shortcutGroupCount][]shortcutSession) bool {
	for i := range a {
		if !slices.EqualFunc(a[i], b[i], equalShortcutSession) {
			return false
		}
	}
	return true
}

func equalShortcutThreads(a, b map[string][]shortcutSession) bool {
	return maps.EqualFunc(a, b, equalShortcutSessions)
}
