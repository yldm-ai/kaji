package state

import (
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/system/errtrack"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// --- Settings sections and the setting index ---

// SettingsGroup is a heading of Settings' section list.
type SettingsGroup string

// The groups of Settings' section list, in its order.
const (
	SettingsGroupGeneral     SettingsGroup = "general"
	SettingsGroupSessions    SettingsGroup = "sessions"
	SettingsGroupCode        SettingsGroup = "code"
	SettingsGroupConnections SettingsGroup = "connections"
)

// Settings section ids, the values of AppState.SettingsSection. The ids earlier versions had (general, appearance, notifications, hosts, access, secrets, providers, profiles, prompts, voice, tunnels, integrations and shortcuts) are all still sections, so a caller that names one lands where it did; what moved out of them is reached by its setting id (OpenSetting).
const (
	SettingsGeneral       = "general"
	SettingsAppearance    = "appearance"
	SettingsNotifications = "notifications"
	SettingsShortcuts     = "shortcuts"
	SettingsVoice         = "voice"
	SettingsProviders     = "providers"
	SettingsModels        = "models"
	SettingsProfiles      = "profiles"
	SettingsPrompts       = "prompts"
	SettingsSessionTools  = "session-tools"
	SettingsMcp           = "mcp"
	SettingsHooks         = "hooks"
	SettingsBots          = "bots"
	SettingsStudio        = "studio"
	SettingsWorktrees     = "worktrees"
	SettingsIntegrations  = "integrations"
	SettingsSecrets       = "secrets"
	SettingsSharedPages   = "shared-pages"
	SettingsHosts         = "hosts"
	SettingsDevices       = "devices"
	SettingsAccess        = "access"
	SettingsTunnels       = "tunnels"
	SettingsDaemon        = "daemon"
	SettingsPlugins       = "plugins"
	SettingsAbout         = "about"
)

// SettingsSectionDef is a section of Settings and the group it is listed under; Plugins and About have none and come after the groups.
type SettingsSectionDef struct {
	ID    string
	Group SettingsGroup
}

// SettingsSections are Settings' sections in the order the section list shows them, each group's together.
var SettingsSections = []SettingsSectionDef{
	{SettingsGeneral, SettingsGroupGeneral},
	{SettingsAppearance, SettingsGroupGeneral},
	{SettingsNotifications, SettingsGroupGeneral},
	{SettingsShortcuts, SettingsGroupGeneral},
	{SettingsVoice, SettingsGroupGeneral},
	{SettingsProviders, SettingsGroupSessions},
	{SettingsModels, SettingsGroupSessions},
	{SettingsProfiles, SettingsGroupSessions},
	{SettingsPrompts, SettingsGroupSessions},
	{SettingsSessionTools, SettingsGroupSessions},
	{SettingsMcp, SettingsGroupSessions},
	{SettingsHooks, SettingsGroupSessions},
	{SettingsBots, SettingsGroupSessions},
	{SettingsStudio, SettingsGroupSessions},
	{SettingsWorktrees, SettingsGroupCode},
	{SettingsIntegrations, SettingsGroupCode},
	{SettingsSecrets, SettingsGroupCode},
	{SettingsSharedPages, SettingsGroupCode},
	{SettingsHosts, SettingsGroupConnections},
	{SettingsDevices, SettingsGroupConnections},
	{SettingsAccess, SettingsGroupConnections},
	{SettingsTunnels, SettingsGroupConnections},
	{SettingsDaemon, SettingsGroupConnections},
	{SettingsPlugins, ""},
	{SettingsAbout, ""},
}

// IsSettingsSection reports whether id names a section of SettingsSections.
func IsSettingsSection(id string) bool {
	for _, s := range SettingsSections {
		if s.ID == id {
			return true
		}
	}
	return false
}

// SettingEntry is a row of Settings that configures the app or the active host's daemon, which the row's settings-item-<ID> test id and OpenSetting find: Title is its locale message and Keywords other English words a search finds it by. Lists of things (hosts, providers, profiles, prompts, secrets, plugins, devices, keys) and the forms that add or edit one are not settings.
type SettingEntry struct {
	ID       string
	Section  string
	Title    func(locales.Messages) string
	Keywords []string
}

// literalTitle is the title of a row that shows a product's name, the same in every language.
func literalTitle(title string) func(locales.Messages) string {
	return func(locales.Messages) string { return title }
}

// SettingsIndex lists every setting, section by section in the order the rows show.
var SettingsIndex = []SettingEntry{
	{"general.language", SettingsGeneral, locales.Messages.Language, []string{"locale", "english", "chinese", "japanese"}},
	{"general.translate-replies", SettingsGeneral, locales.Messages.SettingsTranslateReplies, []string{"language", "translation", "translate", "automatic"}},
	{"general.translate-into", SettingsGeneral, locales.Messages.SettingsTranslateInto, []string{"language", "translation", "translate"}},
	{"general.translate-both", SettingsGeneral, locales.Messages.SettingsTranslateBoth, []string{"language", "translation", "translate", "original", "bilingual"}},
	{"general.enter-to-send", SettingsGeneral, locales.Messages.SettingsEnterToSend, []string{"return", "newline", "composer"}},
	{"general.browser-search", SettingsGeneral, locales.Messages.SettingsBrowserSearch, []string{"browser", "address bar", "google", "bing", "duckduckgo", "brave", "baidu"}},
	{"general.launch-at-login", SettingsGeneral, locales.Messages.SettingsLaunchAtLogin, []string{"login item", "startup", "autostart", "boot"}},
	{"general.start-hidden", SettingsGeneral, locales.Messages.SettingsStartHidden, []string{"login item", "startup", "autostart", "background", "tray", "minimized", "hidden"}},
	{"general.terminal-hooks", SettingsGeneral, locales.Messages.SettingsTerminalHooks, []string{"claude code", "codex", "opencode", "terminal"}},
	{"general.browser-tools", SettingsGeneral, locales.Messages.SettingsBrowserTools, []string{"browser", "mcp"}},
	{"general.browser-on-host", SettingsGeneral, locales.Messages.SettingsBrowserOnHost, []string{"browser", "chrome", "chromium", "headless", "server"}},
	{"general.remote-desktop", SettingsGeneral, locales.Messages.SettingsRemoteDesktop, []string{"remote desktop", "screen", "control", "vnc"}},
	{"general.remote-desktop-locks-again", SettingsGeneral, locales.Messages.SettingsRemoteDesktopLocksAgain, []string{"remote desktop", "lock", "screen", "unlock", "password"}},
	{"general.session-computer-use", SettingsGeneral, locales.Messages.SettingsSessionComputerUse, []string{"computer use", "sessions", "bots", "mouse", "keyboard", "screenshot"}},
	{"general.computer-use-asks", SettingsGeneral, locales.Messages.SettingsComputerUseAsks, []string{"computer use", "apps", "allow", "permission"}},
	{"general.failed-checks", SettingsGeneral, locales.Messages.SettingsFailedChecks, []string{"ci", "checks", "pull request", "pipeline"}},
	{"general.usage-limit-auto-resume", SettingsGeneral, locales.Messages.SettingsUsageLimitAutoResume, []string{"usage limit", "resume", "quota"}},
	{"general.review-auto-send", SettingsGeneral, locales.Messages.SettingsReviewAutoSend, []string{"review", "findings"}},
	{"general.archive-finished", SettingsGeneral, locales.Messages.SettingsArchiveFinished, []string{"archive", "archived", "finished", "done", "cleanup"}},
	{"updates.check", SettingsGeneral, locales.Messages.SettingsCheckUpdates, []string{"update", "version"}},
	{"updates.mode", SettingsGeneral, locales.Messages.UpdateMode, []string{"update", "automatic"}},
	{"updates.channel", SettingsGeneral, locales.Messages.UpdateChannel, []string{"update", "beta", "stable"}},
	{"general.keep-conversations", SettingsGeneral, locales.Messages.SettingsKeepConversations, []string{"offline", "privacy", "cache", "storage", "conversations"}},
	{"general.crash-reports", SettingsGeneral, locales.Messages.SettingsCrashReports, []string{"privacy", "sentry", "errors", "telemetry"}},

	{"appearance.dock", SettingsAppearance, locales.Messages.SettingsShowInDock, []string{"dock", "menu bar", "tray", "hide", "icon", "app switcher"}},
	{"appearance.plugin-theme", SettingsAppearance, locales.Messages.PluginsColorTheme, []string{"theme", "plugin"}},
	{"appearance.interface-size", SettingsAppearance, locales.Messages.SettingsInterfaceSize, []string{"font", "zoom", "size"}},
	{"appearance.code-size", SettingsAppearance, locales.Messages.SettingsCodeSize, []string{"font", "editor", "size"}},
	{"appearance.interface-font", SettingsAppearance, locales.Messages.SettingsInterfaceFont, []string{"font", "family", "typeface"}},
	{"appearance.code-font", SettingsAppearance, locales.Messages.SettingsCodeFont, []string{"font", "family", "editor", "monospace"}},
	{"appearance.chat-width", SettingsAppearance, locales.Messages.SettingsChatWidth, []string{"chat", "conversation", "wide", "width"}},
	{"appearance.desktop-pet", SettingsAppearance, locales.Messages.PetTitle, []string{"companion", "character", "mascot", "floating"}},
	{"appearance.tools", SettingsAppearance, locales.Messages.SettingsTools, []string{"hide", "show", "sidebar", "tool bar", "menu", "buttons"}},
	{"appearance.workspace-tabs", SettingsAppearance, locales.Messages.SettingsShowWorkspaceTabs, []string{"tab row", "workspace"}},
	{"appearance.color-theme", SettingsAppearance, locales.Messages.ShellThemes, []string{"dark", "light", "system", "appearance", "color", "palette", "scheme", "theme", "catppuccin", "dracula", "gruvbox", "nord", "solarized", "tokyo night"}},
	{"terminal.font", SettingsAppearance, locales.Messages.TerminalFont, []string{"terminal", "font", "family"}},
	{"terminal.font-size", SettingsAppearance, locales.Messages.TerminalFontSize, []string{"terminal", "font", "size"}},
	{"terminal.dark-theme", SettingsAppearance, locales.Messages.TerminalDarkTheme, []string{"terminal", "color", "ghostty", "theme"}},
	{"terminal.light-theme", SettingsAppearance, locales.Messages.TerminalLightTheme, []string{"terminal", "color", "ghostty", "theme"}},
	{"terminal.cursor", SettingsAppearance, locales.Messages.TerminalCursor, []string{"terminal", "caret", "cursor"}},
	{"terminal.contrast", SettingsAppearance, locales.Messages.TerminalContrast, []string{"terminal", "readable", "color"}},
	{"terminal.cursor-blink", SettingsAppearance, locales.Messages.TerminalCursorBlink, []string{"terminal", "caret", "cursor"}},
	{"terminal.profiles", SettingsAppearance, locales.Messages.TerminalProfiles, []string{"terminal", "shell", "fish", "zsh", "bash", "powershell", "command"}},
	{"terminal.import", SettingsAppearance, locales.Messages.TerminalImport, []string{"terminal", "ghostty", "kitty", "alacritty"}},
	{"chat.display", SettingsAppearance, locales.Messages.ChatDisplayLabel, []string{"chat", "tool calls", "collapse"}},
	{"chat.outline", SettingsAppearance, locales.Messages.ChatOutlineTitle, []string{"chat", "outline", "prompts"}},

	{"notifications.enabled", SettingsNotifications, locales.Messages.NotifyEnabled, []string{"notify", "alerts"}},
	{"notifications.permission", SettingsNotifications, locales.Messages.NotifyPermission, []string{"notify", "system"}},
	{"notifications.play-sound", SettingsNotifications, locales.Messages.NotifyPlaySound, []string{"sound", "audio"}},
	{"notifications.sound", SettingsNotifications, locales.Messages.NotifySound, []string{"sound", "audio"}},
	{"notifications.volume", SettingsNotifications, locales.Messages.NotifyVolume, []string{"sound", "loud"}},
	{"notifications.in-background", SettingsNotifications, locales.Messages.NotifyInBackground, []string{"background", "refresh", "closed", "battery"}},
	{"notifications.live-activity", SettingsNotifications, locales.Messages.LiveActivity, []string{"lock screen", "dynamic island", "ongoing"}},
	{"notifications.live-approvals", SettingsNotifications, locales.Messages.LiveApprovals, []string{"lock screen", "approve", "permission"}},
	{"notifications.test", SettingsNotifications, locales.Messages.NotifyTest, []string{"notify", "try"}},
	{"notifications.event-session-permission", SettingsNotifications, locales.Messages.NotifyTitleSessionPermission, []string{"notify", "approval", "permission"}},
	{"notifications.event-session-error", SettingsNotifications, locales.Messages.NotifySessionErrorLabel, []string{"notify", "error", "failed"}},
	{"notifications.event-session-finished", SettingsNotifications, locales.Messages.NotifyTitleSessionFinished, []string{"notify", "done", "finished"}},
	{"notifications.finished-every", SettingsNotifications, locales.Messages.NotifyFinishedEvery, []string{"notify", "bundle", "interval", "quiet", "digest"}},
	{"notifications.event-terminal-needs-input", SettingsNotifications, locales.Messages.NotifyTitleTerminalNeedsInput, []string{"notify", "terminal"}},
	{"notifications.event-terminal-finished", SettingsNotifications, locales.Messages.NotifyTitleTerminalFinished, []string{"notify", "terminal"}},
	{"notifications.muted-urgent", SettingsNotifications, locales.Messages.NotifyMutedUrgent, []string{"mute", "urgent"}},

	{"voice.mode", SettingsVoice, locales.Messages.VoiceModeToggle, []string{"voice", "speech"}},
	{"voice.server-stt", SettingsVoice, locales.Messages.VoiceRecognition, []string{"whisper", "dictation", "stt", "x-asr", "nsgo-voice"}},
	{"voice.assistant", SettingsVoice, locales.Messages.VoiceAssistantToggle, []string{"voice", "assistant", "session"}},
	{"voice.stt-endpoint", SettingsVoice, locales.Messages.VoiceSTTEndpoint, []string{"openai", "whisper", "transcription"}},
	{"voice.tts-endpoint", SettingsVoice, locales.Messages.VoiceTTSEndpoint, []string{"openai", "speech"}},
	{"voice.key", SettingsVoice, locales.Messages.KajiAgentServiceKey, []string{"openai", "whisper", "speech", "secret"}},
	{"voice.name", SettingsVoice, locales.Messages.SettingsVoice, []string{"alloy", "nova", "tts"}},
	{"voice.language", SettingsVoice, locales.Messages.VoiceLanguage, []string{"speech", "language"}},
	{"voice.assistant-provider", SettingsVoice, locales.Messages.VoiceAssistantProvider, []string{"voice", "provider"}},

	{"auto-review.model", SettingsModels, locales.Messages.AutoReviewModel, []string{"auto review", "reviewer", "permission", "auto mode"}},
	{"backup-models.account-pool", SettingsModels, locales.Messages.AccountPoolTitle, []string{"account pool", "multi-account", "quota", "rotation", "everyapi", "claude", "codex", "antigravity", "grok"}},
	{"backup-models.provider-fallback", SettingsModels, locales.Messages.ProviderFallbackTitle, []string{"fallback", "rate limit", "429", "provider", "rotation", "codex", "claude", "antigravity"}},
	{"backup-models.add", SettingsModels, locales.Messages.BackupModelsTitle, []string{"fallback", "backup", "usage limit", "quota", "outage"}},
	{"limits.turn-time", SettingsModels, locales.Messages.SettingsLimitsTurnTime, []string{"turn limit", "timeout", "minutes"}},
	{"limits.turn-cost", SettingsModels, locales.Messages.SettingsLimitsTurnCost, []string{"turn limit", "cost", "budget"}},
	{"limits.session-cost", SettingsModels, locales.Messages.SettingsLimitsSessionCost, []string{"cost", "cap", "budget"}},
	{"limits.automation-day", SettingsModels, locales.Messages.SettingsLimitsAutomationDay, []string{"cost", "budget", "daily", "schedule", "bot", "board"}},
	{"limits.subagent-turns", SettingsModels, locales.Messages.SettingsLimitsChildTurns, []string{"subagent", "budget", "turns"}},
	{"limits.subagent-tokens", SettingsModels, locales.Messages.SettingsLimitsChildTokens, []string{"subagent", "budget", "tokens"}},
	{"limits.subagent-cost", SettingsModels, locales.Messages.SettingsLimitsChildCost, []string{"subagent", "budget", "cost"}},
	{"limits.swarm-tasks", SettingsModels, locales.Messages.SettingsLimitsSwarmTasks, []string{"swarm", "budget", "parts"}},
	{"limits.swarm-workers", SettingsModels, locales.Messages.SettingsLimitsSwarmWorkers, []string{"swarm", "budget", "parallel", "concurrency"}},
	{"limits.swarm-cost", SettingsModels, locales.Messages.SettingsLimitsSwarmCost, []string{"swarm", "budget", "cost", "money"}},
	{"limits.swarm-time", SettingsModels, locales.Messages.SettingsLimitsSwarmTime, []string{"swarm", "budget", "time", "minutes"}},
	{"auto-compact.enabled", SettingsModels, locales.Messages.SettingsAutoCompact, []string{"compact", "context window"}},
	{"auto-compact.threshold", SettingsModels, locales.Messages.SettingsAutoCompactThreshold, []string{"compact", "context", "percent"}},
	{"auto-compact.instructions", SettingsModels, locales.Messages.SettingsAutoCompactInstructions, []string{"compact", "summary"}},
	{"metadata.selection", SettingsModels, locales.Messages.MetadataSelection, []string{"metadata", "titles", "branch names", "commit messages"}},
	{"metadata.model", SettingsModels, locales.Messages.MetadataModel, []string{"metadata", "model"}},
	{"metadata.recaps", SettingsModels, locales.Messages.MetadataRecaps, []string{"recap", "summary", "idle"}},
	{"metadata.suggest-replies", SettingsModels, locales.Messages.MetadataSuggestReplies, []string{"suggestions", "quick replies", "next step", "composer"}},
	{"metadata.sort-topics", SettingsModels, locales.Messages.MetadataSortTopics, []string{"topic", "group", "category", "sidebar", "workspace"}},
	{"metadata.titles-follow", SettingsModels, locales.Messages.MetadataTitlesFollow, []string{"title", "name", "rename", "session"}},
	{"metadata.instructions", SettingsModels, locales.Messages.MetadataInstructions, []string{"metadata", "commit messages", "conventions"}},

	{"prompts.quick-replies", SettingsPrompts, locales.Messages.QuickReplies, []string{"quick replies", "phrases", "canned", "composer"}},

	{"skills.bundle", SettingsProfiles, locales.Messages.SkillsBundleTitle, []string{"skills", "install"}},
	{"skills.repository", SettingsProfiles, locales.Messages.SkillsRepoTitle, []string{"skills", "install", "github"}},
	{"rules", SettingsProfiles, locales.Messages.TaskRuleManage, []string{"rules", "memory", "instructions"}},

	{"session-tools.enabled", SettingsSessionTools, locales.Messages.SettingsKajiTools, []string{"mcp", "tools", "orchestration"}},
	{"session-tools.search", SettingsSessionTools, locales.Messages.SettingsToolSearch, []string{"mcp", "tool search", "context", "deferred", "tokens"}},
	{"session-tools.group-" + protocol.KajiToolGroupOrchestration, SettingsSessionTools, locales.Messages.SettingsToolGroupOrchestration, []string{"mcp", "subagents", "queues"}},
	{"session-tools.group-" + protocol.KajiToolGroupWorkspace, SettingsSessionTools, locales.Messages.SettingsToolGroupWorkspace, []string{"mcp", "scripts", "terminals"}},
	{"session-tools.group-" + protocol.KajiToolGroupSchedules, SettingsSessionTools, locales.Messages.SettingsToolGroupSchedules, []string{"mcp", "schedules"}},
	{"session-tools.group-" + protocol.KajiToolGroupPullRequests, SettingsSessionTools, locales.Messages.SettingsToolGroupPullRequests, []string{"mcp", "pull requests", "github"}},
	{"session-tools.group-" + protocol.KajiToolGroupBrowser, SettingsSessionTools, locales.Messages.SettingsToolGroupBrowser, []string{"mcp", "browser"}},
	{"session-tools.group-" + protocol.KajiToolGroupComputer, SettingsSessionTools, locales.Messages.SettingsToolGroupComputer, []string{"mcp", "computer use", "screenshot", "mouse"}},
	{"session-tools.group-" + protocol.KajiToolGroupVisuals, SettingsSessionTools, locales.Messages.SettingsToolGroupVisuals, []string{"mcp", "charts", "diagrams"}},
	{"session-tools.pictures", SettingsSessionTools, locales.Messages.SettingsPicturesService, []string{"mcp", "pictures", "images", "image generation", "openai"}},

	{"bots.enabled", SettingsBots, locales.Messages.BotsSettingsEnable, []string{"bots", "orca", "teammates"}},
	{"bots.primary", SettingsBots, locales.Messages.BotsSettingsPrimaryBot, []string{"bots", "primary", "main", "chief", "orchestrator"}},
	{"bots.permission", SettingsBots, locales.Messages.BotsSettingsDefaultPerm, []string{"bots", "permission", "autonomy"}},
	{"bots.look-around", SettingsBots, locales.Messages.BotsSettingsLookAround, []string{"bots", "look around", "suggestions"}},
	{"bots.memory-upkeep", SettingsBots, locales.Messages.BotsSettingsMemoryUpkeep, []string{"bots", "memory", "upkeep"}},

	{"studio.kind", SettingsStudio, locales.Messages.ShellOnboardCompanyType, []string{"company", "studio", "game", "software", "agency", "content"}},
	{"studio.floors", SettingsStudio, locales.Messages.ShellOnboardFloors, []string{"company", "size", "building", "storeys"}},
	{"studio.specialists", SettingsStudio, locales.Messages.ShellOnboardSpecialists, []string{"company", "desks", "hires", "headcount"}},
	{"studio.language", SettingsStudio, locales.Messages.ShellOnboardWorkLanguage, []string{"company", "language", "sessions", "write"}},
	{"studio.seats", SettingsStudio, locales.Messages.SettingsStudioSeats, []string{"team", "seats", "hiring", "commission"}},
	{"studio.turn-minutes", SettingsStudio, locales.Messages.SettingsStudioTurnMinutes, []string{"timeout", "turn", "minutes", "managed"}},
	{"studio.check-minutes", SettingsStudio, locales.Messages.StudioCheckMinutes, []string{"timeout", "check", "minutes"}},
	{"studio.repairs", SettingsStudio, locales.Messages.StudioRepairs, []string{"repairs", "rounds", "retry"}},
	{"studio.swarm-members", SettingsStudio, locales.Messages.SettingsStudioSwarmMembers, []string{"swarm", "members", "team"}},
	{"studio.swarm-parallel", SettingsStudio, locales.Messages.SettingsStudioSwarmParallel, []string{"swarm", "parallel", "turns"}},
	{"studio.practice-hour", SettingsStudio, locales.Messages.SettingsStudioPracticeHour, []string{"practice", "hour", "schedule"}},
	{"studio.leads", SettingsStudio, locales.Messages.SettingsStudioLeads, []string{"heads", "leads", "names", "cycle"}},

	{"worktrees.folder", SettingsWorktrees, locales.Messages.SettingsWorktreeFolder, []string{"worktree", "folder", "directory", "disk", "path", "location"}},
	{"worktrees.branch-prefix", SettingsWorktrees, locales.Messages.SettingsBranchPrefix, []string{"git", "branch", "prefix", "name"}},
	{"worktrees.base", SettingsWorktrees, locales.Messages.SettingsBaseBranch, []string{"git", "branch", "base", "default", "main", "develop"}},
	{"worktrees.push", SettingsWorktrees, locales.Messages.SettingsPushAfterCommit, []string{"git", "push", "commit", "remote"}},
	{"cleanup.merged", SettingsWorktrees, locales.Messages.SettingsCleanupMerged, []string{"cleanup", "worktree", "merged"}},
	{"cleanup.inactive-days", SettingsWorktrees, locales.Messages.SettingsCleanupInactive, []string{"cleanup", "worktree", "archive"}},
	{"cleanup.inactive-action", SettingsWorktrees, locales.Messages.SettingsCleanupInactiveAction, []string{"cleanup", "archive", "delete"}},
	{"cleanup.schedule-runs", SettingsWorktrees, locales.Messages.SettingsCleanupScheduleRuns, []string{"cleanup", "schedules"}},
	{"cleanup.arena-lanes", SettingsWorktrees, locales.Messages.SettingsCleanupArenaLanes, []string{"cleanup", "arena"}},
	{"cleanup.swarm-workers", SettingsWorktrees, locales.Messages.SettingsCleanupSwarmWorkers, []string{"cleanup", "swarm", "worktree"}},
	{"cleanup.keep-when", SettingsWorktrees, locales.Messages.SettingsCleanupKeepWhen, []string{"cleanup", "unpushed", "uncommitted"}},

	{"integrations.connected-accounts", SettingsIntegrations, locales.Messages.ProviderAuthSectionTitle, []string{"oauth", "login", "connect", "accounts", "cloudflare", "github", "google", "linear"}},
	{"integrations.github-issues", SettingsIntegrations, literalTitle("GitHub Issues"), []string{"github", "issues", "gh", "tasks", "oauth"}},
	{"integrations.linear", SettingsIntegrations, literalTitle("Linear"), []string{"linear", "issues", "tasks", "token", "oauth"}},
	{"integrations.jira", SettingsIntegrations, literalTitle("Jira"), []string{"jira", "atlassian", "issues", "tasks"}},
	{"integrations.cloudflare", SettingsIntegrations, literalTitle("Cloudflare"), []string{"cloudflare", "dns", "domains", "workers", "pages", "r2", "d1", "oauth"}},

	{"hosts.nodes", SettingsHosts, locales.Messages.NodesTitle, []string{"node", "daemon", "status", "health", "load", "uptime", "version", "workers", "roll back", "limits"}},
	{"hosts.add", SettingsHosts, locales.Messages.HostAdd, []string{"host", "ssh", "remote"}},
	{"hosts.pair", SettingsHosts, locales.Messages.HostPair, []string{"pair", "qr", "phone"}},
	{"hosts.addresses", SettingsHosts, locales.Messages.SettingsAddresses, []string{"address", "name", "port", "proxy", "pair", "tailscale"}},
	{"hosts.directory-sync", SettingsHosts, locales.Messages.DirSyncTitle, []string{"sync", "push", "pull"}},

	{"access.connect-mcp", SettingsAccess, locales.Messages.AccessMCPConnect, []string{"mcp", "claude code", "codex"}},
	{"access.create-invite", SettingsAccess, locales.Messages.AccessCreateInvite, []string{"invite", "share", "link"}},

	{"tunnels.cloudflared", SettingsTunnels, literalTitle("cloudflared"), []string{"cloudflare", "tunnel", "https", "public url"}},
	{"tunnels.tailscale", SettingsTunnels, literalTitle("tailscale"), []string{"funnel", "tunnel", "https", "public url"}},
	{"hub.add-host", SettingsTunnels, locales.Messages.HubAddHost, []string{"hub", "connected hosts", "daemon url", "probe", "latency"}},
	{"hub.directory-sync", SettingsTunnels, locales.Messages.DirSyncTitle, []string{"hub", "sync", "source", "target"}},
	{"push.register-device", SettingsTunnels, locales.Messages.PushTitle, []string{"push", "expo", "webhook", "token", "device"}},

	{"daemon.server-id", SettingsDaemon, locales.Messages.DaemonServerId, []string{"daemon", "id"}},
	{"daemon.version", SettingsDaemon, locales.Messages.DaemonVersionLabel, []string{"daemon", "version"}},
	{"daemon.host-machine", SettingsDaemon, locales.Messages.DaemonHostMachine, []string{"daemon", "hostname", "os"}},
	{"daemon.status", SettingsDaemon, locales.Messages.DaemonStatus, []string{"daemon", "restart", "stop", "pid"}},
	{"daemon.home", SettingsDaemon, locales.Messages.DaemonHome, []string{"daemon", "home", "folder", "directory", "KAJI_HOME", "sessions missing"}},
	{"daemon.cluster", SettingsDaemon, locales.Messages.ClusterUpdates, []string{"daemon", "update", "roll back", "version"}},
	{"daemon.cli", SettingsDaemon, locales.Messages.CliToolTitle, []string{"cli", "command line", "install"}},
	{"daemon.service", SettingsDaemon, locales.Messages.DaemonRunAsService, []string{"daemon", "launchd", "systemd", "login"}},
	{"daemon.keep-running", SettingsDaemon, locales.Messages.DaemonKeepRunning, []string{"daemon", "quit"}},
	{"daemon.manage-built-in", SettingsDaemon, locales.Messages.DaemonManageBuiltIn, []string{"daemon", "built-in"}},
	{"daemon.quit-guard", SettingsDaemon, locales.Messages.DaemonQuitGuard, []string{"quit", "confirm"}},
	{"daemon.keep-awake", SettingsDaemon, locales.Messages.DaemonKeepAwake, []string{"sleep", "caffeinate", "awake"}},
	{"daemon.running-work", SettingsDaemon, locales.Messages.DaemonRunningWork, []string{"daemon", "update", "busy"}},
	{"daemon.update-restarts", SettingsDaemon, locales.Messages.DaemonUpdateRestartsPerDay, []string{"daemon", "update", "restart"}},
	{"daemon.proxy", SettingsDaemon, locales.Messages.SettingsProxy, []string{"proxy", "network", "http", "https", "socks", "vpn", "firewall"}},
	{"daemon.certificates", SettingsDaemon, locales.Messages.SettingsCertificates, []string{"certificate", "ca", "tls", "ssl", "pem", "proxy", "network"}},
	{"daemon.agent-idle", SettingsDaemon, locales.Messages.SettingsAgentIdle, []string{"idle", "memory", "process", "claude code", "timeout"}},
	{"daemon.resource-warnings", SettingsDaemon, locales.Messages.SettingsHostPressure, []string{"memory", "disk", "cpu"}},
	{"daemon.placement", SettingsDaemon, locales.Messages.SettingsPlacementAccept, []string{"automatic", "load", "balance", "tasks"}},
	{"daemon.placement-sessions", SettingsDaemon, locales.Messages.SettingsPlacementSessions, []string{"limit", "cap", "concurrent"}},
	{"daemon.placement-cpu", SettingsDaemon, locales.Messages.SettingsPlacementCPU, []string{"limit", "cap", "load"}},
	{"daemon.placement-memory", SettingsDaemon, locales.Messages.SettingsPlacementMemory, []string{"limit", "cap", "ram"}},
	{"daemon.placement-disk", SettingsDaemon, locales.Messages.SettingsPlacementDisk, []string{"limit", "cap", "storage"}},
	{"daemon.placement-labels", SettingsDaemon, locales.Messages.SettingsPlacementLabels, []string{"label", "node", "selector", "automatic"}},
	{"daemon.placement-taints", SettingsDaemon, locales.Messages.SettingsPlacementTaints, []string{"taint", "toleration", "automatic"}},
	{"daemon.storage", SettingsDaemon, locales.Messages.DaemonStorage, []string{"disk", "database", "size", "space", "vacuum", "clean"}},
	{"daemon.data-file", SettingsDaemon, locales.Messages.DataFileTitle, []string{"export", "import", "backup", "move", "another computer", "transfer"}},
	{"daemon.logs", SettingsDaemon, locales.Messages.DaemonLogs, []string{"daemon", "logs"}},
	{"daemon.diagnostics", SettingsDaemon, locales.Messages.DiagnosticsTitle, []string{"diagnostics", "debug"}},

	{"plugins.install", SettingsPlugins, locales.Messages.SettingsPluginInstall, []string{"plugin", "npm", "git"}},
	{"plugins.directory", SettingsPlugins, locales.Messages.PluginsFind, []string{"plugin", "directory", "catalog", "store", "marketplace"}},
	{"plugins.enabled", SettingsPlugins, locales.Messages.PluginsGlobalTitle, []string{"plugin", "hooks"}},

	{"about.version", SettingsAbout, locales.Messages.SettingsVersion, []string{"version", "build"}},
	{"about.local-update", SettingsAbout, locales.Messages.LocalUpdate, []string{"upgrade", "rollback", "build", "source", "本地更新", "构建", "回退"}},
	{"about.whats-new", SettingsAbout, locales.Messages.ShellWhatsNew, []string{"changelog", "release notes"}},
	{"about.report", SettingsAbout, locales.Messages.ReportProblem, []string{"bug", "issue", "feedback", "github", "support"}},
	{"about.onboarding", SettingsAbout, func(m locales.Messages) string { return m.ShellOnboardWelcome(core.App().Name) }, []string{"onboarding", "tour"}},
	{"about.licenses", SettingsAbout, locales.Messages.SettingsLicenses, []string{"license", "open source", "notices"}},
}

// HostSettingID identifies a row in either the saved host list or the connected hub list.
func HostSettingID(section, host string) string {
	if host == "" {
		return section
	}
	return section + ".target-" + host
}

// HasSetting reports whether this device shows id, a section of SettingsSections or a setting of SettingsIndex (tracked).
func (s *AppState) HasSetting(id string) bool {
	if id == SettingsStudio || strings.HasPrefix(id, SettingsStudio+".") {
		// All of it is about the office in Kaji Studio and the work ordered there.
		return s.OffersStudio()
	}
	switch id {
	case "about.local-update":
		return s.LocalUpdate != nil
	case "integrations.cloudflare":
		return s.Cloudflare != nil
	case "general.crash-reports":
		return errtrack.Supported
	case "general.keep-conversations":
		return s.PhoneCopy.Supported()
	case "appearance.dock":
		return s.Scope.Env().Desktop() && s.Scope.Env().OS() == core.OSMacOS
	case "notifications.finished-every":
		return s.GathersFinished()
	case "notifications.in-background":
		return s.Refresh.Supported()
	case "notifications.live-activity", "notifications.live-approvals":
		return s.Live != nil && s.Live.Supported
	}
	return true
}

// SettingByID resolves static settings and machine rows populated after connecting.
func SettingByID(id string) (SettingEntry, bool) {
	for _, e := range SettingsIndex {
		if e.ID == id {
			return e, true
		}
	}
	for _, section := range []string{SettingsHosts, SettingsTunnels} {
		if host, ok := strings.CutPrefix(id, section+".target-"); ok && host != "" {
			title := locales.Messages.SettingsHosts
			if section == SettingsTunnels {
				title = locales.Messages.SettingsTunnelsHub
			}
			return SettingEntry{id, section, title, nil}, true
		}
	}
	return SettingEntry{}, false
}

// ResolveSetting maps what OpenSetting takes to the section that shows it and the setting row to bring into view there ("" for none): a section id is that section, a setting id its section and row, and anything else General.
func ResolveSetting(id string) (section, setting string) {
	if IsSettingsSection(id) {
		return id, ""
	}
	if e, ok := SettingByID(id); ok {
		return e.Section, e.ID
	}
	return SettingsGeneral, ""
}

// settingHighlightTime is how long OpenSetting highlights the setting it brings into view.
const settingHighlightTime = time.Second

// OpenSetting shows Settings at id: a section of SettingsSections, including the ids earlier versions had, or a setting of SettingsIndex, which it scrolls into view in its section and highlights for a moment. An empty id opens Settings at the section it showed last.
func (s *AppState) OpenSetting(id string) {
	// The compact layout opens the page once, not each place on the way to it.
	s.Scope.Batch(func() {
		if id != "" {
			section, setting := ResolveSetting(id)
			if !core.Untracked(s.Scope, func() bool { return s.HasSetting(section) }) {
				section, setting = SettingsGeneral, ""
			}
			s.SettingsSection.Set(section)
			s.highlightSetting(setting)
			if s.Shell != nil {
				s.Shell.DetailOpen.Set(true)
			}
		}
		s.ActiveNav.Set(NavSettings)
	})
}

// Keep the target pending while the host loads its rows. Selecting the same visible row restarts the timer.
func (s *AppState) highlightSetting(id string) {
	visible := s.stopSettingHighlight != nil && s.SettingsHighlight.GetUntracked() == id
	if s.stopSettingHighlight != nil {
		s.stopSettingHighlight()
		s.stopSettingHighlight = nil
	}
	s.SettingsHighlight.Set(id)
	if visible {
		s.SettingVisible(id)
	}
}

// SettingVisible starts the highlight interval after layout. A stale measurement cannot expire a newer destination.
func (s *AppState) SettingVisible(id string) {
	if id == "" || s.SettingsHighlight.GetUntracked() != id || s.stopSettingHighlight != nil {
		return
	}
	// Armed in the app's scope: the row that calls this goes when the user leaves Settings, and the highlight has to end all the same.
	s.Scope.Run(func() {
		s.stopSettingHighlight = s.Scope.AfterFunc(settingHighlightTime, func() {
			if s.SettingsHighlight.GetUntracked() == id {
				s.stopSettingHighlight = nil
				s.SettingsHighlight.Set("")
			}
		})
	})
}

// OpenHostSettings reveals the offline machine without switching the current connection or composer.
func (s *AppState) OpenHostSettings(host string) {
	section := SettingsHosts
	if remote, ok := s.RemoteSessions.GetUntracked()[host]; ok && remote.Hub {
		section = SettingsTunnels
	}
	s.OpenSetting(HostSettingID(section, host))
}
