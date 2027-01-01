// Package state is what the clients know and do, without a user interface: AppState holds the connection to the active daemon and to the other hosts, what they report as signals, and the actions of the user. The packages below apps/internal/ui show it. It knows no client; what a client states about itself is a Client.
package state

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"math/rand/v2"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/nsgo-dev/nsgo-terminal/pkg/workspace"
	"github.com/nsgo-dev/nsgo/audio"
	"github.com/nsgo-dev/nsgo/audio/voice"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/i18n"
	"github.com/nsgo-dev/nsgo/microphone"
	"github.com/nsgo-dev/nsgo/mobile"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/nsgo-dev/nsgo/updater/updatekey"
	"github.com/yldm-ai/kaji/apps/internal/content/office"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/system/demohost"
	"github.com/yldm-ai/kaji/apps/internal/system/errtrack"
	"github.com/yldm-ai/kaji/apps/internal/system/localdaemon"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/relay"
	"github.com/yldm-ai/kaji/packages/relay/anytls"
	"github.com/yldm-ai/kaji/packages/relay/tailnet"
)

// NavSection identifies the active top-level screen.
type NavSection string

const (
	// NavHome is the default landing: the dispatch bar over the triage list of what needs the user.
	NavHome      NavSection = "home"
	NavWorkspace NavSection = "workspace"
	NavFleet     NavSection = "fleet"
	NavStudio    NavSection = "studio"
	// NavBots is the former Bots screen, kept as an alias that reads as NavHome (Canonical).
	NavBots NavSection = "bots"
	// NavBotHub shows the Orca Bots workspace or Bot Group screen.
	NavBotHub   NavSection = "bot_hub"
	NavProjects NavSection = "projects"
	// NavPulls lists the open change requests of every project (PullsState). Only Kaji Desktop has it.
	NavPulls NavSection = "pull_requests"
	// NavTasks is the task board of the fleet (TaskBoardState). Phones have it as a page of their own.
	NavTasks NavSection = "tasks"
	// NavAutomations holds the schedules and the workflows, on the tab AutomationsTab names.
	NavAutomations NavSection = "automations"
	// NavSessions, NavSchedules, NavWorkflows, NavUsage and NavPlugins are former destinations, kept as aliases a saved destination is read through (MigrateActiveNav).
	NavSessions  NavSection = "sessions"
	NavSchedules NavSection = "schedules"
	NavWorkflows NavSection = "workflows"
	NavUsage     NavSection = "usage"
	NavPlugins   NavSection = "plugins"
	NavSettings  NavSection = "settings"
)

// PaneKind identifies the type of content inside a workspace tab/pane.
type PaneKind string

const (
	PaneChat     PaneKind = "chat"
	PaneTerminal PaneKind = "terminal"
	PaneEditor   PaneKind = "editor"
	PaneDiff     PaneKind = "diff"
	PaneGit      PaneKind = "git"
	PaneBrowser  PaneKind = "browser"
	PaneScripts  PaneKind = "scripts"
	PaneDesign   PaneKind = "design"
	// PaneRepository shows the whole repository: history, line staging, blame, conflicts, interactive rebase and bisect. Only desktop windows have it (RepositoryPaneAvailable).
	PaneRepository PaneKind = "repository"
	// PaneDeploy plans and makes deploys of the workspace and shows what runs (DeployPaneAvailable, see deploy.go).
	PaneDeploy PaneKind = "deploy"
	// PaneCanvas shows the picture a swarm paints, live (see canvas.go).
	PaneCanvas PaneKind = "canvas"
	// PaneSideChat shows the side chat SideChatID names, only ever as the split pane (a sheet on compact windows).
	PaneSideChat PaneKind = "side_chat"
	// PaneSessionChat shows the session SplitSessionID names with its own composer, only ever as the split pane (see session_split.go).
	PaneSessionChat PaneKind = "session_chat"
)

// HostEntry describes a configured local or remote Kaji/Paseo daemon host.
type HostEntry struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	URL           string `json:"url"`
	Token         string `json:"-"`
	HasCredential bool   `json:"hasCredential,omitempty"`
	Color         string `json:"color,omitempty"`
	IsLocal       bool   `json:"isLocal,omitempty"`
	PubKey        string `json:"pubKey,omitempty"`
	// Addresses are where the daemon with PubKey said it can be reached, separated by spaces (host_roads.go).
	Addresses string `json:"addresses,omitempty"`
	// SSH transport (Transport == HostTransportSSH): the daemon on SSHTarget is reached with `ssh -W` through a loopback proxy.
	Transport  string `json:"transport,omitempty"`
	SSHTarget  string `json:"sshTarget,omitempty"`
	SSHPort    int    `json:"sshPort,omitempty"`
	DaemonPort int    `json:"daemonPort,omitempty"`
	// TunnelPassword is the password of the AnyTLS server (Transport == HostTransportAnyTLS). The keychain keeps it like Token; URL is the anytls:// URI without it.
	TunnelPassword string `json:"-"`
	// Via is the saved host whose daemon passes the app on to this one (Transport == protocol.SessionTransportVia), which it knows by ServerID. Such a host has no address of its own and is never saved.
	Via      string `json:"via,omitempty"`
	ServerID string `json:"serverId,omitempty"`
	// Answered is the serverId of the daemon that answered here last. It says which computer a saved host is while that is away; ServerID is how a host is dialed, and Answered is not.
	Answered string `json:"answered,omitempty"`
}

// OpenFileTab tracks one open file inside the multi-tab code editor.
type OpenFileTab struct {
	Path     string
	Size     int64
	Language string
	Content  string
	Original string
	// On-disk observation: the revision the buffer was loaded from or last saved as, the daemon subscription pushing changes, and whether the file has since changed or vanished on disk.
	Revision       string
	Kind           string // text | image | binary
	Binary         bool
	Whole          bool   // a text over the editor's limit shows because the user asked for it: Content is all of it, to read only
	Data           []byte // image and Office tabs: the file's bytes, nil until they are loaded
	DataError      string // why Data could not be loaded
	SubscriptionID string
	DiskState      string // "" | DiskChanged | DiskDeleted
	DiskRevision   string // revision found on disk while DiskState is DiskChanged
	// OfflineAt is when the copy the tab shows was fetched, set while the host is unreachable and the tab shows the viewed-file cache's copy.
	OfflineAt time.Time
}

func (t OpenFileTab) Dirty() bool { return t.Content != t.Original }

// LargeText reports whether the file is a text over the size the daemon hands out for editing, which it sends without its content.
func (t OpenFileTab) LargeText() bool { return t.Binary && t.Kind == protocol.FileKindText }

// Office reports whether the tab shows an Office document. Its Content is then not the file's text but the edits made since Data was loaded (office.Edits), so that unsaved changes, Revert and conflicts work as they do for text.
func (t OpenFileTab) Office() bool { return t.Binary && office.KindOf(t.Path) != "" }

// Client is what an app states about itself to the state it shares with the others. The zero value is Kaji Desktop.
type Client struct {
	// Name tells the clients apart that share this computer's daemon (localdaemon.LaunchOptions.Client).
	Name string
	// OwnReleases is set for an app with releases apart from Kaji Desktop's, whose local builds it does not offer.
	OwnReleases bool
	// QuickTaskKey is the default before the user assigns or disables the system shortcut.
	QuickTaskKey string
}

// BootOptions configures how AppState initializes (used by both production main and nsgotest).
type BootOptions struct {
	BackendKey        updatekey.PublicKey
	StudioKey         updatekey.PublicKey // signs the releases of Kaji Studio
	LaunchStudio      bool                // Enter the office directly, including practice builds.
	Client            Client              // the app that this is, Kaji Desktop unless it says otherwise
	LocalRevision     string
	AppUpdates        AppUpdater // installs updates of the app by itself and brings it back when one fails; nil leaves them for the next quit
	LaunchSession     *SessionDeepLink
	FurtherWindow     bool   // another window of the app is open, which keeps the browser tabs that come back after a restart
	DaemonURL         string // if set, connects directly without spawning an embedded daemon
	AutoStartLocal    bool   // if true on desktop and DaemonURL=="", starts an embedded daemon
	LocalHomeDir      string
	LocalListenAddr   string
	SeedDemo          bool
	InitialAppearance string        // optional override: "light" | "dark"
	SafeStart         bool          // a phone connects to no computer by itself and leaves what it keeps on the device alone, after starts that broke (StartGuard)
	SkipFirstRun      bool          // never open onboarding or the what's-new sheet (tests and secondary windows)
	Tailnet           *tailnet.Node // a secondary window shares the first window's node: two nodes cannot run on one saved identity
	CacheViewedFiles  bool          // keep viewed files for offline reading on a desktop build too; phones always do
	ConversationsDir  string        // where a desktop build keeps the lists and the last messages of each computer too, "" for nowhere (PhoneCopyState)
	// MainWindow is the window that updates the app, for a further one.
	MainWindow *AppState
	// OpenCallSound stands in for the microphone and the speakers of voice calls, for tests on a platform, where nsgotest opens the real ones.
	OpenCallSound func(voice.Config) (CallSound, error)
	Host          *HostEntry // the host to connect to first, when that is not this computer: a secondary window opens on the first window's
}

// AppState is the central reactive state graph for the entire Kaji NSGo app.
type AppState struct {
	StudioScheduleDraft *protocol.Schedule
	StudioScheduleHost  string
	LocalUpdate         *LocalUpdate
	Scope               *core.Scope
	Toasts              *ui.Toaster
	opts                BootOptions
	workbench           bool // Workbench
	closedSessionTabs   *core.Signal[map[sessionTabKey]bool]
	sessionTabs         *core.Signal[[]string] // SetSessionTabs
	tabCloses           *core.Memo[bool]       // CanCloseShown, without a split
	Tailnet             *tailnet.Node
	entries             fleetEntriesState
	resumeTailnet       func()                  // starts the Tailscale node the user signed in, once
	lastHost            *core.Persisted[string] // the paired computer a phone connects to when it starts

	// Lifecycle controls the local daemon process, its logs and the CLI install.
	Lifecycle *DaemonLifecycle

	// AppUpdate is the update of the app itself.
	AppUpdate *AppUpdateState

	// Preferences (persisted via NSGo Storage)
	DockIcon *core.Persisted[string]
	// PetPref shows the desktop pet, PetCharacter is who it is, and PetPlace where the user dragged it on the screen; PetHidden puts it away until the app starts again or the setting is turned on.
	PetPref        *core.Persisted[bool]
	PetCharacter   *core.Persisted[string]
	PetPlace       *core.Persisted[PetPlace]
	PetHidden      *core.Signal[bool]
	AppearancePref *core.Persisted[string] // "system" | "light" | "dark"
	PluginTheme    *core.Persisted[string] // "" | "<pluginId>/<themeId>"
	LanguagePref   *core.Persisted[string] // "" (the system's) | "en" | "zh-Hans" | "ja"
	// TranslateReplies translates the reply that ends a turn of an open conversation without a press.
	TranslateReplies *core.Persisted[bool]
	// TranslateInto is the language of translations as a BCP 47 tag, "" for that of the app, and TranslateBoth shows the original with them.
	TranslateInto *core.Persisted[string]
	TranslateBoth *core.Persisted[bool]
	// InterfaceSize is the text size of the interface in points, DefaultInterfaceSize for texts as they are written, and CodeSize that of the file editor, terminals and a computer's diffs, whatever the interface size (CodeFontSize).
	InterfaceSize *core.Persisted[int]
	CodeSize      *core.Persisted[int]
	// CodeFont is the name of the font code is shown in, "" for the system's monospaced one; CodeFamily is what a style takes.
	CodeFont *core.Persisted[string]
	// BrowserSearch is the address of the service that words typed into the browser's address bar go to, "" for none (BrowserAddress).
	BrowserSearch *core.Persisted[string]
	// InterfaceFont is the name of the font of the interface, "" for the system's (InterfaceFamily).
	InterfaceFont *core.Persisted[string]
	// TerminalLook is how terminals look on this device.
	TerminalLook *core.Persisted[TerminalLook]
	// ShowWorkspaceTabs shows the row of open workspace tabs under the workspace header; the sidebar and the workspace tab keys reach them without it.
	ShowWorkspaceTabs *core.Persisted[bool]
	EnterToSend       *core.Persisted[bool]
	// HideDock keeps Kaji out of the Dock and the app switcher of a Mac, where its icon in the menu bar then leads to it.
	HideDock *core.Persisted[bool]
	// StartHidden has a start at login open no window.
	StartHidden     *core.Persisted[bool]
	RemoteHostsPref *core.Persisted[string] // JSON-encoded remote HostEntry slice
	// UsagePinsPref holds the windows pinned to the sidebar usage summary; nil means the default summary windows (see usage.go).
	UsagePinsPref *core.Persisted[[]UsagePin]

	// Shell & Navigation
	ActiveNav *core.Signal[NavSection]
	// navBeforeSettings is the destination shown before Settings opened (LeaveSettings).
	navBeforeSettings NavSection
	// NavPref remembers the last destination for the next launch (LandingNav).
	NavPref *core.Persisted[string]
	// AutomationsTab is the Automations tab that shows (AutomationsSchedules, AutomationsWorkflows, AutomationsResults), ProjectsTab the Projects one (ProjectsTabList, ProjectsTabCleanup, ProjectsTabArchived).
	AutomationsTab   *core.Signal[string]
	ProjectsTab      *core.Signal[string]
	SidebarOpen      *core.Signal[bool]
	ExplorerOpen     *core.Signal[bool]
	ExplorerTab      *core.Signal[string] // "files" | "ports"
	SidebarFilter    *core.Signal[string]
	SelectedLabelID  *core.Signal[string]
	ShowArchived     *core.Signal[bool]
	CommandOpen      *core.Signal[bool]
	NewWorkspaceOpen *core.Signal[bool]

	// closedFolderNotices are the folders whose notice the user closed, by session.
	closedFolderNotices *core.Signal[map[string]string]
	// WorkspaceCreation is the New Workspace dialog's keyed creation in flight, nil when idle.
	WorkspaceCreation *core.Signal[*protocol.CreationSnapshot]

	AddHostOpen      *core.Signal[bool]
	ScanOnOpen       bool
	PairDialogOpen   *core.Signal[bool]
	NewScheduleOpen  *core.Signal[bool]
	ArchiveConfirmWS *core.Signal[*protocol.Workspace]
	// SignInLink is the pressed link the user is asked about before it opens; nil closes the question (OpenSignIn).
	SignInLink      *core.Signal[*SignInLink]
	SettingsSection *core.Signal[string]
	// SettingsHighlight is the setting (SettingsIndex) OpenSetting brought into view, highlighted for a moment; "" for none.
	SettingsHighlight *core.Signal[string]
	// stopSettingHighlight stops the timer that ends the highlight.
	stopSettingHighlight func() bool
	SelectedProjID       *core.Signal[string]

	// SSHSetup drives installing and starting kaji on SSH hosts (add-host step and the per-host setup dialog).
	SSHSetup *SSHSetupState

	// MCPClientDialogOpen shows the dialog that signs in an outside agent (Claude Code, Codex, other MCP clients).
	MCPClientDialogOpen *core.Signal[bool]

	// Host & Connection
	Hosts        *core.Signal[[]HostEntry]
	ActiveHostID *core.Signal[string]
	ConnStatus   *core.Signal[string]    // "connected" | "connecting" | "disconnected" | "error"
	LostAt       *core.Signal[time.Time] // when the connection dropped, zero while it holds (watchLost)
	regaining    *core.Signal[bool]      // a drop or a start is recent enough to say nothing about the host (regain)
	silent       *core.Signal[bool]      // a drop around background/resume keeps showing as connected during silentGrace
	// days counts the midnights since the app started.
	days      *core.Signal[int]
	ConnGen   *core.Signal[uint64] // monotonic counter incremented on every successful connect
	ConnError *core.Signal[string]
	ConnLog   *ConnLog
	// RefusedHostID is the computer that answered the last dial and did not take the credential, which pairing it again replaces.
	RefusedHostID *core.Signal[string]
	dialed        *core.Signal[HostEntry] // DialedHost
	pairedByLink  string                  // the computer of a pairing link that was opened, until it answers (OpenPairingLink)
	ConnHelp      *core.Signal[string]    // what the user has to do before the host can answer, or "" while waiting or reconnecting is enough
	ServerInfo    *core.Signal[protocol.ServerInfoPayload]
	DaemonConfig  *core.Signal[protocol.DaemonConfig]
	PairingOffer  *core.Signal[*protocol.PairingOffer]
	PairingLink   *core.Signal[string]

	// Core Domain Data (synced from active daemon)
	Projects *core.Signal[[]protocol.Project]
	// projectIcons caches the active host's project icons (ProjectIcon).
	projectIcons     projectIcons
	Workspaces       *core.Signal[[]protocol.Workspace]
	Labels           *core.Signal[[]protocol.WorkspaceLabel]
	Sessions         *core.Signal[[]protocol.SessionSnapshot]
	Providers        *core.Signal[[]protocol.ProviderSnapshotEntry]
	Commands         *core.Signal[[]protocol.SlashCommand]
	commandsOf       commandSource // what Commands were last asked for
	Schedules        *core.Signal[[]protocol.Schedule]
	Plugins          *core.Signal[[]protocol.PluginManifest]
	ProviderSessions *core.Signal[[]protocol.ProviderSessionSummary]

	// Swarms are the swarms at work on the active host, oldest first (swarms.go). swarmsReading and swarmsStale keep to one read at a time.
	Swarms                     *core.Signal[[]protocol.SwarmInfo]
	swarmsReading, swarmsStale bool

	// workspaceWrites and sessionWrites number the local workspace and session writes for RefreshAll (workspace_writes.go).
	workspaceWrites writeLog
	sessionWrites   writeLog
	// projectWrites, labelWrites and scheduleWrites do the same for these lists. refreshes counts the refreshes.
	projectWrites, labelWrites, scheduleWrites writeLog
	refreshes                                  uint64
	// labelEdits are the labels being assigned to workspaces, by workspace. UI goroutine only.
	labelEdits map[string][]string
	// lastConversations are what LastConversation tells, and readingConversations the workspaces whose answer is on its way.
	lastConversations    *core.Signal[map[lastConversationKey]*protocol.SessionSnapshot]
	readingConversations map[lastConversationKey]bool
	// sessionLists counts the session lists RefreshAll has read.
	sessionLists int
	// pluginPushes counts the plugin lists the daemon pushed; a RefreshAll list read before the latest push is older than it and dropped.
	pluginPushes int
	// hubHostPushes counts the lists of connected hosts the daemon pushed, for refreshTunnelsAndHub.
	hubHostPushes int
	// hubRefreshes counts the calls of refreshTunnelsAndHub, and hubRefreshed is the latest of them whose lists were applied.
	hubRefreshes, hubRefreshed uint64
	// hubHostsRefreshes counts dedicated refreshHubHosts calls, and hubHostsRefreshed is the latest applied.
	hubHostsRefreshes, hubHostsRefreshed uint64
	// entryLinks are the computers that the one the active host is reached through is linked to, nil while the app is connected directly (linkedHosts).
	entryLinks *core.Signal[[]protocol.ConnectedHost]
	// carried are the computers of the fleet that the app knew when it went on to another one of it, until that one has listed its own (fleetHosts).
	carried *core.Signal[[]linkedHost]
	// enteredOnline is whether the active computer was known to be online when the app went on to it. It is set with carried (UI goroutine).
	enteredOnline bool
	// entryLinkPushes counts the lists that computer pushed, as hubHostPushes does for the active one.
	entryLinkPushes int

	providerPushes int

	// Active Workspace State
	SelectedWorkspaceID *core.Signal[string]
	SelectedSessionID   *core.Signal[string]
	ActivePane          *core.Signal[PaneKind]
	SplitPane           *core.Signal[PaneKind] // "" when single pane, else right split pane
	SideChatID          *core.Signal[string]   // the side chat PaneSideChat shows
	SplitSessionID      *core.Signal[string]   // the session PaneSessionChat shows beside the selected one
	SplitRatio          *core.Signal[float64]  // the split pane's share of the pane row, 0 for the default even split
	// OpenToolPanes are the selected workspace’s closable document tabs in opening order.
	OpenToolPanes *core.Signal[[]PaneKind]
	// TaskDrawer is the issue tracker whose open issues the PR pane lists (TaskSource*), "" while the drawer is closed.
	TaskDrawer *core.Signal[string]
	// FocusedChatPane is the chat whose composer last held the keyboard: ChatPaneMain, ChatPaneSplit or ChatPaneSide.
	FocusedChatPane *core.Signal[string]
	// SplitDraft and SplitAttachments are the split composer's draft, stored per session as the main composer's (see ChatUXState).
	SplitDraft       *core.Signal[string]
	SplitAttachments *core.Signal[[]protocol.SessionAttachment]
	// SinglePane disables split views, persistent side panels and desktop navigation history.
	SinglePane *core.Signal[bool]
	// recentSessions are the sessions shown in the main view, most recent first, for the split toggle.
	recentSessions     []string
	lastSelected       string
	ComposerDraft      *core.Signal[string]
	ComposerProvider   *core.Signal[string]
	ComposerModel      *core.Signal[string]
	ComposerMode       *core.Signal[string]
	ComposerThinking   *core.Signal[string]
	ComposerOptions    *core.Signal[map[string]any] // provider option controls (Claude Fast, Codex Speed/Plan, ...)
	PendingAttachments *core.Signal[[]protocol.SessionAttachment]
	VoiceRecording     *core.Signal[bool]
	// draftChosen is set once the user has picked something for the new session's draft, which news from the host then leave alone (followStartAgent).
	draftChosen bool
	// modeChosen is set only when the user explicitly selects a mode for the new session's draft, preventing a stale or uninitialized "default" mode from leaking into preferences or new sessions.
	modeChosen bool
	// draftSettled is set once the new session's draft was set up with all that the host says about the agent it starts with (setUpDraft).
	draftSettled bool
	// draftNames is what named the agent of the new session's draft when it was set up, nil when that agent was not ready then (draftAgentAway).
	draftNames *startNames
	// Chat holds per-session composer drafts, create-session preferences and chat display settings.
	Chat         *ChatUXState
	designs      map[designKey]*DesignDraft
	fileWatches  map[string]func(protocol.FileVersion) // by subscription
	Instructions *core.Persisted[InstructionBook]
	HostRules    *core.Signal[HostRules]
	ruleSync     ruleSync
	Deliveries   *core.Persisted[map[string]DesignDelivery]
	// Outbox holds messages written while their host is disconnected (outbox.go).
	Outbox *OutboxState
	// Shares holds what other apps shared into Kaji until the share sheet sends or discards it (share_in.go).
	Shares *ShareInState
	// ViewedFiles keeps files opened on a phone for reading while the host is unreachable (file_cache.go).
	ViewedFiles *FileCacheState
	// PhoneCopy keeps the lists and the last messages of each computer on a phone for the time it is unreachable (phone_copy.go).
	PhoneCopy *PhoneCopyState

	// ComputerUI is the interface that the phone takes from its computer.
	ComputerUI *ComputerUIState
	// GitRecovery hands failed commits, rejected pushes and conflicts to a session (see git_recovery.go).
	GitRecovery *GitRecoveryState
	// Ship holds the Ship primary action's runs and the dialogs it opens (see ship.go and ship_run.go).
	Ship *ShipState
	// GitHistory pages through GitCommits.
	GitHistory *GitHistoryState

	// Workspace Explorer / Editor / Diff / Git / Browser / Scripts / Terminals
	WorkspaceFiles   *core.Signal[[]protocol.FileEntry]
	OpenFiles        *core.Signal[[]OpenFileTab]
	OpenFilePath     *core.Signal[string]
	OpenFileLang     *core.Signal[string]
	OpenFileContent  *core.Signal[string]
	OpenFileOriginal *core.Signal[string]
	FileViewerPrefs  *core.Persisted[map[string]string] // file extension -> FileViewerPreview | FileViewerSource
	// FolderRepositories are the git repositories below the open workspace while its folder is none itself.
	FolderRepositories *core.Signal[protocol.FolderRepositories]
	// StartingRepository is the folder that StartRepository works on, "" when none.
	StartingRepository *core.Signal[string]
	// chosenRepositories maps a workspace ID to the repository the app works with in its folder (see folder_repositories.go).
	chosenRepositories *core.Persisted[map[string]chosenRepository]
	// repositoriesAt is when that list was last read, repositoriesDue whether a read waits for its pause to pass, and repositoriesRead numbers the reads, of which only the last shows.
	repositoriesAt   time.Time
	repositoriesDue  bool
	repositoriesRead int
	// MergeMethod is the change request merge method Ship's Merge last used: protocol.MergeMethodSquash, MergeMethodMerge or MergeMethodRebase.
	MergeMethod    *core.Persisted[string]
	RevealFilePath *core.Signal[string] // explorer reveal request, cleared once handled
	// FavoriteModelKeys are the ModelKeys of the models the user marked, in that order.
	FavoriteModelKeys *core.Persisted[[]string]
	// FileCopies is what is on its way from this device into workspaces, or did not get there (see file_copies.go). stopFileCopy ends the ones on their way, and fileCopyTurn lets one at a time through.
	FileCopies   *core.Signal[[]FileCopy]
	nextFileCopy uint64
	stopFileCopy map[uint64]context.CancelFunc
	fileCopyTurn semaphore

	CheckoutStatus    *core.Signal[*protocol.CheckoutStatus]
	DiffMode          *core.Signal[protocol.CheckoutDiffMode]
	DiffUnified       *core.Signal[bool]
	DiffFiles         *core.Signal[[]protocol.CheckoutDiffFile]
	SelectedDiffPath  *core.Signal[string]
	GitCommits        *core.Signal[[]protocol.GitCommit]
	GitBranches       *core.Signal[[]string]
	BrowserURL        *core.Signal[string]
	BrowserMobileMode *core.Signal[bool]
	WorkspaceScripts  *core.Signal[[]protocol.ScriptStatus]
	// ScriptRuns are WorkspaceScripts without their output.
	ScriptRuns *core.Memo[[]protocol.ScriptStatus]
	// runningScripts are the scripts that run in every workspace of the active host, without their output.
	runningScripts  *core.Signal[[]protocol.ScriptStatus]
	runningRevision uint64
	// ScriptsError says what is wrong with the selected workspace's kaji.yaml, "" when nothing is.
	ScriptsError         *core.Signal[string]
	Terminals            *core.Signal[[]protocol.TerminalInfo]
	waitingTerminals     *core.Signal[[]protocol.TerminalInfo] // of every workspace of the active host (waiting_terminals.go)
	terminalRevision     uint64
	waitingTerminalReads waitingTerminalReads

	scriptRevision   uint64
	ActiveTerminalID *core.Signal[string]
	// TerminalDesk shows the selected workspace's terminals on the desktop, nil until they are to be shown and the daemon answered. TerminalTab is its active tab and TerminalLayout how it arranges the panes.
	TerminalDesk *core.Signal[*TerminalDesk]
	// TerminalClose asks to confirm closing a terminal that still runs something, nil when nothing is asked.
	TerminalClose  *core.Signal[*TerminalCloseRequest]
	TerminalTab    *core.Signal[string]
	TerminalLayout *core.Signal[*workspace.Layout]
	deskWanted     *core.Signal[string]
	// FocusedTerminalID is the terminal whose view has the keyboard focus, "" while none has; the global keys leave a focused terminal the keys it takes (shortcuts.Bindings).
	FocusedTerminalID *core.Signal[string]
	// ScheduleRuns is the history that a schedule shows, and ScheduleRunsOf that schedule, "" while none was read.
	ScheduleRuns   *core.Signal[[]protocol.ScheduleRun]
	ScheduleRunsOf *core.Signal[string]
	// ScheduleResults has what came of the runs of all schedules.
	ScheduleResults *ScheduleResultsState
	// ScheduleRuntime is the active host's live schedule run state (see schedule_runtime.go).
	ScheduleRuntime *core.Signal[protocol.ScheduleRuntimeSnapshot]

	// DiffIgnoreWhitespace hides whitespace-only changes in the diff pane (git diff -w).
	DiffIgnoreWhitespace *core.Signal[bool]
	// DiffReview holds the diff pane's turn scope, collapsed and viewed files, and the Hide tests toggle.
	DiffReview *DiffReviewState
	// Kept holds the texts being written in the Git and Review panes.
	Kept *KeptTexts
	// ReviewNotes holds each workspace's diff review notes as the daemon keeps them.
	ReviewNotes *ReviewNotesState
	// SharedPages holds the visuals the active host shares as public pages.
	SharedPages *SharedPagesState
	// Documents remembers the page each document was left at.
	Documents *DocumentPlaces
	// Boards holds the Kanban boards that dispatch cards to their own workspaces and sessions.
	Boards *BoardsState
	// canvasView is the canvas on show, nil without one.
	canvasView    *CanvasView
	canvasWatches canvasWatches
	// Bots holds the Orca Bots workspace, groups, templates, items, memory, and connectors state.
	Bots *BotsState
	// StudioCompany holds the connected host's Studio company profile.
	StudioCompany *StudioCompanyState
	// Reviews holds the review session runs of the workspaces opened.
	Reviews *ReviewsState
	// Pulls holds the Pull Requests page.
	Pulls *PullsState
	// TaskBoard is the task board of the active host.
	TaskBoard *TaskBoardState
	// Prompts holds the saved prompts the selected workspace can use, their field form and the prompt editor.
	Prompts *PromptsState
	// Improver has a draft written anew by the metadata model (see prompt_improve.go).
	Improver *PromptImprover

	// Extended Phase A-D State
	Profiles *core.Signal[[]protocol.SessionProfile]
	// SelectedProfileID is the session profile the next session started from the composer gets, on the active host; "" for none.
	SelectedProfileID *core.Signal[string]
	// Skills are those of the active host and of the project in skillsCwd, the directory they were last asked for.
	Skills    *core.Signal[[]protocol.AgentSkill]
	skillsCwd string
	// Subagents are those a message to the composer's provider can call in the selected workspace, and subagentsOf says which provider and directory they were read for.
	Subagents      *core.Signal[[]protocol.SubagentDefinition]
	subagentsOf    protocol.SubagentDefinitionsRequest
	UsageSnapshots *core.Signal[[]protocol.UsageSnapshot]
	// usageAsked numbers RefreshUsage's requests and usageShown is the newest whose answer UsageSnapshots holds, so an older answer landing late does not replace a newer one; usageInFlight counts the requests not answered yet. usageReadAt is when the shown reading was asked for; a snapshot's own FetchedAt also moves when a running session reports a window.
	usageAsked, usageInFlight atomic.Int64
	usageShown                int64
	usageReadAt               time.Time
	Workflows                 *core.Signal[[]protocol.WorkflowSpec]
	WorkflowRuns              *core.Signal[[]protocol.WorkflowRun]
	Tunnels                   *core.Signal[[]protocol.TunnelStatus]
	HubHosts                  *core.Signal[[]protocol.ConnectedHost]
	PushDevices               *core.Signal[[]protocol.PushDevice]
	SpeechStatus              *core.Signal[protocol.SpeechStatus]
	VoiceModeEnabled          *core.Signal[bool]
	DictationEngine           *core.Persisted[string]
	VoiceLiveTranscript       *core.Signal[string]
	unsent                    *core.Signal[map[string]Unsent] // messages the daemon did not take, by the field they go back to (see ReturnUnsent)
	ChatSearchOpen            *core.Signal[bool]
	ChatSearchQuery           *core.Signal[string]
	chatSearch                int // counts the searches, so that late answers to an older one are dropped
	ChatSearchResults         *core.Signal[[]ChatMatch]
	PaneFindOpen              *core.Signal[bool]
	PaneFindQuery             *core.Signal[string]
	EditorReveal              *core.Signal[EditorReveal]
	sourceViews               *core.Signal[map[string]bool] // open files showing their source for a place in them, whatever their kind usually opens as
	OpenWorkspaceTabs         *core.Signal[[]string]
	LabelManagerOpen          *core.Signal[bool]
	ActiveBrowserCmd          *core.Signal[*protocol.BrowserCommand]
	InspectedToolRow          *core.Signal[*protocol.TimelineRow]
	RewindTargetRow           *core.Signal[*protocol.TimelineRow]
	LightboxAttachment        *core.Signal[*protocol.SessionAttachment]
	PictureShow               *core.Signal[*PictureShow] // what the picture viewer shows, nil while it is closed
	Markup                    *core.Signal[*PictureMarkup]
	ModelBrowserOpen          *core.Signal[bool]
	ImportSessionOpen         *core.Signal[bool]
	// ImportSessionInto is the workspace the list of sessions was opened for from a page that stays, "" for the selected one. Choosing a session leads there, and closing the list clears it.
	ImportSessionInto *core.Signal[string]
	// ProviderDetails is the agent whose details Settings shows, "" for none.
	ProviderDetails *core.Signal[string]
	signIns         *core.Signal[map[string]signInCheck]
	// ChatSearching is on while a computer has not answered the current query.
	ChatSearching *core.Signal[bool]
	// ChatSearchUnasked names the computers whose conversations the current query did not reach.
	ChatSearchUnasked *core.Signal[[]string]
	// UsageOpen shows the Usage dialog over the current destination.
	UsageOpen           *core.Signal[bool]
	VoiceOverlayOpen    *core.Signal[bool]
	VoiceLevel          *core.Signal[float32]
	VoiceMuted          *core.Signal[bool]
	VoiceSpeaking       *core.Signal[bool]
	ReadingAloud        *core.Signal[string] // what is read aloud, by SpokenKey, and empty when nothing is
	ShortcutsDialogOpen *core.Signal[bool]
	ContextWindowOpen   *core.Signal[bool]
	DiagnosticsOpen     *core.Signal[bool]
	ChatFindIndex       *core.Signal[int]
	RenameWorkspaceID   *core.Signal[string]
	ArchiveWorkspaceID  *core.Signal[string]
	EditingProjectID    *core.Signal[string]
	ExternalEditors     []ExternalEditor

	// Orca ADE Extensions: Fleet Dashboard, Kanban, Parallel Arena, Ports, Workspace Env, Design Mode, Split Terminal, Issues
	SidebarActiveFirst   *core.Signal[bool]
	SidebarGroupByProj   *core.Signal[bool]
	FleetViewMode        *core.Signal[string] // "lanes" | "kanban"
	ArenaLauncherOpen    *core.Signal[bool]
	ArenaStandings       *core.Signal[[]protocol.ArenaStanding]
	ListeningPorts       *core.Signal[[]protocol.ListeningPort]
	WorkspaceEnv         *core.Signal[map[string]string]
	WorkspaceEnvPath     *core.Signal[string]
	WorkspaceEnvUnused   *core.Signal[[]string]              // names in .env that no process gets
	WorkspaceSecrets     *core.Signal[[]protocol.SecretInfo] // names of the secrets in effect, never values: locked rows in the env editor
	ForgeIssues          *core.Signal[[]protocol.ForgeIssue]
	LinearIssues         *core.Signal[[]protocol.ForgeIssue]
	JiraIssues           *core.Signal[[]protocol.ForgeIssue]
	issueReads           *core.Signal[map[string]IssueRead] // by the source of the task drawer
	issueReadCount       int
	BrowserDesignMode    *core.Signal[bool]
	BrowserSelectedPicks *core.Signal[[]BrowserElementPick]

	// automationNotices are the hosts of the automations that notifications told of, by the ID of the notification.
	automationNotices map[string]string

	// Attention, presence & notifications (see attention.go)
	NotificationPrefsPref *core.Persisted[string] // JSON protocol.NotificationPreferences
	NotificationSound     *core.Persisted[bool]
	// NotifyFinishedEvery is the interval, in minutes, over which this device gathers what finished into one notification, 0 for none.
	NotifyFinishedEvery *core.Persisted[int]
	// Refresh looks at the computers from time to time while the phone app is out of sight.
	Refresh     *BackgroundRefreshState
	gathered    gatheredNotices
	presence    *presenceTracker
	attnClear   *attentionClearer
	notifySound *notificationSound
	// replyWindow names this window in the reply actions of the notifications it shows, empty before the first (see notification_reply.go).
	replyWindow string
	// QuestionDrafts holds each pending question's attachment draft (see question_drafts.go).
	QuestionDrafts *core.Signal[questionDraftMap]
	// QuestionAnswers holds each pending question's answer as the user builds it (see question_drafts.go).
	QuestionAnswers *core.Signal[map[string]QuestionAnswer]
	// openAnswers are the questions being answered, by question ID (see question_return.go).
	openAnswers map[string]openAnswer
	// answering are the questions whose answer is on its way to the active host.
	answering map[string]bool

	// Worktree lifecycle: latest setup snapshot and recovery state per workspace ID.
	WorkspaceSetups   *core.Signal[map[string]protocol.WorkspaceSetupSnapshot]
	WorkspaceRecovery *core.Signal[map[string]protocol.WorkspaceRecoveryState]

	// Forge issue / change request attachments for the composer.
	ForgeComposer *ForgeComposerState
	// SessionPRRefs maps session ID to the change requests linked from that session's output.
	SessionPRRefs *core.Signal[map[string][]protocol.SessionPRRef]
	// agentWorkers maps session ID to the process that runs its sessions (see SelectedAgentWorker).
	agentWorkers *core.Signal[map[string]protocol.AgentWorkerStatus]

	// Connected hosts: sessions on the active daemon and workspaces of the other saved hosts
	ConnectedClients *core.Signal[[]protocol.ConnectedClient]
	RemoteWorkspaces *core.Signal[[]HostWorkspace]
	hostExt          hostExtState
	// RemoteSessions holds, by host ID, the workspaces and sessions of the hosts other than the active one that Home ranks beside its own: the other saved hosts, whose background sessions stream them, and the hosts the active daemon links to, which are polled (remote_sessions.go).
	RemoteSessions *core.Signal[map[string]RemoteHost]
	remoteSessions remoteSessionsState
	// DialingHosts are the saved hosts whose background session has not come up or failed yet since it was started, by ID.
	DialingHosts *core.Signal[map[string]bool]

	// Browser holds workspace browser tabs and serves browser_* session tools as this window's browser host.
	Browser *BrowserState

	// Streaming dictation, voice-mode phase and assistant session, and local speech models.
	Speech *SpeechState
	// Call is the voice call with a session.
	Call *CallState
	// Talk is the message said while the phone's microphone is held.
	Talk *HoldTalk

	// Workspace shell UI (sidebar grouping, tab layouts, shortcuts, onboarding, changelog, window state)
	Shell *ShellUIState

	// Search in files across the selected workspace's checkout.
	ContentSearch *ContentSearchState
	// SessionFiles is the list of files a session wrote or edited.
	SessionFiles *SessionFilesState
	// ChatPicture makes a picture of messages of a conversation.
	ChatPicture *ChatPictureState
	// Rewind says what going back to a message would do to the files.
	Rewind *RewindPreviewState

	// Host status and resource pressure (sidebar notice, Usage > Resources, hosts' machine status)
	Resources *ResourcesState
	// Nodes is the status of every daemon the app knows.
	Nodes *NodesState
	// Push changes where the active host sends notifications.
	Push *PushState

	// Remote desktop: this device's view of the active host's screen, and who controls the active host
	RemoteDesktop *RemoteDesktopState

	// Cloudflare is the page with the Cloudflare console, nil where the build has none: every entry asks
	Cloudflare *CloudflareState
	// ProviderAuth tracks daemon-stored OAuth and fallback credentials for Cloudflare, GitHub, Google, and Linear.
	ProviderAuth *ProviderAuthState

	// Workspace cleanup (Fleet > Cleanup)
	Cleanup *WorkspaceCleanupState

	// Continue on host sheet: moving or copying an idle session to a connected host
	SessionMove *SessionMoveState

	// Native context compaction: the fresh-start offer for providers that cannot compact
	Compaction *CompactionState

	// Attention slot above the composer: the selected workspace's waits on the user, one card at a time
	Slot *AttentionSlotState
	// draftReasons are the views of the main message box that send its text as the reason to deny a request.
	draftReasons []*RequestReason

	// Home: the dispatch bar and the triage list of the workspaces that need the user
	Home *HomeState
	// Control is the phone's Control list and its decisions.
	Control *ControlState

	// Live is the phone's Live Activity and widgets; nil in a secondary window, as the first one keeps them.
	Live *LiveState

	// Regenerate title on sessions and workspaces
	Titles *TitlesState
	// StudioApp opens Kaji Studio and gets it where it is missing.
	StudioApp *StudioAppState

	// Workspace mirrors of connected hosts into local checkouts, and the Mirror to local checkout sheet
	Mirror *MirrorState
	// Deploys holds what the Deploy tabs show and the applies under way (deploy.go).
	Deploys *DeployState
	// Translations shows replies in the language the user reads (see translations.go).
	Translations *TranslationsState
	// SuggestedReplies are what the user may want to say next (see suggested_replies.go).
	SuggestedReplies *SuggestedRepliesState
	// Topics groups the workspaces by what they are about (see topics.go).
	Topics *TopicsState

	// hostAhead is how far the active host's clock is ahead of this device's (see host_clock.go).
	hostAhead *core.Signal[time.Duration]

	// Per-session timelines & live PTY sessions
	mu              sync.Mutex
	timelines       map[string]*core.Signal[[]protocol.TimelineRow]
	resolvedPerms   map[string]struct{}
	issuedTokens    map[string]string // host ID -> device credential issued by a redeemed pairing invitation
	repairing       *HostEntry        // a saved host being paired again, whose entry in Hosts stays until the daemon has taken the new code
	speechSession   *core.SpeechSession
	audioOut        *audio.Output
	stopReading     context.CancelFunc // ends what is read aloud
	micStream       *microphone.Stream
	micSamples      []int16
	client          *client.Client
	clientHostID    string
	clientHost      HostEntry // the connection configuration used by client; guarded by mu
	dialingHost     HostEntry // host currently being dialed by dialHost; guarded by mu
	dialingSeq      uint64    // reconnectSeq of the active dialHost call, 0 when none is in flight; guarded by mu
	localDaemon     *localdaemon.Handle
	reconnectSeq    uint64
	retrySeq        uint64        // the dial whose next try waits for its time, while it equals reconnectSeq
	dialInBG        bool          // current dial ran while the app was in the background and may be frozen by suspension; guarded by mu
	inBG            atomic.Bool   // whether the app lifecycle is currently LifecycleBackground
	resumedWall     atomic.Int64  // wall unix nanos when the app last left LifecycleBackground, for fast reconnect backoff
	directoryLimit  time.Duration // how long the directory and the workspaces may each take to arrive in a refresh
	refreshRetry    refreshRetry
	listedFrom      *client.Client // the connection whose first sessions and workspaces are in (UI goroutine)
	launchMu        sync.Mutex     // held while this computer's daemon starts
	launched        chan struct{}  // tells WatchHostDaemon that launchLocalDaemon found a daemon
	launchedURL     string         // where the daemon started by launchLocalDaemon at startup answers; guarded by launchMu
	shownDial       uint64         // the dial the connection's status is about (UI goroutine)
	switchingOnline bool           // next host switch targets a host currently known online (UI goroutine)
	regainStop      func() bool    // ends the timer of regaining (UI goroutine)
	silentStop      func() bool    // ends the timer of silent (UI goroutine)
	resumedAt       time.Time      // Scope.Now when the app last left LifecycleBackground (UI goroutine)
	connStopped     bool           // the last dial failed and is not tried again by itself (UI goroutine)
	// unansweredSideChats holds, by parent session, the last question whose answer got lost, since its side chat may exist. The question is back in the composer then, and goes out under the same ID when it is sent again unchanged (UI goroutine).
	unansweredSideChats map[string]protocol.SideChatCreateRequest
	localNetwork        localNetworkAccess
	// scheduleRunsFor is the schedule whose history ScheduleRuns shows, and scheduleRunsSeq the newest load of it, so an older reply never replaces a newer one.
	scheduleRunsFor string
	scheduleRunsSeq uint64
	// workflowsSeq numbers RefreshWorkflows loads so an older reply never replaces a newer one; workflowRunSeq numbers the run states UpsertWorkflowRun applied and workflowRunAt holds each run's latest, so a load that began before a run's push or reply keeps that newer state.
	workflowsSeq   uint64
	workflowRunSeq uint64
	workflowRunAt  map[string]uint64
	// keepAwakePushes counts the daemon.keep_awake.changed pushes received, so a keep-awake reply read after a push, which carries the newer status, does not land over it.
	keepAwakePushes uint64
	// keepAwakeChoices counts the keep-awake modes chosen in the app, so only the latest choice's reply is applied. UI thread only.
	keepAwakeChoices uint64
	closed           bool
	// starts is held for reading while this computer's daemon is started or replaced, and quit is closed when the app quits and its daemon is to end with it.
	starts            sync.RWMutex
	quit              chan struct{}
	endLate           []func() // end the daemons whose start took too long and that the app has not taken over; guarded by mu
	tsync             *timelineSync
	sessionIdx        idIndex
	wsIdx             idIndex
	badgeWS           badgeWSIndex
	lastSessionUpsert sessionUpsertDelta
	wsSessionSummary  *core.Memo[wsSessionSummaryRef]
	sessionTree       *core.Memo[*sessionTreeIndex]
	selectedWorkspace *core.Memo[*protocol.Workspace]
	selectedSession   *core.Memo[*protocol.SessionSnapshot]
	hostNameIndex     *core.Memo[map[string]hostNameEntry]
	remoteHostsMemo   *core.Memo[remoteHostsSnapshot]
	remoteWSKind      *core.Memo[remoteWSKindIndex]
	fleetHostCount    *core.Memo[int]
	projectNames      *core.Memo[map[string]string]
	timelineMeta      map[string]*timelineStreamMeta
	// subagentTimelines holds provider subagent transcripts keyed by parent session and subagent id; created lazily.
	subagentTimelines map[SubagentRef]*core.Signal[[]protocol.TimelineRow]
	subagentViewer    *core.Signal[SubagentRef]
	dirMirror         *client.DirectoryMirror
	dirMirrorID       string

	// pendingTermLaunch is the terminal profile the next workspace's terminal pane launches, set by CreateWorkspaceWithTerminal.
	pendingTermLaunch *pendingTerminalLaunch

	// cfgSave orders the saves of DaemonConfig edits; see UpdateDaemonConfigLabeled.
	cfgSave    daemonConfigSave
	cfgSaveSeq uint64
	// providerReads counts the providers read one at a time, and providerReadAt holds the count at each one's last read (UI goroutine only).
	providerReads  uint64
	providerReadAt map[string]uint64
	// cfgReadHost is the host whose config DaemonConfig holds from a read; edits made while it is not the active host wait in cfgWaiting for one, as a save sends the whole config.
	cfgReadHost *core.Signal[string]
	cfgWaiting  []waitingConfigEdit

	// language is the language the app is shown in, for the greeting of a computer: dials run off the graph's goroutine.
	language atomic.Pointer[string]

	studioSubsMu      sync.Mutex
	studioSubSeq      uint64
	kilnProgressSubs  map[uint64]func(protocol.KilnProgressEvent)
	googleConnectSubs map[uint64]func(protocol.GoogleWorkConnectDoneEvent)
}

// NewAppState initializes reactive signals, binds preferences, and starts connection bootstrap.
func NewAppState(cx *core.Scope, opts BootOptions) *AppState {
	s := &AppState{
		Scope:                cx,
		quit:                 make(chan struct{}),
		Toasts:               ui.NewToaster(cx),
		opts:                 opts,
		DockIcon:             core.NewPersisted(cx, "kaji.dock-icon", "ice", core.PersistOptions{}),
		PetPref:              core.NewPersisted(cx, "kaji.pet", false, core.PersistOptions{}),
		PetCharacter:         core.NewPersisted(cx, "kaji.pet.character", "mira", core.PersistOptions{}),
		PetPlace:             core.NewPersisted(cx, "kaji.pet.place", PetPlace{}, core.PersistOptions{}),
		PetHidden:            core.NewSignal(cx, false),
		AppearancePref:       core.NewPersisted(cx, "kaji.appearance", "system", core.PersistOptions{}),
		LanguagePref:         core.NewPersisted(cx, "kaji.language", "", core.PersistOptions{}),
		TranslateReplies:     core.NewPersisted(cx, "kaji.translateReplies", false, core.PersistOptions{}),
		TranslateInto:        core.NewPersisted(cx, "kaji.translateInto", "", core.PersistOptions{}),
		TranslateBoth:        core.NewPersisted(cx, "kaji.translateBoth", false, core.PersistOptions{}),
		InterfaceSize:        core.NewPersisted(cx, "kaji.interfaceSize", DefaultInterfaceSize, core.PersistOptions{}),
		CodeSize:             core.NewPersisted(cx, "kaji.codeSize", DefaultCodeSize, core.PersistOptions{}),
		CodeFont:             core.NewPersisted(cx, "kaji.codeFont", "", core.PersistOptions{}),
		BrowserSearch:        core.NewPersisted(cx, "kaji.browserSearch", "", core.PersistOptions{}),
		InterfaceFont:        core.NewPersisted(cx, "kaji.interfaceFont", "", core.PersistOptions{}),
		TerminalLook:         core.NewPersisted(cx, "kaji.terminalLook", TerminalLook{}, core.PersistOptions{}),
		ShowWorkspaceTabs:    core.NewPersisted(cx, "kaji.showWorkspaceTabs", false, core.PersistOptions{}),
		EnterToSend:          core.NewPersisted(cx, "kaji.enterToSend", true, core.PersistOptions{}),
		HideDock:             core.NewPersisted(cx, "kaji.hideDock", false, core.PersistOptions{}),
		StartHidden:          core.NewPersisted(cx, "kaji.startHidden", false, core.PersistOptions{}),
		RemoteHostsPref:      core.NewPersisted(cx, "kaji.remoteHosts", "", core.PersistOptions{}),
		UsagePinsPref:        core.NewPersisted(cx, "kaji.usagePins", []UsagePin(nil), core.PersistOptions{}),
		NavPref:              core.NewPersisted(cx, "kaji.activeNav", "", core.PersistOptions{}),
		SidebarOpen:          core.NewSignal(cx, true),
		hostAhead:            core.NewSignal(cx, time.Duration(0)),
		ExplorerOpen:         core.NewSignal(cx, true),
		ExplorerTab:          core.NewSignal(cx, "files"),
		SidebarFilter:        core.NewSignal(cx, ""),
		SelectedLabelID:      core.NewSignal(cx, ""),
		ShowArchived:         core.NewSignal(cx, false),
		CommandOpen:          core.NewSignal(cx, false),
		NewWorkspaceOpen:     core.NewSignal(cx, false),
		closedFolderNotices:  core.NewSignalFunc(cx, map[string]string(nil), nil),
		WorkspaceCreation:    core.NewSignal[*protocol.CreationSnapshot](cx, nil),
		AddHostOpen:          core.NewSignal(cx, false),
		SSHSetup:             newSSHSetupState(cx),
		PairDialogOpen:       core.NewSignal(cx, false),
		MCPClientDialogOpen:  core.NewSignal(cx, false),
		NewScheduleOpen:      core.NewSignal(cx, false),
		ArchiveConfirmWS:     core.NewSignal[*protocol.Workspace](cx, nil),
		SignInLink:           core.NewSignal[*SignInLink](cx, nil),
		SettingsSection:      core.NewSignal(cx, SettingsGeneral),
		SettingsHighlight:    core.NewSignal(cx, ""),
		SelectedProjID:       core.NewSignal(cx, ""),
		Hosts:                core.NewSignalFunc(cx, []HostEntry{{ID: "local", Name: "Local", URL: opts.DaemonURL, Color: "indigo", IsLocal: true}}, nil),
		ActiveHostID:         core.NewSignal(cx, "local"),
		ConnStatus:           core.NewSignal(cx, "connecting"),
		LostAt:               core.NewSignalFunc(cx, time.Time{}, time.Time.Equal),
		regaining:            core.NewSignal(cx, false),
		silent:               core.NewSignal(cx, false),
		days:                 core.NewSignal(cx, 0),
		ConnGen:              core.NewSignal(cx, uint64(0)),
		ConnError:            core.NewSignal(cx, ""),
		ConnLog:              newConnLog(cx),
		ConnHelp:             core.NewSignal(cx, ""),
		RefusedHostID:        core.NewSignal(cx, ""),
		dialed:               core.NewSignal(cx, HostEntry{}),
		ServerInfo:           core.NewSignal(cx, protocol.ServerInfoPayload{}),
		DaemonConfig:         core.NewSignalFunc(cx, protocol.DaemonConfig{}, nil),
		cfgReadHost:          core.NewSignal(cx, ""),
		PairingOffer:         core.NewSignal[*protocol.PairingOffer](cx, nil),
		PairingLink:          core.NewSignal(cx, ""),
		Projects:             core.NewSignalFunc(cx, []protocol.Project(nil), nil),
		projectIcons:         projectIcons{version: core.NewSignal(cx, 0)},
		Workspaces:           core.NewSignalFunc(cx, []protocol.Workspace(nil), nil),
		Labels:               core.NewSignalFunc(cx, []protocol.WorkspaceLabel(nil), nil),
		Sessions:             core.NewSignalFunc(cx, []protocol.SessionSnapshot(nil), nil),
		Providers:            core.NewSignalFunc(cx, []protocol.ProviderSnapshotEntry(nil), nil),
		Commands:             core.NewSignalFunc(cx, []protocol.SlashCommand(nil), nil),
		Schedules:            core.NewSignalFunc(cx, []protocol.Schedule(nil), nil),
		Swarms:               core.NewSignalFunc(cx, []protocol.SwarmInfo(nil), nil),
		Plugins:              core.NewSignalFunc(cx, []protocol.PluginManifest(nil), nil),
		ProviderSessions:     core.NewSignalFunc(cx, []protocol.ProviderSessionSummary(nil), nil),
		SelectedWorkspaceID:  core.NewSignal(cx, ""),
		SelectedSessionID:    core.NewSignal(cx, ""),
		ActivePane:           core.NewSignal(cx, PaneChat),
		SplitPane:            core.NewSignal(cx, PaneKind("")),
		SideChatID:           core.NewSignal(cx, ""),
		SplitSessionID:       core.NewSignal(cx, ""),
		SplitRatio:           core.NewSignal(cx, 0.0),
		OpenToolPanes:        core.NewSignalFunc(cx, []PaneKind(nil), nil),
		TaskDrawer:           core.NewSignal(cx, ""),
		FocusedChatPane:      core.NewSignal(cx, ChatPaneMain),
		SplitDraft:           core.NewSignal(cx, ""),
		SplitAttachments:     core.NewSignalFunc(cx, []protocol.SessionAttachment(nil), nil),
		SinglePane:           core.NewSignal(cx, false),
		ComposerDraft:        core.NewSignal(cx, ""),
		ComposerProvider:     core.NewSignal(cx, "demo"),
		ComposerModel:        core.NewSignal(cx, ""),
		ComposerMode:         core.NewSignal(cx, "default"),
		ComposerThinking:     core.NewSignal(cx, "medium"),
		ComposerOptions:      core.NewSignalFunc(cx, map[string]any(nil), nil),
		PendingAttachments:   core.NewSignalFunc(cx, []protocol.SessionAttachment(nil), nil),
		VoiceRecording:       core.NewSignal(cx, false),
		WorkspaceFiles:       core.NewSignalFunc(cx, []protocol.FileEntry(nil), nil),
		OpenFiles:            core.NewSignalFunc(cx, []OpenFileTab(nil), nil),
		OpenFilePath:         core.NewSignal(cx, ""),
		OpenFileLang:         core.NewSignal(cx, "plaintext"),
		OpenFileContent:      core.NewSignal(cx, ""),
		OpenFileOriginal:     core.NewSignal(cx, ""),
		CheckoutStatus:       core.NewSignal[*protocol.CheckoutStatus](cx, nil),
		FolderRepositories:   core.NewSignalFunc(cx, protocol.FolderRepositories{}, nil),
		StartingRepository:   core.NewSignal(cx, ""),
		chosenRepositories:   core.NewPersisted(cx, "kaji.folderRepository", map[string]chosenRepository{}, core.PersistOptions{}),
		DiffMode:             core.NewSignal(cx, protocol.DiffModeAll),
		DiffUnified:          core.NewSignal(cx, false),
		DiffFiles:            core.NewSignalFunc(cx, []protocol.CheckoutDiffFile(nil), nil),
		SelectedDiffPath:     core.NewSignal(cx, ""),
		GitCommits:           core.NewSignalFunc(cx, []protocol.GitCommit(nil), nil),
		GitBranches:          core.NewSignalFunc(cx, []string(nil), nil),
		BrowserURL:           core.NewSignal(cx, ""),
		BrowserMobileMode:    core.NewSignal(cx, false),
		WorkspaceScripts:     core.NewSignalFunc(cx, []protocol.ScriptStatus(nil), nil),
		runningScripts:       core.NewSignalFunc(cx, []protocol.ScriptStatus(nil), nil),
		ScriptsError:         core.NewSignal(cx, ""),
		Terminals:            core.NewSignalFunc(cx, []protocol.TerminalInfo(nil), nil),
		waitingTerminals:     core.NewSignalFunc(cx, []protocol.TerminalInfo(nil), nil),
		ActiveTerminalID:     core.NewSignal(cx, ""),
		FocusedTerminalID:    core.NewSignal(cx, ""),
		ScheduleRuns:         core.NewSignalFunc(cx, []protocol.ScheduleRun(nil), nil),
		ScheduleRunsOf:       core.NewSignal(cx, ""),
		ScheduleRuntime:      core.NewSignalFunc(cx, protocol.ScheduleRuntimeSnapshot{}, nil),
		Profiles:             core.NewSignalFunc(cx, []protocol.SessionProfile(nil), nil),
		SelectedProfileID:    core.NewSignal(cx, ""),
		Skills:               core.NewSignalFunc(cx, []protocol.AgentSkill(nil), nil),
		Subagents:            core.NewSignalFunc(cx, []protocol.SubagentDefinition(nil), nil),
		UsageSnapshots:       core.NewSignalFunc(cx, []protocol.UsageSnapshot(nil), nil),
		Workflows:            core.NewSignalFunc(cx, []protocol.WorkflowSpec(nil), nil),
		WorkflowRuns:         core.NewSignalFunc(cx, []protocol.WorkflowRun(nil), nil),
		Tunnels:              core.NewSignalFunc(cx, []protocol.TunnelStatus(nil), nil),
		HubHosts:             core.NewSignalFunc(cx, []protocol.ConnectedHost(nil), nil),
		entryLinks:           core.NewSignalFunc(cx, []protocol.ConnectedHost(nil), nil),
		carried:              core.NewSignalFunc(cx, []linkedHost(nil), nil),
		PushDevices:          core.NewSignalFunc(cx, []protocol.PushDevice(nil), nil),
		SpeechStatus:         core.NewSignalFunc(cx, protocol.SpeechStatus{}, nil),
		VoiceModeEnabled:     core.NewSignal(cx, false),
		DictationEngine:      core.NewPersisted(cx, "kaji.dictation-engine", DictationSystem, core.PersistOptions{}),
		VoiceLiveTranscript:  core.NewSignal(cx, ""),
		unsent:               core.NewSignalFunc(cx, map[string]Unsent(nil), nil),
		ChatSearchOpen:       core.NewSignal(cx, false),
		ChatSearchQuery:      core.NewSignal(cx, ""),
		ChatSearchResults:    core.NewSignalFunc(cx, []ChatMatch(nil), nil),
		ChatSearching:        core.NewSignal(cx, false),
		ChatSearchUnasked:    core.NewSignalFunc(cx, []string(nil), slices.Equal[[]string]),
		PaneFindOpen:         core.NewSignal(cx, false),
		PaneFindQuery:        core.NewSignal(cx, ""),
		EditorReveal:         core.NewSignal(cx, EditorReveal{}),
		sourceViews:          core.NewSignalFunc(cx, map[string]bool{}, nil),
		lastConversations:    core.NewSignalFunc(cx, map[lastConversationKey]*protocol.SessionSnapshot{}, nil),
		readingConversations: map[lastConversationKey]bool{},
		OpenWorkspaceTabs:    core.NewSignalFunc(cx, []string(nil), nil),
		LabelManagerOpen:     core.NewSignal(cx, false),
		ActiveBrowserCmd:     core.NewSignal[*protocol.BrowserCommand](cx, nil),
		InspectedToolRow:     core.NewSignal[*protocol.TimelineRow](cx, nil),
		RewindTargetRow:      core.NewSignal[*protocol.TimelineRow](cx, nil),
		LightboxAttachment:   core.NewSignal[*protocol.SessionAttachment](cx, nil),
		PictureShow:          core.NewSignal[*PictureShow](cx, nil),
		Markup:               core.NewSignal[*PictureMarkup](cx, nil),
		ModelBrowserOpen:     core.NewSignal(cx, false),
		ImportSessionOpen:    core.NewSignal(cx, false),
		ImportSessionInto:    core.NewSignal(cx, ""),
		ProviderDetails:      core.NewSignal(cx, ""),
		signIns:              core.NewSignalFunc(cx, map[string]signInCheck{}, nil),
		UsageOpen:            core.NewSignal(cx, false),
		AutomationsTab:       core.NewSignal(cx, AutomationsSchedules),
		ProjectsTab:          core.NewSignal(cx, ProjectsTabList),
		VoiceOverlayOpen:     core.NewSignal(cx, false),
		VoiceLevel:           core.NewSignal(cx, float32(0)),
		VoiceMuted:           core.NewSignal(cx, false),
		VoiceSpeaking:        core.NewSignal(cx, false),
		ReadingAloud:         core.NewSignal(cx, ""),
		ShortcutsDialogOpen:  core.NewSignal(cx, false),
		ContextWindowOpen:    core.NewSignal(cx, false),
		DiagnosticsOpen:      core.NewSignal(cx, false),
		ChatFindIndex:        core.NewSignal(cx, 0),
		PluginTheme:          core.NewPersisted(cx, "kaji.pluginTheme", "", core.PersistOptions{}),
		RenameWorkspaceID:    core.NewSignal(cx, ""),
		ArchiveWorkspaceID:   core.NewSignal(cx, ""),
		EditingProjectID:     core.NewSignal(cx, ""),
		ExternalEditors:      DetectExternalEditors(),
		SidebarActiveFirst:   core.NewSignal(cx, true),
		SidebarGroupByProj:   core.NewSignal(cx, false),
		FleetViewMode:        core.NewSignal(cx, "lanes"),
		ArenaLauncherOpen:    core.NewSignal(cx, false),
		ArenaStandings:       core.NewSignalFunc(cx, []protocol.ArenaStanding(nil), nil),
		ListeningPorts:       core.NewSignalFunc(cx, []protocol.ListeningPort(nil), nil),
		WorkspaceEnv:         core.NewSignalFunc(cx, map[string]string{}, nil),
		WorkspaceEnvPath:     core.NewSignal(cx, ""),
		WorkspaceEnvUnused:   core.NewSignalFunc[[]string](cx, nil, slices.Equal[[]string]),
		WorkspaceSecrets:     core.NewSignalFunc(cx, []protocol.SecretInfo(nil), nil),
		ForgeIssues:          core.NewSignalFunc(cx, []protocol.ForgeIssue(nil), nil),
		LinearIssues:         core.NewSignalFunc(cx, []protocol.ForgeIssue(nil), nil),
		JiraIssues:           core.NewSignalFunc(cx, []protocol.ForgeIssue(nil), nil),
		issueReads:           core.NewSignalFunc(cx, map[string]IssueRead(nil), nil),
		TerminalDesk:         core.NewSignal(cx, (*TerminalDesk)(nil)),
		TerminalClose:        core.NewSignal(cx, (*TerminalCloseRequest)(nil)),
		TerminalTab:          core.NewSignal(cx, ""),
		TerminalLayout:       core.NewSignalFunc(cx, (*workspace.Layout)(nil), sameTerminalLayout),
		deskWanted:           core.NewSignal(cx, ""),
		BrowserDesignMode:    core.NewSignal(cx, false),
		BrowserSelectedPicks: core.NewSignalFunc(cx, []BrowserElementPick(nil), nil),
		WorkspaceSetups:      core.NewSignalFunc(cx, map[string]protocol.WorkspaceSetupSnapshot{}, nil),
		WorkspaceRecovery:    core.NewSignalFunc(cx, map[string]protocol.WorkspaceRecoveryState{}, nil),
		ConnectedClients:     core.NewSignalFunc(cx, []protocol.ConnectedClient(nil), nil),
		RemoteWorkspaces:     core.NewSignalFunc(cx, []HostWorkspace(nil), nil),
		RemoteSessions:       core.NewSignalFunc(cx, map[string]RemoteHost(nil), nil),
		DialingHosts:         core.NewSignalFunc(cx, map[string]bool(nil), nil),
		Speech:               newSpeechState(cx),
		timelines:            make(map[string]*core.Signal[[]protocol.TimelineRow]),
		tsync:                newTimelineSync(),
		directoryLimit:       30 * time.Second,
		launched:             make(chan struct{}, 1),
		Lifecycle:            newDaemonLifecycle(cx),
	}
	s.DiffIgnoreWhitespace = core.NewSignal(cx, false)
	s.ForgeComposer = newForgeComposerState(cx)
	s.SessionPRRefs = core.NewSignalFunc(cx, map[string][]protocol.SessionPRRef(nil), nil)
	s.agentWorkers = core.NewSignalFunc(cx, map[string]protocol.AgentWorkerStatus(nil), nil)
	s.FileViewerPrefs = core.NewPersisted(cx, "kaji.fileViewers", map[string]string{}, core.PersistOptions{})
	s.MergeMethod = core.NewPersisted(cx, "kaji.mergeMethod", protocol.MergeMethodSquash, core.PersistOptions{})
	s.RevealFilePath = core.NewSignal(cx, "")
	s.FileCopies = core.NewSignalFunc(cx, []FileCopy(nil), nil)
	s.fileCopyTurn, s.stopFileCopy = make(semaphore, 1), map[uint64]context.CancelFunc{}
	s.FavoriteModelKeys = core.NewPersisted(cx, "kaji.favoriteModels", []string(nil), core.PersistOptions{})
	landing, open := opts.landing(s.NavPref.GetUntracked())
	s.ActiveNav = core.NewSignal(cx, landing)
	if open != nil {
		open(s)
	}
	s.rememberNav(cx)
	s.rememberNavBeforeSettings(cx)

	{
		var (
			summary          wsSessionSummaryIndex
			summaryPtr       *protocol.SessionSnapshot
			summaryLen       int
			summaryUpsertSeq uint64
			summaryRev       uint64
			summaryBuilt     bool
		)
		s.wsSessionSummary = core.NewMemoFunc(cx, func() wsSessionSummaryRef {
			sessions := s.Sessions.Get()
			sPtr := sliceHead(sessions)
			delta := &s.lastSessionUpsert
			if summaryBuilt &&
				delta.seq == summaryUpsertSeq+1 &&
				sPtr == summaryPtr && len(sessions) == summaryLen &&
				sPtr == delta.listPtr && len(sessions) == delta.listLen &&
				delta.summaryUnchanged {
				summaryUpsertSeq = delta.seq
				summary.sessions = sessions
				return wsSessionSummaryRef{idx: &summary, rev: summaryRev}
			}
			summary.reset(sessions)
			summaryPtr = sPtr
			summaryLen = len(sessions)
			summaryUpsertSeq = delta.seq
			summaryRev++
			summaryBuilt = true
			return wsSessionSummaryRef{idx: &summary, rev: summaryRev}
		}, func(a, b wsSessionSummaryRef) bool { return a.rev == b.rev })
	}
	{
		// Each change is a copy of its own: callers keep the pointer, also for a request that runs in the background while the user goes on to another workspace.
		var cur *protocol.Workspace
		s.selectedWorkspace = core.NewMemoFunc(cx, func() *protocol.Workspace {
			ws := s.selectedWorkspaceRef()
			if ws == nil {
				cur = nil
				return nil
			}
			if cur != nil && EqualWorkspace(*cur, *ws) {
				return cur
			}
			cp := *ws
			cur = &cp
			return cur
		}, EqualWorkspacePtr)
	}
	{
		var cur *protocol.SessionSnapshot
		s.selectedSession = core.NewMemoFunc(cx, func() *protocol.SessionSnapshot {
			id := s.SelectedSessionID.Get()
			if id == "" {
				cur = nil
				return nil
			}
			list := s.Sessions.Get()
			idx := s.sessionIdx.findSession(list, id)
			if idx < 0 {
				cur = nil
				return nil
			}
			if cur != nil && EqualSessionSnapshot(*cur, list[idx]) {
				return cur
			}
			cp := list[idx]
			cur = &cp
			return cur
		}, EqualSessionSnapshotPtr)
	}
	{
		var (
			tree          sessionTreeIndex
			treePtr       *protocol.SessionSnapshot
			treeLen       int
			treeUpsertSeq uint64
			treeBuilt     bool
		)
		s.sessionTree = core.NewMemoFunc(cx, func() *sessionTreeIndex {
			sessions := s.Sessions.Get()
			sPtr := sliceHead(sessions)
			delta := &s.lastSessionUpsert
			if treeBuilt &&
				delta.seq == treeUpsertSeq+1 &&
				sPtr == treePtr && len(sessions) == treeLen &&
				sPtr == delta.listPtr && len(sessions) == delta.listLen &&
				delta.prevWSID == delta.newWSID && delta.prevParentID == delta.newParentID &&
				delta.prevSideChatOf == delta.newSideChatOf {
				treeUpsertSeq = delta.seq
				tree.sessions = sessions
				return &tree
			}
			tree.reset(sessions)
			treePtr = sPtr
			treeLen = len(sessions)
			treeUpsertSeq = delta.seq
			treeBuilt = true
			return &tree
		}, nil)
	}
	s.hostNameIndex = core.NewMemoFunc(cx, func() map[string]hostNameEntry {
		return buildHostNameIndex(s.Computers())
	}, maps.Equal)
	s.remoteHostsMemo = core.NewMemoFunc(cx, func() remoteHostsSnapshot {
		return buildRemoteHostsSnapshot(s.RemoteSessions.Get(), s.activeServer())
	}, nil)
	{
		var prevRemoteWSKind remoteWSKindIndex
		s.remoteWSKind = core.NewMemoFunc(cx, func() remoteWSKindIndex {
			prevRemoteWSKind = buildRemoteWSKindIndex(prevRemoteWSKind, s.RemoteSessions.Get())
			return prevRemoteWSKind
		}, nil)
	}
	s.fleetHostCount = core.NewMemo(cx, s.countFleetHosts)
	s.projectNames = core.NewMemoFunc(cx, func() map[string]string {
		projects := s.Projects.Get()
		if len(projects) == 0 {
			return nil
		}
		m := make(map[string]string, len(projects))
		for i := range projects {
			if _, exists := m[projects[i].ID]; !exists {
				m[projects[i].ID] = projects[i].Name
			}
		}
		return m
	}, nil)
	s.Browser = newBrowserState(s)
	s.Browser.watch(cx)
	s.Chat = newChatUXState(cx, s)
	s.Outbox = newOutboxState(cx, s)
	s.Shares = newShareInState(cx, s)
	s.ViewedFiles = newFileCacheState(cx, s, opts.CacheViewedFiles || mobile.IsAvailable(cx))
	s.PhoneCopy = newPhoneCopyState(cx, s, opts.ConversationsDir)
	s.ComputerUI = newComputerUIState(cx, s)
	s.DiffReview = newDiffReviewState(cx, s)
	s.ReviewNotes = newReviewNotesState(cx, s)
	s.SharedPages = newSharedPagesState(cx, s)
	s.Documents = newDocumentPlaces(cx, s)
	s.Kept = newKeptTexts(cx, s)
	s.Boards = newBoardsState(cx, s)
	s.Bots = newBotsState(cx, s)
	s.StudioCompany = newStudioCompanyState(cx, s)
	s.Compaction = newCompactionState(cx)
	s.Titles = newTitlesState(cx, s)
	s.Topics = newTopicsState(cx, s)
	s.StudioApp = newStudioAppState(cx, s)
	s.Reviews = newReviewsState(cx, s)
	s.Pulls = newPullsState(cx, s)
	s.TaskBoard = newTaskBoardState(cx, s)
	s.ScheduleResults = newScheduleResults(cx, s)
	s.Prompts = newPromptsState(cx, s)
	s.Improver = newPromptImprover(cx, s)
	s.GitRecovery = newGitRecoveryState(cx, s)
	s.Ship = newShipState(cx, s)
	s.GitHistory = newGitHistoryState(cx, s)
	s.Slot = newAttentionSlotState(cx, s)
	s.watchDays()
	s.initTaskRecords()
	s.ScriptRuns = core.NewMemoFunc(cx, func() []protocol.ScriptStatus { return scriptRuns(s.WorkspaceScripts.Get()) }, func(a, b []protocol.ScriptStatus) bool { return slices.EqualFunc(a, b, EqualScriptStatus) })
	s.Home = newHomeState(cx, s)
	s.initRemoteSessions(cx)
	// Work that ends while no list shows it still ends, so the workspace's next turn does not take the place of the one before.
	cx.Effect(func() { s.Home.workStarts.Get() })

	// Hydrate persisted remote hosts beside the local host.
	if opts.InitialAppearance != "" {
		_ = s.AppearancePref.Set(opts.InitialAppearance)
	}
	if raw := strings.TrimSpace(s.RemoteHostsPref.Get()); raw != "" {
		if saved := decodeSavedHosts(raw); len(saved) > 0 {
			all := append([]HostEntry(nil), s.Hosts.GetUntracked()...)
			for _, h := range saved {
				if !h.IsLocal && h.ID != "" {
					s.restoreHostCredential(&h)
					all = append(all, h)
				}
			}
			s.Hosts.Set(all)
		}
	}

	dir := cx.DataDir()
	if dir != "" {
		dir = filepath.Join(dir, "kaji-controller-tailnet")
	}
	if opts.Tailnet != nil {
		s.Tailnet = opts.Tailnet
	} else {
		s.Tailnet = tailnet.New(dir, "kaji-controller", nil)
	}
	s.lastHost = core.NewPersisted(cx, "kaji.lastHost", "", core.PersistOptions{})
	if s.lastHost.GetUntracked() == "" {
		// Before, only a Tailscale host was remembered, under its own key.
		if id := core.NewPersisted(cx, "kaji.lastTailnetHost", "", core.PersistOptions{}).GetUntracked(); id != "" {
			_ = s.lastHost.Set(id)
		}
	}
	s.resumeTailnet = sync.OnceFunc(func() {
		if opts.Tailnet == nil {
			go func() {
				if err := s.Tailnet.Resume(); err != nil && dir != "" {
					s.Scope.Post(func() { s.NotifyError(err.Error()) })
				}
			}()
		}
	})
	if !opts.SafeStart {
		s.resumeTailnet()
	}
	s.initAttention(cx)
	s.watchLost(cx)
	s.watchChatSearch(cx)
	s.logConnection(cx)
	s.retryStopped(cx)
	s.checkAfterWake(cx)

	s.Shell = newShellUIState(cx, s)
	s.watchReading(cx)
	s.watchForGit(cx)
	s.watchTerminalDesk(cx)
	s.Control = newControlState(cx, s)
	s.ContentSearch = newContentSearchState(cx, s)
	s.SessionFiles = newSessionFilesState(cx, s)
	s.ChatPicture = newChatPictureState(cx, s)
	s.Rewind = newRewindPreviewState(cx, s)
	s.Resources = newResourcesState(cx, s)
	s.Nodes = newNodesState(cx, s)
	s.initFleetEntries(cx)
	s.Push = &PushState{app: s}
	s.RemoteDesktop = newRemoteDesktopState(cx, s)
	s.Cleanup = newWorkspaceCleanupState(cx, s)
	s.SessionMove = newSessionMoveState(cx, s)
	s.Mirror = newMirrorState(cx, s)
	s.Deploys = newDeployState(cx, s)
	s.Translations = newTranslationsState(cx, s)
	s.SuggestedReplies = newSuggestedRepliesState(cx, s)
	s.initSessionSplit(cx)
	if !opts.Client.OwnReleases {
		s.initLocalUpdate(cx)
	}
	s.ProviderAuth = newProviderAuthState(cx, s)
	s.initCloudflare(cx)
	s.initLocalVoice(cx)
	s.Call = newCallState(cx, s)
	s.AppUpdate = newAppUpdateState(s)
	if opts.MainWindow != nil {
		opts.MainWindow.AppUpdate.follow(s)
	}
	s.Talk = newHoldTalk(cx, s)
	if opts.Tailnet == nil {
		s.Live = newLiveState(cx, s)
	}
	s.Refresh = newBackgroundRefreshState(cx, s)
	s.watchDictation(cx)
	s.watchOpenAnswers(cx)
	// Before the first dial below: the language goes with the greeting.
	s.language.Store(new(i18n.Language(cx)))
	cx.Effect(func() { s.language.Store(new(i18n.Language(cx))) })

	cx.Cleanup(func() {
		s.shutdown()
	})

	// A native phone or tablet controls a computer. With no configured endpoint it goes back to the paired computer it used last, and lets the user pick one when there is none, instead of dialing the device's own loopback address or starting a local daemon.
	if cx.Env().Idiom() == core.IdiomPhone || cx.Env().Idiom() == core.IdiomTablet {
		endpoint := opts.DaemonURL
		if endpoint == "" {
			endpoint = sameOriginDaemonURL()
		}
		hosts := s.Hosts.GetUntracked()
		if endpoint == "" {
			s.Hosts.Set(hosts[1:])
			s.ActiveHostID.Set("")
			s.ConnStatus.Set("disconnected")
			for _, h := range hosts[1:] {
				if h.ID == s.lastHost.GetUntracked() && h.canReconnect() && !opts.SafeStart {
					// Set here, not when the dial starts, so the list of computers does not flash first.
					s.ActiveHostID.Set(h.ID)
					s.ConnStatus.Set("connecting")
					go s.ConnectHost(h)
					break
				}
			}
		} else {
			host := hosts[0]
			host.Name = locales.CampusHost(cx)
			host.URL = endpoint
			s.Hosts.Set(append([]HostEntry{host}, hosts[1:]...))
			go s.ConnectHost(host)
		}
		s.PhoneCopy.start(cx)
		if !opts.SafeStart {
			s.ComputerUI.start(cx)
		}
		// The other computers are looked for whether or not this one answers.
		s.SyncBackgroundHosts()
	} else {
		// This computer is named in the interface's language, and again when the language changes.
		cx.Effect(func() {
			name := locales.HostLocal(cx)
			hosts := slices.Clone(s.Hosts.GetUntracked())
			if len(hosts) > 0 && hosts[0].ID == "local" && hosts[0].Name != name {
				hosts[0].Name = name
				s.Hosts.Set(hosts)
			}
		})
		go s.bootstrap()
	}
	return s
}

func (s *AppState) shownLanguage() string {
	if language := s.language.Load(); language != nil {
		return *language
	}
	return ""
}

func (s *AppState) shutdown() {
	s.mu.Lock()
	s.closed = true
	if s.Tailnet != nil && s.opts.Tailnet == nil {
		defer s.Tailnet.Close()
	}
	s.reconnectSeq++
	cl := s.client
	ld := s.localDaemon
	s.client = nil
	s.clientHost = HostEntry{}
	s.dialingHost = HostEntry{}
	s.dialingSeq = 0
	s.localDaemon = nil
	s.mu.Unlock()

	if cl != nil {
		_ = cl.Close()
	}
	s.shutdownHostExt()
	if keep, _, _ := s.Lifecycle.prefs(); !keep {
		s.endDaemonStarts()
		if ld == nil {
			s.endLateDaemons()
		}
	}
	if ld != nil {
		ld.Close()
	}
}

func (s *AppState) bootstrap() {
	if s.opts.Host != nil {
		s.ConnectHost(*s.opts.Host)
		return
	}
	s.ConnectHost(HostEntry{ID: "local", Name: "Local", IsLocal: true})
}

// localDaemonURL is the address of this computer's daemon, which it starts first when the app runs its own; a start that failed runs again for the next dial. Dials that overlap start one daemon, and one that is no longer wanted starts none and gets "".
func (s *AppState) localDaemonURL(seq uint64) (string, error) {
	if s.opts.DaemonURL != "" {
		return s.opts.DaemonURL, nil
	}
	if s.opts.AutoStartLocal && localdaemon.Supported() {
		s.launchMu.Lock()
		defer s.launchMu.Unlock()
		if s.launchedURL == "" && s.dialing(seq) {
			launched, err := s.launchLocalDaemon(true)
			if err != nil {
				errtrack.Failure("local daemon did not start", err)
				return "", err
			}
			s.launchedURL = launched
		}
		return s.launchedURL, nil
	}
	if localdaemon.Supported() {
		// Only a further window gets here, when the first one had no address to hand on. The usual port is no guess to make: a test that names no address would work on the daemon of whoever runs it.
		if s.opts.FurtherWindow {
			if url := localdaemon.Running(s.opts.LocalHomeDir); url != "" {
				return url, nil
			}
		}
		return "", errNoLocalDaemon
	}
	return nonEmptyString(sameOriginDaemonURL(), "ws://127.0.0.1:6767/ws"), nil
}

var errNoLocalDaemon = errors.New("no daemon is running on this computer")

// dialing reports whether dial seq is still the last one asked for.
func (s *AppState) dialing(seq uint64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.closed && s.reconnectSeq == seq
}

func (s *AppState) Client() *client.Client {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.client
}

// askedClient is Client for what the user asked for on a form or a button, which nothing would answer without a connection: then it says so (UI goroutine).
func (s *AppState) askedClient() *client.Client {
	cl := s.Client()
	if cl == nil {
		s.NotifyError(locales.DaemonNotConnected(s.Scope))
	}
	return cl
}

// offline is the error of a request that cannot be sent for want of a connection, in the language of the user (UI goroutine).
func (s *AppState) offline() error { return errors.New(locales.DaemonNotConnected(s.Scope)) }

// HostClient is the connection to the host hostID, or nil while the app has none to it.
func (s *AppState) HostClient(hostID string) *client.Client {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.client == nil || s.clientHostID != hostID {
		return nil
	}
	return s.client
}

// WaitClient waits up to timeout for an active daemon client connection (used by goroutine actions invoked during startup).
func (s *AppState) WaitClient(timeout time.Duration) *client.Client {
	deadline := time.Now().Add(timeout)
	for {
		if cl := s.Client(); cl != nil {
			return cl
		}
		if time.Now().After(deadline) {
			return nil
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// connectionHostsMatch reports whether two entries describe the same connection. Local hosts may have an empty URL before their daemon is resolved, so that field is ignored when either side is empty. When one side omits ServerID, it matches only if the non-empty side matches liveServerID.
func connectionHostsMatch(current, requested HostEntry, liveServerID string) bool {
	if current.ID != requested.ID || current.IsLocal != requested.IsLocal || current.Via != requested.Via || current.TunnelPassword != requested.TunnelPassword {
		return false
	}
	if current.ServerID != requested.ServerID {
		if current.ServerID != "" && requested.ServerID != "" {
			return false
		}
		if other := cmp.Or(current.ServerID, requested.ServerID); liveServerID == "" || other != liveServerID {
			return false
		}
	}
	if current.IsLocal && (current.URL == "" || requested.URL == "") {
		return true
	}
	return hostKey(current) == hostKey(requested)
}

// canReuseHost reports whether a request can keep the live client or in-flight dial instead of starting another dial. It asks the client and not the state on screen, as dials are asked for on goroutines of their own.
func (s *AppState) canReuseHost(host HostEntry) bool {
	s.mu.Lock()
	cl, current, repairing := s.client, s.clientHost, s.repairing
	dialing, dialingSeq, reconnectSeq, retrySeq := s.dialingHost, s.dialingSeq, s.reconnectSeq, s.retrySeq
	issued := s.issuedTokens[host.ID]
	s.mu.Unlock()
	if repairing != nil {
		return false
	}
	norm := func(h HostEntry) HostEntry {
		if issued != "" && h.ID == host.ID && (h.Token == "" || strings.HasPrefix(h.Token, protocol.InvitationTokenPrefix)) {
			h.Token = issued
		}
		return h
	}
	requested := norm(host)
	if cl != nil && cl.Connected() {
		liveServerID := cl.ServerInfo().ServerID
		if connectionHostsMatch(norm(current), requested, liveServerID) {
			return true
		}
		// A session link can describe the same daemon through a different host entry. The live server identity is authoritative in that case.
		return current.ID != requested.ID && requested.ServerID != "" && requested.ServerID == liveServerID
	}
	if dialingSeq != 0 && dialingSeq == reconnectSeq && retrySeq != reconnectSeq {
		return connectionHostsMatch(norm(dialing), requested, "")
	}
	return false
}

// ConnectHost connects to the given daemon host (over the embedded Tailscale node with Noise NK encryption when it was paired that way) and hydrates initial state, automatically reconnecting with jittered exponential backoff on drop.
func (s *AppState) ConnectHost(host HostEntry) {
	if s.canReuseHost(host) {
		return
	}
	// After a safe start the first computer the user picks brings the network up.
	s.resumeTailnet()
	s.connectHostAttempt(host, 0)
}

func (s *AppState) connectHostAttempt(host HostEntry, attempt int) {
	s.dialHost(host, attempt, 0)
}

// dialHost is connectHostAttempt for the next try after dial after, which is dropped once another dial was asked for; 0 is a dial of its own.
func (s *AppState) dialHost(host HostEntry, attempt int, after uint64) {
	s.mu.Lock()
	if s.closed || after != 0 && s.reconnectSeq != after {
		s.mu.Unlock()
		return
	}
	s.reconnectSeq++
	seq := s.reconnectSeq
	s.dialInBG = s.inBG.Load()
	if s.repairing != nil && *s.repairing != host {
		s.repairing = nil
	}
	old := s.client
	s.client = nil
	s.clientHost = HostEntry{}
	s.dialingHost = host
	s.dialingSeq = seq
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		if s.reconnectSeq == seq {
			s.dialInBG = false
		}
		if s.dialingSeq == seq {
			s.dialingHost = HostEntry{}
			s.dialingSeq = 0
		}
		s.mu.Unlock()
	}()
	if old != nil {
		_ = old.Close()
	}

	// Pick up a changed local listen address after an out-of-band CLI swap/restart.
	if host.IsLocal && host.URL != "" && s.opts.DaemonURL == "" && attempt > 0 {
		if fresh := localdaemon.Running(s.DaemonHome()); fresh != "" && fresh != host.URL {
			host.URL = fresh
			s.Scope.Post(func() {
				hosts := append([]HostEntry(nil), s.Hosts.GetUntracked()...)
				if len(hosts) > 0 && hosts[0].ID == "local" {
					hosts[0].URL = fresh
					s.Hosts.Set(hosts)
				}
			})
		}
	}

	shown := host // host.URL is still filled in below, while the interface runs this
	s.Scope.Post(func() {
		// Dials run on their own goroutines, so an older one can get here after the one that replaced it.
		if seq < s.shownDial {
			return
		}
		switching := s.ActiveHostID.GetUntracked() != shown.ID
		if switching {
			if _, saved := s.savedHost(shown.ID); saved {
				// The app is on its own way again.
				s.entries.host, s.entries.paired = HostEntry{}, ""
			}
		}
		s.Scope.Batch(func() {
			if switching {
				s.switchingOnline = s.isHostKnownOnline(shown)
				s.ConnHelp.Set("")
				s.ConnError.Set("")
				s.RefusedHostID.Set("")
				s.Home.directoryReady.Set(false)
				s.Home.answered.Set(false)
				s.swapHostLists(shown.ID)
				s.StudioCompany.reset()
				s.clearHostChoices()
				s.hostAhead.Set(0)
				s.leaveSSHJoin()
				s.ActiveHostID.Set(shown.ID)
				s.SyncBackgroundHosts()
			}
			s.PairingOffer.Set(nil)
			s.PairingLink.Set("")
			s.dialed.Set(shown)
			s.shownDial = seq
			s.connStopped = false
			if attempt == 0 {
				s.sshJoinDialing(host.ID)
			}
			// While the app keeps trying by itself, a failure stays on screen with its reason until the host answers.
			if attempt == 0 || s.ConnStatus.GetUntracked() != "error" {
				s.ConnStatus.Set("connecting")
			}
		})
	})

	if host.IsLocal && host.URL == "" {
		url, err := s.localDaemonURL(seq)
		if err != nil {
			s.Scope.Post(func() { s.connFailed(seq, "", err.Error(), attempt, false) })
			return
		}
		if url != "" {
			s.Scope.Post(func() {
				hosts := append([]HostEntry(nil), s.Hosts.GetUntracked()...)
				if len(hosts) > 0 && hosts[0].ID == "local" {
					hosts[0].URL = url
					s.Hosts.Set(hosts)
				}
			})
		}
		if !s.dialing(seq) {
			return
		}
		host.URL = url
	}

	dialURL, dialErr := s.resolveDialURL(host)
	if dialErr != nil {
		s.Scope.Post(func() {
			if errors.Is(dialErr, errHostNeedsPairing) {
				help := locales.ConnRelayRemoved(s.Scope, host.Name)
				s.connFailed(seq, help, help, attempt, false)
				return
			}
			s.connFailed(seq, "", dialReason(dialErr), attempt, false)
			if s.shownDial == seq {
				s.sshJoinFailed(host, "", dialErr, dialErr)
			}
		})
		return
	}
	lan := lanHost(dialURL)
	if host.sealed() && lan == "" {
		for _, way := range s.waysTo(host, false) {
			lan = cmp.Or(lan, lanHost(way.Name))
		}
	}
	// A computer with other ways is dialed at once, and only its way over the local network waits for the access (overLAN).
	onlyLAN := lan != "" && (!host.sealed() || len(s.waysTo(host, true)) == 0)
	if onlyLAN && !s.localNetworkAllowed(context.Background(), lanOnlyWait) {
		s.Scope.Post(func() {
			s.RefusedHostID.Set("")
			help := locales.ConnLocalNetworkDenied(s.Scope, lan)
			s.connFailed(seq, help, help, attempt, true)
		})
		s.scheduleReconnect(host, seq, attempt+1)
		return
	}

	cl := s.newHostClient(host, dialURL, s.dialerFor(host), func(err error) {
		s.handleHostDisconnect(host, seq, err)
	})

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	err := cl.Connect(ctx)
	cancel()
	s.upgradeHost(host, cl, err)
	if err != nil {
		var mismatch *protocol.ProtocolMismatchError
		refusedID := ""
		refused := !errors.As(err, &mismatch) && helloRefused(err)
		if !host.IsLocal && host.Transport != HostTransportSSH && refused {
			refusedID = host.ID
		}
		// The computer keeps the pairing it had when it does not take the new code, and an SSH host the password it had.
		restore := (refusedID != "" || host.Transport == HostTransportSSH && refused) && s.abandonPairing(host, seq)
		cause := s.sshFailure(host, err)
		stop := dialNeedsUser(host, err, cause)
		s.Scope.Post(func() {
			if s.shownDial != seq {
				return
			}
			help := cmp.Or(s.protocolHelp(host, err), s.hostNameHelp(err), s.sshHelp(host, cause), s.anyTLSHelp(host, cause))
			s.connFailed(seq, help, dialReason(cause), attempt, !stop)
			s.RefusedHostID.Set(refusedID)
			if refusedID != "" && !restore {
				s.PhoneCopy.forget(refusedID)
			}
			if refusedID != "" {
				s.pairedByLink = ""
			}
			s.sshJoinFailed(host, help, err, cause)
			s.offerSSHSetup(host)
			if !refused && entryGivesUp(attempt, err) {
				s.enterElsewhere(host)
			}
			if saved, ok := s.savedHost(host.ID); restore && ok && saved != host {
				go s.ConnectHost(saved)
			}
		})
		if !restore && !stop {
			s.scheduleReconnect(host, seq, attempt+1)
		}
		return
	}
	s.subscribeSessionEvents(cl)

	s.mu.Lock()
	if s.closed || s.reconnectSeq != seq {
		s.mu.Unlock()
		_ = cl.Close()
		return
	}
	if issued := s.issuedTokens[host.ID]; issued != "" {
		host.Token = issued
	}
	s.client = cl
	s.clientHostID = host.ID
	s.clientHost = host
	s.dialInBG = false
	s.mu.Unlock()
	s.Browser.registerBrowserHost(cl)
	// Do not wait for the periodic presence loop: the daemon should know this device is back on the first connection.
	s.writeHeartbeat()

	// Before the connected status lets a waiting daemon update go ahead, find out whether it still applies to the daemon that answers now.
	var ld *localdaemon.Handle
	if host.IsLocal {
		if h := s.localHandle(); h != nil && h.Refresh() == nil {
			ld = h
		}
	}
	s.Scope.Post(func() {
		s.commitHostConnect(host, cl, seq)
	})
	if host.IsLocal {
		if ld != nil {
			mode, pid, current := string(ld.Mode()), ld.PID(), ld.PendingUpdate() == nil
			s.Scope.Post(func() {
				s.Lifecycle.Mode.Set(mode)
				s.Lifecycle.PID.Set(pid)
				if up := s.Lifecycle.Updates.Current.GetUntracked(); current && up.release == nil && up.Phase == UpdateWaiting {
					s.Lifecycle.Updates.Current.Set(DaemonUpdate{})
				}
			})
		}
		s.RefreshDaemonStatus()
	}
	s.sendHeartbeat()
	s.RefreshAll()
	s.afterHostConnected(cl)
}

// newHostClient constructs a daemon client for the active host with all domain event handlers wired to s.
func (s *AppState) newHostClient(host HostEntry, dialURL string, dialer func(context.Context) (relay.Transport, error), onDisconnect func(error)) *client.Client {
	// What the host still sent when the app left it is not put among the lists of the next one.
	onHost := func(fn func()) {
		s.Scope.Post(func() {
			if s.ActiveHostID.GetUntracked() == host.ID {
				fn()
			}
		})
	}
	var cl *client.Client
	cl = client.New(client.Options{
		URL:        dialURL,
		ClientType: protocol.ClientDesktop,
		AuthToken:  s.authTokenFor(host, dialURL),
		Dialer:     dialer,
		ClientName: deviceName(),
		Platform:   runtime.GOOS,
		Language:   s.shownLanguage,
	}, client.EventHandlers{
		OnEvent: func(sm protocol.SessionMessage) {
			switch sm.Type {
			case protocol.MsgSessionPreferencesEvent:
				var prefs protocol.SessionPreferences
				if unmarshalJSON(sm.Data, &prefs) == nil {
					s.Scope.Post(func() { s.Chat.receivePreferences(cl, prefs) })
				}
			case protocol.MsgProviderSettingsChanged:
				s.Scope.Post(func() {
					if s.Client() == cl {
						s.refreshProviderSettings(cl)
					}
				})
			default:
				s.handleHostExtEventFrom(cl, sm)
			}
		},
		OnServerInfo: func(info protocol.ServerInfoPayload) {
			s.adoptIssuedCredential(host, info.IssuedCredential)
			s.noteAddresses(host, info.Addresses)
			onHost(func() {
				s.ServerInfo.Set(info)
				s.noteAnswered(host.ID, info.ServerID)
				// A pairing may know no more than an address or the ID of a container, and the fleet has a better name than most systems.
				if named := s.nameHost(host, info); named.Name != host.Name {
					host.Name = named.Name
					s.dialed.Set(host)
				}
				s.PhoneCopy.admitted(host.ID, info.Access)
			})
		},
		OnAccess: func(info protocol.ServerInfoPayload) {
			onHost(func() {
				s.ServerInfo.Set(info)
				s.PhoneCopy.admitted(host.ID, info.Access)
			})
		},
		OnProjectUpdate: func(p protocol.Project) {
			s.Scope.Post(func() { s.upsertProject(p) })
		},
		OnWorkspaceUpdate: func(w protocol.Workspace) {
			onHost(func() {
				s.upsertWorkspace(w)
				s.refreshSelectedWorkspaceRecovery(w.ID)
			})
		},
		OnWorkspaceSetupProgress: func(ev protocol.WorkspaceSetupProgress) {
			s.Scope.Post(func() { s.setWorkspaceSetup(ev.WorkspaceID, ev.WorkspaceSetupSnapshot) })
		},
		OnLabelUpdate: func(l protocol.WorkspaceLabel) {
			onHost(func() { s.upsertLabel(l) })
		},
		OnSessionUpdate: func(a protocol.SessionSnapshot) {
			onHost(func() {
				s.noteHostClock(a)
				s.upsertSession(a)
			})
		},
		OnSessionDeleted: func(id string) {
			s.Scope.Post(func() { s.removeSession(id) })
		},
		OnStreamEvent: func(ev protocol.SessionStreamEvent) {
			s.Scope.Post(func() { s.applyStreamEvent(ev) })
		},
		OnTerminalUpdate: func(ti protocol.TerminalInfo) {
			s.Scope.Post(func() {
				if s.ActiveHostID.GetUntracked() != host.ID {
					return
				}
				s.noteWaitingTerminal(ti)
				switch {
				case ti.Active:
					s.upsertTerminal(ti)
				default:
					s.terminalEnded(ti)
				}
			})
		},
		OnScriptUpdate: func(st protocol.ScriptStatus) {
			s.Scope.Post(func() {
				if s.ActiveHostID.GetUntracked() == host.ID {
					s.noteScriptRun(st)
					s.upsertScript(st)
				}
			})
		},
		OnScheduleUpdate: func(sc protocol.Schedule) {
			onHost(func() { s.upsertSchedule(sc) })
		},
		OnCheckoutStatus: func(cwd string, status protocol.CheckoutStatus) {
			s.Scope.Post(func() {
				s.noteCheckoutStatus(cwd, status)
				s.noteFolderRepository(cwd, status)
				ws, folder := s.GitWorkspace(), s.SelectedWorkspace()
				if ws == nil {
					return
				}
				if filepath.Clean(ws.Cwd) == filepath.Clean(cwd) {
					// A chosen repository that stopped being one is not shown as a folder without git: the refresh finds out and goes back to the list.
					if s.ActiveRepository() == "" || isChosenRepository(s.ActiveRepository(), status) {
						s.setCheckoutStatus(status)
					}
					s.RefreshWorkspaceSurface(ws.ID, ws.Cwd, ws.BaseBranch)
				} else if filepath.Clean(folder.Cwd) == filepath.Clean(cwd) || slices.Contains(folder.ExtraDirs, cwd) {
					// The files, the scripts and the list of repositories are the folder's.
					s.RefreshWorkspaceSurface(ws.ID, ws.Cwd, ws.BaseBranch)
				}
			})
		},
		OnWorkflowUpdate: func(run protocol.WorkflowRun) {
			s.Scope.Post(func() { s.UpsertWorkflowRun(run) })
		},
		OnFileUpdate: func(ev protocol.FileUpdatePayload) {
			s.Scope.Post(func() { s.applyFileUpdate(ev) })
		},
		OnUsageUpdate: func(snap protocol.UsageSnapshot) {
			s.Scope.Post(func() {
				if s.Client() == cl {
					s.UpsertUsageSnapshot(snap)
				}
			})
		},
		OnBotChanged: func(ev protocol.BotChangedEvent) {
			s.Scope.Post(func() { s.Bots.ApplyBotChanged(ev) })
		},
		OnBotItemChanged: func(item protocol.BotItem) {
			s.Scope.Post(func() { s.Bots.ApplyItemChanged(item) })
		},
		OnBotGroupChanged: func(ev protocol.BotGroupChangedEvent) {
			s.Scope.Post(func() { s.Bots.ApplyGroupChanged(ev) })
		},
		OnBotGroupMessage: func(msg protocol.BotGroupMessage) {
			s.Scope.Post(func() { s.Bots.ApplyGroupMessage(msg) })
		},
		OnBotSuggestionChanged: func(sug protocol.BotSuggestion) {
			s.Scope.Post(func() { s.Bots.ApplySuggestionChanged(sug) })
		},
		OnKilnProgress: func(ev protocol.KilnProgressEvent) {
			s.dispatchKilnProgress(ev)
		},
		OnGoogleWorkConnectDone: func(ev protocol.GoogleWorkConnectDoneEvent) {
			s.dispatchGoogleWorkConnectDone(ev)
		},
		OnProviderAuthChanged: func(ev protocol.ProviderAuthChangedEvent) {
			s.Scope.Post(func() { s.ProviderAuth.ApplyChanged(ev) })
		},
		OnBrowserCommand: func(cmd protocol.BrowserCommand) {
			s.Scope.Post(func() {
				cp := cmd
				s.ActiveBrowserCmd.Set(&cp)
				if cmd.Action == "navigate" && cmd.URL != "" {
					s.BrowserURL.Set(cmd.URL)
					s.ShowPane(PaneBrowser)
				}
			})
		},
		OnCreationUpdate: func(snap protocol.CreationSnapshot) {
			s.Scope.Post(func() { s.applyCreationUpdate(snap) })
		},
		OnPlacementUpdate: func(up protocol.PlacementUpdate) {
			s.Scope.Post(func() {
				if s.Home != nil {
					s.Home.placing(up.IdempotencyKey, up.Message)
				}
			})
		},
		OnSessionAttention: func(ev protocol.SessionAttentionEvent) {
			s.Scope.Post(func() { s.handleSessionAttention(ev) })
		},
		OnTerminalAttention: func(ev protocol.TerminalAttentionEvent) {
			s.Scope.Post(func() {
				s.onTerminalAttention(ev)
				s.handleTerminalAttention(ev)
			})
		},
		OnAutomationAttention: func(ev protocol.AutomationAttentionEvent) {
			onHost(func() { s.handleAutomationAttention(ev) })
		},
		OnPluginsChanged: func(list []protocol.PluginManifest) {
			s.Scope.Post(func() {
				s.pluginPushes++
				s.Plugins.Set(list)
			})
		},
		OnPluginNotification: func(n protocol.PluginNotification) {
			s.Scope.Post(func() { s.Toasts.Show(ui.ToastContent{Title: n.Title, Description: n.Body}) })
		},
		OnBrowserAutomation: func(req protocol.BrowserAutomationRequest) {
			s.Scope.Post(func() { s.Browser.handleAutomation(req) })
		},
		OnDisconnect: onDisconnect,
	})
	return cl
}

func (s *AppState) handleHostDisconnect(host HostEntry, seq uint64, err error) {
	s.Scope.Post(func() {
		// The host the app leaves hangs up after the next one is dialed.
		if s.shownDial != seq {
			return
		}
		s.ConnStatus.Set("disconnected")
		if err != nil {
			s.ConnError.Set(err.Error())
		}
	})
	s.scheduleReconnect(host, seq, 1)
}

func (s *AppState) commitHostConnect(host HostEntry, cl *client.Client, seq uint64) {
	if s.Client() != cl {
		return
	}
	if seq > s.shownDial {
		s.shownDial = seq
	}
	s.connStopped = false
	// A computer that is only linked to another one is not saved, so the next start could not dial it.
	if _, saved := s.savedHost(host.ID); saved && s.lastHost != nil && !host.IsLocal && s.lastHost.GetUntracked() != host.ID {
		_ = s.lastHost.Set(host.ID)
	}
	s.newConnection()
	s.Chat.connectPreferences(cl)
	s.ConnStatus.Set("connected")
	s.ConnError.Set("")
	s.ConnHelp.Set("")
	s.RefusedHostID.Set("")
	if s.pairedByLink == host.ID {
		s.pairedByLink = ""
		s.NotifyInfo(locales.HostPairedFromLink(s.Scope))
	}
	s.ConnGen.Set(s.ConnGen.GetUntracked() + 1)
	s.sshJoinConnected(host.ID)
	s.resubscribeOpenFiles()
	s.loadSelection()
	// From here, as the chats opened on this host are only known once the app has turned to it.
	go s.restoreTimelineSync(cl)
}

// replaceHost connects over an already-dialed replacement transport and swaps it into place without dropping ConnStatus through "connecting" or "disconnected".
func (s *AppState) replaceHost(host HostEntry, old *client.Client, transport relay.Transport, answered <-chan struct{}) {
	dialURL, err := s.resolveDialURL(host)
	if err != nil {
		_ = transport.Close(1000, "not needed")
		return
	}
	var swapMu sync.Mutex
	var swapped, dropped bool
	var newSeq uint64
	dialed := false
	cl := s.newHostClient(host, dialURL, func(context.Context) (relay.Transport, error) {
		if dialed {
			return nil, errors.New("replacement transport already used")
		}
		dialed = true
		return transport, nil
	}, func(err error) {
		swapMu.Lock()
		if !swapped {
			dropped = true
			swapMu.Unlock()
			return
		}
		seq := newSeq
		swapMu.Unlock()
		s.handleHostDisconnect(host, seq, err)
	})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	err = cl.Connect(ctx)
	cancel()
	if err != nil {
		_ = cl.Close()
		return
	}
	s.upgradeHost(host, cl, nil)
	s.subscribeSessionEvents(cl)
	select {
	case <-answered:
		_ = cl.Close()
		return
	default:
	}

	s.mu.Lock()
	swapMu.Lock()
	if s.closed || s.client != old || s.clientHostID != host.ID || dropped {
		swapMu.Unlock()
		s.mu.Unlock()
		_ = cl.Close()
		return
	}
	s.reconnectSeq++
	newSeq = s.reconnectSeq
	swapped = true
	if issued := s.issuedTokens[host.ID]; issued != "" {
		host.Token = issued
	}
	s.client = cl
	s.clientHostID = host.ID
	s.clientHost = host
	s.retrySeq = 0
	s.dialInBG = false
	s.mu.Unlock()
	// Enqueue the UI commit before releasing swapMu so shownDial is updated to newSeq before any OnDisconnect from cl can observe it.
	s.Scope.Post(func() {
		if s.Client() != cl {
			return
		}
		s.ConnLog.add(s.Scope.WallTime(), "replaced connection")
		s.commitHostConnect(host, cl, newSeq)
	})
	swapMu.Unlock()

	_ = old.Close()
	s.Browser.registerBrowserHost(cl)
	s.writeHeartbeat()
	s.sendHeartbeat()
	s.RefreshAll()
	s.afterHostConnected(cl)
}

func (s *AppState) scheduleReconnect(host HostEntry, seq uint64, attempt int) {
	maxBackoff := 15 * time.Second
	if host.IsLocal || host.ID == "local" {
		maxBackoff = 5 * time.Second
	}
	var delay time.Duration
	if attempt != 1 || !s.justResumedWall() {
		shift := min(max(attempt-1, 0), 4)
		base := time.Duration(1<<shift) * time.Second
		if base > maxBackoff {
			base = maxBackoff
		}
		// Equal jitter in [base/2, base] matching Paseo's reconnect backoff.
		delay = base/2 + time.Duration(rand.Int64N(int64(base/2)+1))
	}
	s.mu.Lock()
	if s.closed || s.reconnectSeq != seq {
		s.mu.Unlock()
		return
	}
	s.retrySeq = max(s.retrySeq, seq)
	s.mu.Unlock()
	if delay == 0 {
		go s.dialHost(host, attempt, seq)
		return
	}
	time.AfterFunc(delay, func() { s.dialHost(host, attempt, seq) })
}

// RefreshAll fetches directory, sessions, providers, commands, schedules, plugins, and config from the connected daemon. It may be called from any goroutine: connection and action goroutines call it, so the signal reads it starts from run on the graph goroutine through Scope.Post.
func (s *AppState) RefreshAll() {
	s.RefreshAllThen(func() {})
}

// RefreshAllThen is RefreshAll, and runs done on the graph goroutine once the daemon has answered or given up, at once while none is connected.
func (s *AppState) RefreshAllThen(done func()) {
	s.Scope.Post(func() { s.refreshAll(done) })
}

func (s *AppState) refreshAll(done func()) {
	cl := s.Client()
	if cl == nil {
		done()
		return
	}
	cmdsOf := s.askCommands()
	at := s.beginRefresh()
	plugSince := s.pluginPushes
	providersSince, providerReads := s.providerPushes, s.providerReads
	s.LoadSessionPRRefs()
	s.resetMissingProjectIcons()
	s.loadRunningScripts(cl)
	s.loadWaitingTerminals(cl)
	s.loadSubagents(cl)
	s.ProviderAuth.Refresh()
	limit := s.directoryLimit
	go func() {
		// What the app cannot do without has its own time each, so that one slow answer does not take it from the others.
		dirCtx, dirCancel := context.WithTimeout(context.Background(), limit)
		projects, sessions, projErr := s.syncDirectory(dirCtx, cl)
		dirCancel()
		agErr := projErr
		wsCtx, wsCancel := context.WithTimeout(context.Background(), limit)
		workspaces, wsErr := cl.ListWorkspaces(wsCtx, true)
		wsCancel()
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		labels, lblErr := cl.ListLabels(ctx)
		provs, provErr := cl.ListProviders(ctx)
		cmds, cmdErr := cl.ListCommandsFor(ctx, cmdsOf.provider, cmdsOf.cwd)
		scheds, schedErr := cl.ListSchedules(ctx)
		plugs, plugErr := cl.ListPlugins(ctx)
		cfg, cfgErr := cl.GetDaemonConfig(ctx)

		s.Scope.Post(func() {
			defer done()
			if s.Client() != cl {
				return
			}
			s.Scope.Batch(func() {
				if projErr == nil && s.projectWrites.land(at.number) {
					s.Projects.Set(mergeListed(projects, s.Projects.GetUntracked(), &s.projectWrites, at.projects, func(p protocol.Project) (string, int64) { return p.ID, p.Sequence }, true))
				}
				if wsErr == nil && s.workspaceWrites.land(at.number) {
					merged := s.mergeWorkspaceSnapshot(workspaces, at.workspaces)
					known := map[string]protocol.Workspace{}
					for _, w := range s.Workspaces.GetUntracked() {
						known[w.ID] = w
					}
					s.Workspaces.Set(merged)
					for _, w := range merged {
						if prev, ok := known[w.ID]; ok {
							s.noteWorktreeRemoval(&prev, w)
						} else {
							s.noteWorktreeRemoval(nil, w)
						}
					}
				}
				s.Home.answered.Set(true)
				if projErr == nil && wsErr == nil {
					s.Home.directoryLoaded()
				}
				if wsErr == nil && agErr == nil {
					s.PhoneCopy.land(s.ActiveHostID.GetUntracked())
				}
				if lblErr == nil && s.labelWrites.land(at.number) {
					s.Labels.Set(mergeListed(labels, s.Labels.GetUntracked(), &s.labelWrites, at.labels, func(l protocol.WorkspaceLabel) (string, int64) { return l.ID, l.Sequence }, true))
				}
				if agErr == nil && s.sessionWrites.land(at.number) {
					merged := slices.DeleteFunc(sessions, s.trackVoiceSession)
					s.sessionLists++
					s.Sessions.Set(s.mergeSessionSnapshot(merged, at.sessions))
				}
				if provErr == nil && len(provs) > 0 && providersSince == s.providerPushes {
					s.setProviders(provs, providerReads)
				}
				if cmdErr == nil && s.commandsOf == cmdsOf {
					s.Commands.Set(cmds)
				}
				if schedErr == nil && s.scheduleWrites.land(at.number) {
					s.Schedules.Set(mergeListed(scheds, s.Schedules.GetUntracked(), &s.scheduleWrites, at.schedules, func(sc protocol.Schedule) (string, int64) { return sc.ID, 0 }, false))
				}
				if plugErr == nil && s.pluginPushes == plugSince {
					s.Plugins.Set(plugs)
				}
				if cfgErr == nil && providersSince == s.providerPushes {
					s.applyDaemonConfigRead(cfg)
				}
				// No workspace is selected for the user: without one Home shows (HomeShown), which is where the app lands and where a task dispatched with dispatch.send.stay leaves the user.
			})
			if s.listedFrom != cl && (agErr == nil || wsErr == nil) {
				s.Home.hostLoaded("")
				s.Shell.hostLoaded()
				if agErr == nil && wsErr == nil {
					s.listedFrom = cl
					s.Shell.carryDoneMarks()
				}
			}
			switch {
			case errors.Is(projErr, context.DeadlineExceeded) || errors.Is(wsErr, context.DeadlineExceeded):
				s.retryRefresh(cl)
			case projErr == nil && wsErr == nil:
				s.refreshRetry = refreshRetry{}
			}
			// Messages written while the host was away go out now that the sessions and workspaces their files upload into are known.
			if agErr == nil && wsErr == nil {
				s.Outbox.Flush(s.ActiveHostID.GetUntracked())
			}
			// Rehydrate files, git status, diff, scripts, and terminals for the selected workspace after reconnect.
			if wsErr == nil {
				if wsID := s.SelectedWorkspaceID.GetUntracked(); wsID != "" {
					if ws := s.workspaceByID(wsID); ws != nil {
						s.RefreshWorkspaceSurface(ws.ID, ws.Cwd, ws.BaseBranch)
					}
				}
			}
			if len(s.UsageSnapshots.GetUntracked()) == 0 {
				s.RefreshUsage(false)
			}
		})

		// Load historical sessions, tunnels/hub/profiles, workflows, and usage asynchronously
		// so core UI hydration (providers, workspaces, sessions) completes in milliseconds.
		go func() {
			sctx, scancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer scancel()
			sessions, err := cl.ListProviderSessions(sctx, "")
			if err != nil {
				return
			}
			s.Scope.Post(func() {
				if s.Client() == cl {
					s.ProviderSessions.Set(sessions)
				}
			})
		}()
		s.RefreshTunnelsAndHub()
		s.RefreshWorkflows()
		s.Scope.Post(s.Prompts.Refresh)
		s.Scope.Post(s.LoadRules)
		s.Scope.Post(s.Bots.Refresh)
		s.Scope.Post(s.SharedPages.Refresh)
	}()
}

// refreshRetry is the repeat of a refresh that failed for want of time (UI goroutine).
type refreshRetry struct {
	cl      *client.Client // the connection it is for
	waiting bool
	delay   time.Duration // the wait before the next one
}

// retryRefresh repeats a refresh whose directory or workspaces did not arrive in time, doubling the wait from 1s to 30s while the same connection holds. However many refreshes fail, one repeat waits. A refusal is not repeated, as the daemon would give it again.
func (s *AppState) retryRefresh(cl *client.Client) {
	r := &s.refreshRetry
	if r.cl != cl {
		*r = refreshRetry{cl: cl, delay: time.Second}
	}
	if r.waiting || !cl.Connected() {
		return
	}
	r.waiting = true
	delay := r.delay
	r.delay = min(delay*2, 30*time.Second)
	time.AfterFunc(delay, func() {
		s.Scope.Post(func() {
			// Another refresh may have read everything meanwhile, or the connection was replaced.
			if r.cl != cl || !r.waiting {
				return
			}
			r.waiting = false
			if s.Client() == cl && cl.Connected() {
				s.refreshAll(func() {})
			}
		})
	})
}

// TimelineSignal returns (creating if needed) the reactive timeline slice for a session.
func (s *AppState) TimelineSignal(sessionID string) *core.Signal[[]protocol.TimelineRow] {
	s.mu.Lock()
	defer s.mu.Unlock()
	if sig, ok := s.timelines[sessionID]; ok {
		return sig
	}
	sig := core.NewSignalFunc(s.Scope, []protocol.TimelineRow(nil), nil)
	s.timelines[sessionID] = sig
	return sig
}

// selectedWorkspaceCwdUntracked returns the selected workspace's directory without tracking. Connection goroutines use it: a tracked Get off the UI goroutine subscribes whatever computation the UI is running and corrupts its subscriber lists.
func (s *AppState) selectedWorkspaceCwdUntracked() string {
	id := s.SelectedWorkspaceID.GetUntracked()
	if id == "" {
		return ""
	}
	list := s.Workspaces.GetUntracked()
	if idx := s.wsIdx.findWorkspace(list, id); idx >= 0 {
		return list[idx].Cwd
	}
	return ""
}

// selectedWorkspaceRef returns a read-only pointer into the current Workspaces slice without copying the struct to the heap (tracked). Callers must never mutate the returned struct.
func (s *AppState) selectedWorkspaceRef() *protocol.Workspace {
	id := s.SelectedWorkspaceID.Get()
	if id == "" {
		return nil
	}
	list := s.Workspaces.Get()
	if idx := s.wsIdx.findWorkspace(list, id); idx >= 0 {
		return &list[idx]
	}
	return nil
}

// WorkspaceByID returns workspace id, or nil (tracked). Callers share it and must not write to it.
func (s *AppState) WorkspaceByID(id string) *protocol.Workspace {
	list := s.Workspaces.Get()
	if idx := s.wsIdx.findWorkspace(list, id); idx >= 0 {
		return &list[idx]
	}
	return nil
}

// SelectedWorkspace returns the currently selected workspace (tracked). It stays as it is when the selection or the workspace changes; callers share it and must not write to it.
func (s *AppState) SelectedWorkspace() *protocol.Workspace {
	if s.selectedWorkspace != nil {
		return s.selectedWorkspace.Get()
	}
	if ws := s.selectedWorkspaceRef(); ws != nil {
		cp := *ws
		return &cp
	}
	return nil
}

// SelectedSession returns the currently selected session (tracked). It stays as it is when the selection or the session changes; callers share it and must not write to it.
func (s *AppState) SelectedSession() *protocol.SessionSnapshot {
	if s.selectedSession != nil {
		return s.selectedSession.Get()
	}
	id := s.SelectedSessionID.Get()
	if id == "" {
		return nil
	}
	list := s.Sessions.Get()
	if idx := s.sessionIdx.findSession(list, id); idx >= 0 {
		cp := list[idx]
		return &cp
	}
	return nil
}

// ForEachWorkspaceSession visits every session in workspaceID in slice order via the indexed session tree (tracked).
func (s *AppState) ForEachWorkspaceSession(workspaceID string, fn func(*protocol.SessionSnapshot)) {
	if workspaceID == "" {
		return
	}
	if s.sessionTree != nil {
		ix := s.sessionTree.Get()
		sp, ok := ix.wsSpan[workspaceID]
		if !ok {
			return
		}
		for idx := sp.head; idx >= 0; idx = ix.wsNext[idx] {
			fn(&ix.sessions[idx])
		}
		return
	}
	sessions := s.Sessions.Get()
	for i := range sessions {
		if sessions[i].WorkspaceID == workspaceID {
			fn(&sessions[i])
		}
	}
}

// SelectedSessionArchived reports whether the session on screen is archived (tracked). Its workspace's own notice says it for a session archived along with that.
func (s *AppState) SelectedSessionArchived() bool {
	a := s.SelectedSession()
	if a == nil || !a.Archived {
		return false
	}
	ws := s.SelectedWorkspace()
	return ws == nil || !ws.Archived
}

// WorkspaceChoice names w in a list of workspaces of several projects, where the title alone is often just "main" (tracked).
func (s *AppState) WorkspaceChoice(w protocol.Workspace) string {
	name := cmp.Or(w.Title, w.Branch, w.Cwd)
	if project := s.ProjectName(w.ProjectID); project != "" && !strings.Contains(name, project) {
		return project + " · " + name
	}
	return name
}

// ProjectSchedules returns the schedules that run in project id: in one of its workspaces, or, as those made with the command line, just in its folder (tracked).
func (s *AppState) ProjectSchedules(id string) []protocol.Schedule {
	var out []protocol.Schedule
	workspaces, projects := s.Workspaces.Get(), s.Projects.Get()
	for _, sc := range s.Schedules.Get() {
		if slices.ContainsFunc(workspaces, func(w protocol.Workspace) bool {
			return w.ProjectID == id && (w.ID == sc.WorkspaceID || sc.WorkspaceID == "" && sc.Cwd != "" && w.Cwd == sc.Cwd)
		}) || sc.WorkspaceID == "" && sc.Cwd != "" && slices.ContainsFunc(projects, func(p protocol.Project) bool { return p.ID == id && p.Path == sc.Cwd }) {
			out = append(out, sc)
		}
	}
	return out
}

// ProjectName returns the name of project id on the active host, "" for none (tracked).
func (s *AppState) ProjectName(id string) string {
	if id == "" {
		return ""
	}
	if _, p, ok := s.elsewhere(id); ok {
		return p.Name
	}
	if s.projectNames != nil {
		return s.projectNames.Get()[id]
	}
	projects := s.Projects.Get()
	for i := range projects {
		if projects[i].ID == id {
			return projects[i].Name
		}
	}
	return ""
}

// ChildSessionsOf returns the non-archived, non-side-chat sessions whose ParentSessionID equals parentID (tracked).
func (s *AppState) ChildSessionsOf(parentID string) []protocol.SessionSnapshot {
	if parentID == "" {
		return nil
	}
	if s.sessionTree != nil {
		ix := s.sessionTree.Get()
		sp, ok := ix.childSpan[parentID]
		if !ok {
			return nil
		}
		var out []protocol.SessionSnapshot
		for idx := sp.head; idx >= 0; idx = ix.childNext[idx] {
			a := &ix.sessions[idx]
			if !a.Archived && a.SideChatOf == "" {
				out = append(out, *a)
			}
		}
		return out
	}
	sessions := s.Sessions.Get()
	var out []protocol.SessionSnapshot
	for i := range sessions {
		a := &sessions[i]
		if a.ParentSessionID == parentID && !a.Archived && a.SideChatOf == "" {
			out = append(out, *a)
		}
	}
	return out
}

// TimelineStreamCounters reports the latest streaming mutation counters for sessionID when rows matches the last applyStreamEvent slice header.
func (s *AppState) TimelineStreamCounters(sessionID string, rows []protocol.TimelineRow) (applySeq, promptSeq, todoSeq uint64, ok bool) {
	meta := s.timelineMeta[sessionID]
	if meta == nil || meta.slicePtr != sliceHead(rows) || meta.sliceLen != len(rows) {
		return 0, 0, 0, false
	}
	return meta.applySeq, meta.promptSeq, meta.todoSeq, true
}

// TimelinePageCounter reports the latest streaming mutation and page-tool counters for sessionID when rows matches the last applyStreamEvent slice header.
func (s *AppState) TimelinePageCounter(sessionID string, rows []protocol.TimelineRow) (applySeq, pageSeq uint64, ok bool) {
	meta := s.timelineMeta[sessionID]
	if meta == nil || meta.slicePtr != sliceHead(rows) || meta.sliceLen != len(rows) {
		return 0, 0, false
	}
	return meta.applySeq, meta.pageSeq, true
}

// ActiveHostName names the active host: a paired or hub host by its readable name, the local daemon as Local (tracked).
func (s *AppState) ActiveHostName() string {
	id := s.ActiveHostID.Get()
	for _, h := range s.Hosts.Get() {
		if h.ID == id {
			return cmp.Or(ReadableHostName(h.Name, h.URL), h.Name, h.ID)
		}
	}
	// One that is not saved: another computer passes the app on to it, or the app enters by it in place of its own.
	if h := s.dialed.Get(); h.ID == id && (h.Name != "" || h.URL != "") {
		return cmp.Or(ReadableHostName(h.Name, h.URL), h.Name)
	}
	for _, h := range s.HubHosts.Get() {
		if h.ID == id {
			return cmp.Or(ReadableHostName(h.Name, h.URL), h.Name, h.ID)
		}
	}
	return locales.HostLocal(s.Scope)
}

// SelectWorkspace switches active workspace and loads its sessions, files, git status/diff, commits, scripts, and terminals.
func (s *AppState) SelectWorkspace(wsID string) {
	prevWS := s.SelectedWorkspaceID.GetUntracked()
	var ws protocol.Workspace
	var hasWS bool
	var foundSession string

	s.Scope.Batch(func() {
		if s.Shell != nil && s.SinglePane.GetUntracked() {
			if pages := s.Shell.Pages; pages != nil {
				pages.LeaveOverlays()
			}
			s.ActivePane.Set(PaneChat)
		}
		s.SelectedWorkspaceID.Set(wsID)
		s.TrackWorkspaceTab(wsID)
		s.ActiveNav.Set(NavWorkspace)

		if prevWS != wsID {
			s.swapWorkspaceSession(prevWS, wsID)
		}

		wsList := s.Workspaces.GetUntracked()
		if idx := s.wsIdx.findWorkspace(wsList, wsID); idx >= 0 {
			ws = wsList[idx]
			hasWS = true
		}
		if !hasWS {
			return
		}

		// Pick a session in this workspace if available.
		if preferred := s.Shell.preferredSession(wsID); preferred != "" {
			foundSession = preferred
		} else if s.wsSessionSummary != nil {
			idx := core.Untracked(s.Scope, s.wsSessionSummary.Get).idx
			if st, ok := idx.byWS[wsID]; ok && st.firstLiveIdx >= 0 && st.firstLiveIdx < len(idx.sessions) {
				foundSession = idx.sessions[st.firstLiveIdx].ID
			}
		} else {
			for _, a := range s.Sessions.GetUntracked() {
				if a.WorkspaceID == wsID && !a.Archived {
					foundSession = a.ID
					break
				}
			}
		}
		if s.Workbench() && s.closedSessionTabs.GetUntracked()[s.tabKey(foundSession)] {
			foundSession = ""
			for _, a := range s.Sessions.GetUntracked() {
				if a.WorkspaceID == wsID && !a.Archived && a.SideChatOf == "" && !s.closedSessionTabs.GetUntracked()[s.tabKey(a.ID)] {
					foundSession = a.ID
					break
				}
			}
		}
		s.showSession(foundSession)
		if foundSession == "" && prevWS != wsID && !s.resumeDraft(s.Shell.keptDraft(wsID)) {
			s.setUpDraft()
		}
	})
	if !hasWS {
		return
	}
	if foundSession != "" {
		s.LoadTimeline(foundSession)
	}
	s.RefreshWorkspaceSurface(ws.ID, ws.Cwd, ws.BaseBranch)
	s.RefreshWorkspaceEnv(ws.ID)
	s.RefreshComposerCommands()
	s.loadSkills()
	s.Prompts.Refresh()
	s.RefreshWorkspaceLifecycle(ws.ID)
}

// loadSelection reads what SelectWorkspace could not while the host was away: a workspace can be opened from the lists kept of a host that does not answer yet. refreshAll reads the rest.
func (s *AppState) loadSelection() {
	id := s.SelectedWorkspaceID.GetUntracked()
	if id == "" {
		return
	}
	s.RefreshWorkspaceEnv(id)
	s.RefreshWorkspaceLifecycle(id)
	s.Shell.resumeRestore(id)
}

// swapWorkspaceSession keeps what workspace prev shows and brings back what workspace next showed, "" for none.
func (s *AppState) swapWorkspaceSession(prev, next string) {
	s.Shell.saveWorkspaceSession(prev)
	// Clear workspace-scoped UI state so previous workspace files/diffs/comments/terminals never leak.
	if openFiles := s.OpenFiles.GetUntracked(); len(openFiles) > 0 {
		s.unsubscribeOpenFiles(openFiles)
		s.OpenFiles.Set(nil)
	}
	s.OpenFilePath.Set("")
	s.OpenFileContent.Set("")
	s.OpenFileOriginal.Set("")
	s.SelectedDiffPath.Set("")
	if len(s.WorkspaceScripts.GetUntracked()) > 0 {
		s.WorkspaceScripts.Set(nil)
	}
	s.ScriptsError.Set("")
	if len(s.Terminals.GetUntracked()) > 0 {
		s.Terminals.Set(nil)
	}
	s.ActiveTerminalID.Set("")
	if len(s.WorkspaceEnv.GetUntracked()) > 0 {
		s.WorkspaceEnv.Set(map[string]string{})
	}
	s.WorkspaceEnvUnused.Set(nil)
	if len(s.WorkspaceSecrets.GetUntracked()) > 0 {
		s.WorkspaceSecrets.Set(nil)
	}
	s.forgetIssues(TaskSourceForge)
	if len(s.WorkspaceFiles.GetUntracked()) > 0 {
		s.WorkspaceFiles.Set(nil)
	}
	if s.CheckoutStatus.GetUntracked() != nil {
		s.CheckoutStatus.Set(nil)
	}
	if s.FolderRepositories.GetUntracked().Cwd != "" {
		s.FolderRepositories.Set(protocol.FolderRepositories{})
	}
	if len(s.GitBranches.GetUntracked()) > 0 {
		s.GitBranches.Set(nil)
	}
	s.DiffReview.clear()
	s.GitHistory.clear()
	s.Shell.restoreWorkspaceSession(next)
}

// leaveWorkspace closes the selected workspace, which shows as it was left when it is opened again.
func (s *AppState) leaveWorkspace() {
	s.Scope.Batch(func() {
		if prev := s.SelectedWorkspaceID.GetUntracked(); prev != "" {
			s.SelectedWorkspaceID.Set("")
			s.swapWorkspaceSession(prev, "")
		}
		s.SelectedSessionID.Set("")
	})
}

// SelectSession switches to a specific session and fetches its authoritative timeline.
func (s *AppState) SelectSession(sessionID string) {
	provider := s.ComposerProvider.GetUntracked()
	s.Scope.Batch(func() { s.showSession(sessionID) })
	if sessionID != "" {
		s.LoadTimeline(sessionID)
	}
	if s.ComposerProvider.GetUntracked() != provider {
		s.RefreshComposerCommands()
	}
}

// showSession selects a session and gives the composer its settings.
func (s *AppState) showSession(sessionID string) {
	if s.Workbench() {
		s.reopenSessionTab(sessionID)
	}
	s.SelectedSessionID.Set(sessionID)
	if sessionID == "" {
		return
	}
	s.SelectedProfileID.Set("")
	s.draftChosen = false
	s.modeChosen = false
	list := s.Sessions.GetUntracked()
	idx := s.sessionIdx.findSession(list, sessionID)
	if idx < 0 {
		return
	}
	a := list[idx]
	if a.Provider != s.ComposerProvider.GetUntracked() {
		// What was chosen for another provider says nothing about this one.
		s.ComposerModel.Set("")
		s.ComposerMode.Set("default")
		s.ComposerThinking.Set("medium")
	}
	s.ComposerProvider.Set(a.Provider)
	if a.Model != "" {
		s.ComposerModel.Set(a.Model)
	}
	if a.Mode != "" {
		s.ComposerMode.Set(a.Mode)
	}
	if a.ThinkingOption != "" {
		s.ComposerThinking.Set(a.ThinkingOption)
	}
	s.ComposerOptions.Set(a.ProviderOptions)
}

// LoadTimeline makes the session's chat current: its latest whole turns on first open, a catch-up afterwards (see timeline_sync.go).
func (s *AppState) LoadTimeline(sessionID string) {
	if sessionID == "" {
		return
	}
	s.openTimeline(sessionID)
}

// RefreshWorkspaceSurface reloads files, git status, diff, commits, branches, scripts, and terminals for cwd. While a repository of the workspace's folder is chosen, git is read there and the rest in the folder, whichever of its folders cwd names. It may be called from any goroutine: building the diff request reads signals and memos, so that part runs on the graph goroutine through Scope.Post.
func (s *AppState) RefreshWorkspaceSurface(wsID, cwd, baseBranch string) {
	s.Scope.Post(func() { s.refreshWorkspaceSurface(wsID, cwd, baseBranch) })
}

func (s *AppState) refreshWorkspaceSurface(wsID, cwd, baseBranch string) {
	cl := s.Client()
	if cl == nil || cwd == "" {
		return
	}
	gitCwd, repository, further := cwd, "", false
	if ws := s.SelectedWorkspace(); ws != nil && ws.ID == wsID {
		further = len(ws.ExtraDirs) > 0
		if repository = s.ActiveRepository(); repository != "" {
			cwd, baseBranch = ws.Cwd, ""
			gitCwd = s.GitWorkspace().Cwd
		} else if s.checkoutIDOf(protocol.Workspace{ID: wsID, Cwd: cwd}) != wsID {
			// Work in a repository ended after the user went back to the list.
			cwd, gitCwd, baseBranch = ws.Cwd, ws.Cwd, ws.BaseBranch
		}
	}
	diffReq, diffOK := s.DiffReview.Request(protocol.CheckoutDiffRequest{Cwd: gitCwd, BaseRef: baseBranch, IgnoreWhitespace: s.DiffIgnoreWhitespace.GetUntracked()})
	history := s.GitHistory.scope(gitCwd)
	scriptsAtStart := s.scriptRevision
	termsAtStart := s.terminalRevision
	// Each part is asked for and shown on its own, so that a slow one holds up no other. A part that fails leaves what showed before.
	read := func(ask func(ctx context.Context) (show func())) {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			show := ask(ctx)
			s.Scope.Post(func() {
				if s.Client() == cl && s.SelectedWorkspaceID.GetUntracked() == wsID {
					show()
				}
			})
		}()
	}
	// readGit is read for what belongs to the checkout: an answer that comes after another repository of the folder was chosen is not about the one on screen.
	readGit := func(ask func(ctx context.Context) (show func())) {
		read(func(ctx context.Context) func() {
			show := ask(ctx)
			return func() {
				if s.chosenRepositoryOf(wsID) == repository {
					show()
				}
			}
		})
	}
	read(func(ctx context.Context) func() {
		files, err := cl.ListFiles(ctx, cwd, "")
		return func() {
			if err == nil {
				s.WorkspaceFiles.Set(files)
			}
		}
	})
	repositoriesKnown := s.FolderRepositories.GetUntracked().Cwd == cwd
	readGit(func(ctx context.Context) func() {
		var st protocol.CheckoutStatus
		var repositories protocol.FolderRepositories
		var listed, gone bool
		var err error
		if repository == "" {
			st, repositories, listed, err = readCheckout(ctx, cl, cwd, baseBranch, further, repositoriesKnown)
		} else {
			st, repositories, listed, gone, err = readRepository(ctx, cl, cwd, repository, further, repositoriesKnown)
		}
		return func() {
			if err != nil {
				return
			}
			if gone {
				if listed {
					s.showRepositories(repositories)
				}
				if ws := s.SelectedWorkspace(); ws != nil {
					s.repositoryGone(*ws, repository)
				}
				return
			}
			s.setCheckoutStatus(st)
			if repository != "" {
				s.noteFolderRepository(gitCwd, st)
			}
			switch {
			case listed:
				s.showRepositories(repositories)
			case repository == "" && st.IsGitRepo && !further && repositoriesKnown:
				s.FolderRepositories.Set(protocol.FolderRepositories{})
			case repositoriesKnown:
				s.refreshRepositories()
			}
		}
	})
	readGit(func(ctx context.Context) func() {
		var resp protocol.CheckoutDiffResponse
		var err error
		if diffOK {
			resp, err = cl.CheckoutDiff(ctx, diffReq)
		}
		return func() {
			// A diff fetched for a scope the pane has since left (a turn chip pressed while it ran) must not replace the live subscription's diff of the new scope.
			cur, curOK := s.DiffReview.Request(protocol.CheckoutDiffRequest{Cwd: gitCwd, BaseRef: baseBranch, IgnoreWhitespace: s.DiffIgnoreWhitespace.GetUntracked()})
			if !reflect.DeepEqual(cur, diffReq) || curOK != diffOK {
				return
			}
			if err != nil {
				s.DiffReview.ReadFailed(diffReq, err)
				return
			}
			s.DiffReview.Show(diffReq, resp)
		}
	})
	readGit(func(ctx context.Context) func() {
		commits, err := cl.CheckoutCommits(ctx, history.request(0, historyPage))
		return func() { s.GitHistory.applyFirst(history, commits, err) }
	})
	readGit(func(ctx context.Context) func() {
		branches, err := cl.CheckoutBranches(ctx, gitCwd)
		return func() {
			if err == nil {
				s.GitBranches.Set(branches)
			}
		}
	})
	read(func(ctx context.Context) func() {
		scripts, configErr, err := cl.ListScripts(ctx, wsID, cwd)
		return func() {
			if err != nil {
				return
			}
			s.ScriptsError.Set(configErr)
			if scriptsAtStart == s.scriptRevision {
				s.WorkspaceScripts.Set(scripts)
			}
		}
	})
	read(func(ctx context.Context) func() {
		terms, err := cl.ListTerminals(ctx, wsID)
		return func() {
			if err == nil {
				s.applyTerminalList(termsAtStart, terms)
			}
		}
	})
	read(func(ctx context.Context) func() {
		notes, err := cl.ListReviewNotes(ctx, wsID)
		return func() {
			if err == nil {
				s.ReviewNotes.apply(notes)
			}
		}
	})
	read(func(ctx context.Context) func() {
		reviews, err := cl.ListReviews(ctx, wsID)
		return func() {
			if err == nil {
				s.Reviews.apply(reviews...)
			}
		}
	})
}

// setCheckoutStatus shows st unless the status shown for the same checkout was read later: the status a surface refresh asked for can arrive after a pushed update read after it, and would otherwise show the branch from before a switch.
func (s *AppState) setCheckoutStatus(st protocol.CheckoutStatus) {
	if cur := s.CheckoutStatus.GetUntracked(); cur != nil && filepath.Clean(cur.Cwd) == filepath.Clean(st.Cwd) && !st.UpdatedAt.IsZero() && st.UpdatedAt.Before(cur.UpdatedAt) {
		return
	}
	s.CheckoutStatus.Set(&st)
}

// noteCheckoutStatus gives every workspace in cwd the status the daemon read there, so that its row and the question before an archive go by what is on disk now. An older daemon reads it against the default branch, so a workspace keeps the base it has.
func (s *AppState) noteCheckoutStatus(cwd string, st protocol.CheckoutStatus) {
	curList := s.Workspaces.GetUntracked()
	if len(curList) == 0 {
		return
	}
	cleanCwd := filepath.Clean(cwd)
	var list []protocol.Workspace
	for i := range curList {
		w := &curList[i]
		if w.Cwd != cleanCwd && filepath.Clean(w.Cwd) != cleanCwd {
			continue
		}
		next := st
		if w.BaseBranch != "" {
			next.BaseBranch = w.BaseBranch
		}
		if cur := w.CheckoutStatus; cur != nil {
			if next.UpdatedAt.Before(cur.UpdatedAt) {
				continue
			}
			same := next
			same.UpdatedAt = cur.UpdatedAt
			if EqualCheckoutStatusPtr(&same, cur) {
				continue
			}
		}
		if list == nil {
			list = slices.Clone(curList)
		}
		list[i].CheckoutStatus = &next
	}
	if list != nil {
		s.Workspaces.Set(list)
	}
}

// SendPrompt sends the current composer draft (or creates a new session if none is selected). A send that fails puts the message and its attachments back into the composer.
func (s *AppState) SendPrompt(text string) { s.sendComposerPrompt(text, sendForeground) }

// sendComposerPrompt sends the composer's text and attachments as how says, after the client slash commands.
func (s *AppState) sendComposerPrompt(text string, how sendMode) {
	text = strings.TrimSpace(text)
	// A command acts at once and an edit replaces what was sent, so these wait for the files themselves.
	key := s.Chat.ActiveDraftKey()
	_, editing := s.Chat.edit(key)
	held := !strings.HasPrefix(text, "/") && !editing && s.Chat.holds(key)
	if !held && (text == "" && len(s.PendingAttachments.GetUntracked()) == 0 || s.Chat.waitsForUpload(key)) || s.Chat.waitsBehindHeld(key) {
		return
	}
	s.EndDictation()
	if s.sendEdit(s.Chat.ActiveDraftKey(), s.SelectedSessionID.GetUntracked(), text, s.PendingAttachments.GetUntracked()) {
		return
	}

	// Built-in client slash commands, which act on the session on screen
	if how != sendToNew && strings.HasPrefix(text, "/") {
		if s.Client() == nil {
			s.NotifyError(locales.DaemonNotConnected(s.Scope))
			return
		}
		// Clear first: a client command may switch the composer to another session's draft.
		draft := s.ComposerDraft.GetUntracked()
		s.ComposerDraft.Set("")
		kept := s.Chat.kept(key)
		s.Chat.put(key, ComposerDraftEntry{Attachments: kept.Attachments})
		if s.handleSlashCommand(text) {
			return
		}
		s.Chat.put(key, kept)
		s.ComposerDraft.Set(draft)
	}

	attachments := append([]protocol.SessionAttachment(nil), s.PendingAttachments.GetUntracked()...)
	s.ComposerDraft.Set("")
	s.PendingAttachments.Set(nil)
	// The stored draft is cleared here too: where the send opens another composer, the effect that stores edits sees only that one.
	s.Chat.put(key, ComposerDraftEntry{})
	if a := s.sessionUntracked(s.SelectedSessionID.GetUntracked()); a != nil && a.Archived && how != sendToNew {
		s.unarchive(s.ActiveHostID.GetUntracked(), a.ID, nil)
	}
	s.dispatchComposer(key, text, attachments, how, held)
}

func (s *AppState) handleSlashCommand(text string) bool {
	fields := strings.Fields(text)
	if len(fields) == 0 {
		return false
	}
	cmd := strings.ToLower(fields[0])
	rawArgs := strings.TrimSpace(strings.TrimPrefix(text, fields[0]))
	switch cmd {
	case "/mode":
		if len(fields) >= 2 {
			s.switchModeByName(text, rawArgs)
			return true
		}
	case "/handoff":
		if len(fields) >= 2 {
			s.handOffByName(text, rawArgs)
			return true
		}
	case "/goal":
		s.handleGoalCommand(text, rawArgs)
		return true
	case "/loop":
		return s.handleLoopCommand(s.SelectedSessionID.GetUntracked(), text, rawArgs, len(s.PendingAttachments.GetUntracked()), func() { s.ComposerDraft.Set(text) })
	case "/fork":
		if agID := s.SelectedSessionID.GetUntracked(); agID != "" {
			s.ForkSession(agID, 0)
			return true
		}
	case "/side", "/btw":
		parent := s.sideChatParent()
		if parent == "" {
			s.ComposerDraft.Set(text)
			s.NotifyError(locales.SideChatNeedsSession(s.Scope))
			return true
		}
		attachments := s.PendingAttachments.GetUntracked()
		if rawArgs == "" {
			attachments = nil
		} else {
			s.PendingAttachments.Set(nil)
		}
		s.StartSideChat(parent, rawArgs, attachments)
		return true
	case "/exit", "/quit", "/q":
		// Paseo client commands run only bare and without attachments; otherwise the text goes to the session.
		if rawArgs != "" || len(s.PendingAttachments.GetUntracked()) > 0 {
			return false
		}
		if agID := s.SelectedSessionID.GetUntracked(); agID != "" {
			s.ArchiveSession(agID)
			return true
		}
		s.NotifyError(locales.SessionNothingToArchive(s.Scope))
		return true
	case "/clear", "/new":
		if rawArgs != "" || len(s.PendingAttachments.GetUntracked()) > 0 {
			return false
		}
		if agID := s.SelectedSessionID.GetUntracked(); agID != "" {
			s.ReplaceSessionWithDraft(agID)
		}
		s.NotifyInfo(locales.ComposerFreshConversation(s.Scope))
		return true
	case "/compact":
		if agID := s.SelectedSessionID.GetUntracked(); agID != "" {
			s.CompactSession(agID, rawArgs)
			return true
		}
		s.ComposerDraft.Set(text)
		s.NotifyError(locales.CompactNeedsSession(s.Scope))
		return true
	case "/review":
		// A separate review session reviews the selected session's branch changes against the repository's checks, rendering its instructions from the review saved prompt with the argument as its focus. Without a session to review, a new session runs the review saved prompt itself.
		if s.SelectedWorkspace() != nil {
			a := s.SelectedSession()
			switch {
			case a == nil:
				s.Prompts.Start("review", PromptRun, map[string]string{"focus": rawArgs})
			case a.SideChatOf != "" || protocol.IsReviewSession(*a):
				if rawArgs != "" {
					s.ComposerDraft.Set(text)
				}
				s.NotifyError(locales.ReviewNeedsSession(s.Scope))
			default:
				s.Reviews.Start(a.ID, protocol.ReviewScopeBranch, nil, rawArgs)
			}
			return true
		}
	case "/export":
		s.ExportActiveConversation(func(md string) {
			if md == "" {
				s.NotifyError(locales.ChatNothingToExport(s.Scope))
				return
			}
			s.Scope.SetClipboard(md)
			s.NotifyInfo(locales.ChatExportedToast(s.Scope))
		})
		return true
	case "/rewind":
		if !s.RewindLastPrompt() {
			s.NotifyError(locales.PaletteNothingToRewind(s.Scope))
		}
		return true
	case "/diagnostics":
		s.DiagnosticsOpen.Set(true)
		return true
	case "/steer":
		// Without a session there is nothing to steer, and the text goes on as a message like any other.
		if rawArgs != "" && s.SelectedSessionID.GetUntracked() != "" {
			s.SteerActiveSession(rawArgs)
			return true
		}
	}

	// Check enabled plugin slash commands and execute on daemon.
	wantName := strings.TrimPrefix(cmd, "/")
	for _, sc := range s.Commands.GetUntracked() {
		if sc.Source == "plugin" && strings.EqualFold(strings.TrimPrefix(sc.Name, "/"), wantName) {
			cl := s.Client()
			if cl == nil {
				return false
			}
			cwd := ""
			if ws := s.SelectedWorkspace(); ws != nil {
				cwd = ws.Cwd
			}
			sessionID, draft := s.SelectedSessionID.GetUntracked(), s.Chat.ActiveDraftKey()
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
				defer cancel()
				res, err := cl.ExecutePluginCommand(ctx, protocol.PluginExecCommandRequest{
					Command: wantName,
					Args:    rawArgs,
					Cwd:     cwd,
				})
				s.Scope.Post(func() {
					if err != nil {
						s.NotifyError(err.Error())
						if rawArgs != "" {
							s.Chat.RestoreDraft(draft, text, nil)
						}
						return
					}
					if strings.TrimSpace(res.Prompt) != "" {
						s.sendPluginPrompt(sessionID, draft, res.Prompt)
					} else if strings.TrimSpace(res.Stdout) != "" {
						s.NotifyInfo(res.Stdout)
					} else {
						s.NotifyInfo(locales.SlashCommandRan(s.Scope, wantName))
					}
				})
			}()
			return true
		}
	}

	// A saved prompt runs by its name, unless the session's provider has its own command of that name; an argument fills its first text field, and a prompt with fields still to fill opens the form sheet.
	for _, sc := range s.Commands.GetUntracked() {
		if sc.Source == "provider" && strings.EqualFold(strings.TrimPrefix(sc.Name, "/"), wantName) {
			return false
		}
	}
	if sp, ok := s.Prompts.Find(wantName); ok && s.SelectedWorkspace() != nil {
		var values map[string]string
		if rawArgs != "" {
			for _, f := range sp.Fields {
				if t := f.EffectiveType(); t == protocol.PromptFieldText || t == protocol.PromptFieldMultiline {
					values = map[string]string{f.Name: rawArgs}
					break
				}
			}
		}
		s.Prompts.Start(sp.Name, PromptRun, values)
		return true
	}
	return false
}

// sendPluginPrompt sends the prompt a plugin command wrote to the composer the command was given in, which the user may have left since: a session gets it all the same, and a draft of a new one keeps it for when the user is back.
func (s *AppState) sendPluginPrompt(sessionID, draft, prompt string) {
	switch {
	case draft == s.Chat.ActiveDraftKey():
		s.SendRawPrompt(prompt)
	case sessionID == "":
		s.Chat.RestoreDraft(draft, prompt, nil)
	default:
		go s.sendSessionMessage(sessionID, prompt, nil, newClientMessageID(), func(err error) {
			s.Scope.Post(func() {
				s.NotifyError(err.Error())
				s.Chat.RestoreDraft(draft, prompt, nil)
			})
		})
	}
}

// SendRawPrompt sends text directly to the active session without slash-command interception.
func (s *AppState) SendRawPrompt(text string) {
	text = strings.TrimSpace(text)
	if key := s.Chat.ActiveDraftKey(); text == "" || s.Chat.waitsForUpload(key) || s.Chat.waitsBehindHeld(key) {
		return
	}
	attachments := append([]protocol.SessionAttachment(nil), s.PendingAttachments.GetUntracked()...)
	s.PendingAttachments.Set(nil)
	s.dispatchPrompt(text, attachments, false, sendForeground)
}

// SteerActiveSession sends a live mid-turn steering instruction (e.g. Codex turn/steer). While the connection is down it waits in the outbox like a message. One that is refused goes back into the session's composer as a /steer command, ready to send again.
func (s *AppState) SteerActiveSession(text string) {
	host, agID := s.ActiveHostID.GetUntracked(), s.SelectedSessionID.GetUntracked()
	text = strings.TrimSpace(text)
	if agID == "" || text == "" {
		return
	}
	e := OutboxEntry{ID: newClientMessageID(), SessionID: agID, Text: text, Steer: true}
	if !s.hostAnswers(host) || s.Outbox.waitsBefore(host, e) {
		s.Outbox.Enqueue(host, e)
		return
	}
	waits := core.Untracked(s.Scope, func() bool { return s.SelectedSessionRunning() && !s.SelectedSessionSteers() })
	draft, cl := s.Chat.SessionDraftKey(agID), s.Client()
	go s.sendInSight(cl, host, e, func(ag protocol.SessionSnapshot, err error) {
		switch {
		case outboxRetryable(err):
			s.Outbox.Enqueue(host, e)
			return
		case err != nil:
			s.NotifyError(err.Error())
			s.Chat.RestoreDraft(draft, "/steer "+text, nil)
			return
		}
		if s.ActiveHostID.GetUntracked() == host {
			s.upsertSession(ag)
		}
		if waits {
			s.NotifyInfo(locales.ComposerSteerWaits(s.Scope))
			return
		}
		s.NotifyInfo(locales.SessionSteered(s.Scope))
	})
}

// Limits for requests that have git change a checkout. They are longer than the daemon's own, so its answer arrives.
const (
	GitChangeTimeout = 3 * time.Minute
	GitSwitchTimeout = 35 * time.Minute
)

// SwitchWorkspaceBranch checks out or creates a branch in the active workspace and refreshes Git state. done hears whether it did, after a failure has been reported.
func (s *AppState) SwitchWorkspaceBranch(branch string, create bool, done func(ok bool)) {
	cl := s.Client()
	ws := s.GitWorkspace()
	branch = strings.TrimSpace(branch)
	if cl == nil || ws == nil || branch == "" {
		done(false)
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), GitSwitchTimeout)
		defer cancel()
		err := cl.SwitchBranch(ctx, ws.Cwd, branch, create)
		s.Scope.Post(func() {
			if err != nil {
				s.NotifyError(err.Error())
			} else {
				s.NotifyInfo(locales.GitBranchSwitched(s.Scope, branch))
				s.RefreshWorkspaceSurface(ws.ID, ws.Cwd, ws.BaseBranch)
			}
			done(err == nil)
		})
	}()
}

// UnarchiveWorkspace restores an archived workspace back into active view.
func (s *AppState) UnarchiveWorkspace(id string) {
	cl := s.askedClient()
	if cl == nil || id == "" {
		return
	}
	done := s.sayRestoring(id)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), restoreTimeout)
		defer cancel()
		ws, err := cl.UndoArchiveWorkspace(ctx, id)
		s.Scope.Post(func() {
			done()
			if err != nil {
				s.NotifyError(err.Error())
				return
			}
			s.upsertWorkspace(ws)
			s.NotifyInfo(locales.WorkspaceRestored(s.Scope, ws.Title))
		})
	}()
}

// ExportActiveConversationMarkdown formats the rows the selected session's chat holds into Markdown; ExportActiveConversation reads the whole history first.
func (s *AppState) ExportActiveConversationMarkdown() string {
	ag := s.SelectedSession()
	if ag == nil {
		return ""
	}
	return protocol.ConversationMarkdown(*ag, s.TimelineSignal(ag.ID).GetUntracked())
}

func (s *AppState) StopActiveSession() { s.abortSession(s.SelectedSessionID.GetUntracked()) }

// abortSession interrupts session sessionID's running turn. A stop that does not reach the host says so and is not sent again, as it could end a later turn by then.
func (s *AppState) abortSession(sessionID string) {
	if sessionID == "" {
		return
	}
	if h, ok := s.remoteHostOf(sessionID); ok {
		go func() {
			err := s.callElsewhere(h, 10*time.Second, func(ctx context.Context, cl *client.Client) error {
				return cl.AbortSession(ctx, sessionID)
			})
			if err != nil {
				s.Scope.Post(func() { s.NotifyError(locales.SessionStopFailed(s.Scope, s.FailureReason(err))) })
			}
		}()
		return
	}
	cl := s.Client()
	if cl == nil {
		s.NotifyError(locales.DaemonNotConnected(s.Scope))
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := cl.AbortSession(ctx, sessionID); err != nil {
			s.Scope.Post(func() { s.NotifyError(locales.SessionStopFailed(s.Scope, s.FailureReason(err))) })
		}
	}()
}

// FailureReason is why a request failed, for a message that says what did. NotifyError knows an error only when that is the whole message, so a sentence around one takes its reason from here.
func (s *AppState) FailureReason(err error) string {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, client.ErrSilent) {
		return locales.HostAnswerTimeout(s.Scope)
	}
	return s.UserError(err)
}

// ResolvePermission answers a session's permission request with dec. An "always" covers only the command when the request names what it does.
func (s *AppState) ResolvePermission(sessionID, permID string, dec protocol.PermissionDecision) {
	s.resolvePermission(sessionID, permID, dec, "")
}

// DenyPermission denies a session's permission request, relaying reason to the provider.
func (s *AppState) DenyPermission(sessionID, permID, reason string) {
	s.resolvePermission(sessionID, permID, protocol.PermissionDeny, reason)
}

func (s *AppState) resolvePermission(sessionID, permID string, dec protocol.PermissionDecision, message string) {
	req := protocol.PermissionResponseRequest{SessionID: sessionID, PermissionID: permID, Decision: dec, Message: message}
	scoped := func(sessions []protocol.SessionSnapshot) {
		for _, a := range sessions {
			for _, p := range a.PendingPermissions {
				if a.ID == sessionID && p.ID == permID {
					req.Scope = alwaysScope(dec, p)
				}
			}
		}
	}
	// A session of another host, which Home lists beside the active host's, hears the decision through that host.
	if h, ok := s.remoteHostOf(sessionID); ok {
		scoped(h.Sessions)
		s.routeToRemote(h, protocol.MsgPermissionRespReq, req, func(a *protocol.SessionSnapshot) {
			a.PendingPermissions = slices.DeleteFunc(slices.Clone(a.PendingPermissions), func(p protocol.SessionPermissionRequest) bool { return p.ID == permID })
		}, sessionID, nil)
		return
	}
	scoped(s.Sessions.GetUntracked())
	s.resolveLocalPermission(req)
}

func (s *AppState) resolveLocalPermission(req protocol.PermissionResponseRequest) {
	sessionID, permID, message := req.SessionID, req.PermissionID, req.Message
	cl := s.askedClient()
	if cl == nil {
		return
	}
	if permID != "" {
		s.mu.Lock()
		if s.resolvedPerms == nil {
			s.resolvedPerms = make(map[string]struct{})
		}
		s.resolvedPerms[permID] = struct{}{}
		s.mu.Unlock()
	}
	host := s.ActiveHostID.GetUntracked()
	draft := ""
	if message != "" {
		draft = s.Chat.SessionDraftKey(sessionID)
	}
	restore := func() {}
	// Optimistically clear the resolved permission so UI responds immediately.
	s.Sessions.Update(func(list []protocol.SessionSnapshot) []protocol.SessionSnapshot {
		out := append([]protocol.SessionSnapshot(nil), list...)
		for i := range out {
			if out[i].ID == sessionID && len(out[i].PendingPermissions) > 0 {
				rem := make([]protocol.SessionPermissionRequest, 0, len(out[i].PendingPermissions))
				for at, p := range out[i].PendingPermissions {
					if p.ID != permID {
						rem = append(rem, p)
					} else {
						restore = func() { s.restorePermission(sessionID, at, p) }
					}
				}
				out[i].PendingPermissions = rem
				s.sessionWrites.mark(sessionID)
				out[i].UpdatedAt = time.Now().UTC()
			}
		}
		return out
	})
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := cl.ResolvePermission(ctx, req); err != nil {
			s.Scope.Post(func() {
				s.NotifyError(err.Error())
				s.mu.Lock()
				delete(s.resolvedPerms, permID)
				s.mu.Unlock()
				if message != "" {
					s.Chat.RestoreDraft(draft, message, nil)
					s.resumeReason(draft, permID, message)
				}
				if s.ActiveHostID.GetUntracked() == host {
					restore()
					// The host may have taken the answer all the same, or have dropped the request.
					s.RefreshAll()
				}
			})
		}
	}()
}

// RemovePermissionRule takes back what the user allowed for the rest of a session, so the agent asks about it again.
func (s *AppState) RemovePermissionRule(sessionID, ruleID string) {
	cl := s.askedClient()
	if cl == nil || sessionID == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		ag, err := cl.RemovePermissionRule(ctx, protocol.PermissionRuleRemoveRequest{SessionID: sessionID, RuleID: ruleID})
		s.Scope.Post(func() {
			if err != nil {
				s.NotifyError(err.Error())
				return
			}
			s.upsertSession(ag)
		})
	}()
}

// restorePermission puts p back at place at of session sessionID's requests after an answer that did not reach the host.
func (s *AppState) restorePermission(sessionID string, at int, p protocol.SessionPermissionRequest) {
	s.Sessions.Update(func(list []protocol.SessionSnapshot) []protocol.SessionSnapshot {
		out := slices.Clone(list)
		for i := range out {
			a := &out[i]
			if a.ID != sessionID || slices.ContainsFunc(a.PendingPermissions, func(q protocol.SessionPermissionRequest) bool { return q.ID == p.ID }) {
				continue
			}
			a.PendingPermissions = slices.Insert(slices.Clone(a.PendingPermissions), min(at, len(a.PendingPermissions)), p)
		}
		return out
	})
}

// RewindLastPrompt opens the rewind dialog on the selected session's latest prompt, as /rewind and the command center's Rewind do, and reports whether it has one.
func (s *AppState) RewindLastPrompt() bool {
	agID := s.SelectedSessionID.GetUntracked()
	if agID == "" {
		return false
	}
	rows := s.TimelineSignal(agID).GetUntracked()
	for i := len(rows) - 1; i >= 0; i-- {
		if rows[i].Item.Type == protocol.TimelineUserMessage {
			r := rows[i]
			s.RewindTargetRow.Set(&r)
			return true
		}
	}
	return false
}

func (s *AppState) RewindSession(sessionID string, toSeq int64) {
	cl := s.askedClient()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if _, err := cl.RewindSession(ctx, protocol.RewindSessionRequest{SessionID: sessionID, ToSequence: toSeq}); err != nil {
			s.Scope.Post(func() { s.NotifyError(err.Error()) })
			return
		}
		s.LoadTimeline(sessionID)
	}()
}

// ForkSession forks a session's conversation at atSeq and opens the fork, unless the user has opened something else by the time it is there.
func (s *AppState) ForkSession(sessionID string, atSeq int64) {
	cl := s.askedClient()
	if cl == nil {
		return
	}
	host, wsID, open := s.ActiveHostID.GetUntracked(), s.SelectedWorkspaceID.GetUntracked(), s.SelectedSessionID.GetUntracked()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		forked, err := cl.ForkSession(ctx, protocol.ForkSessionRequest{SessionID: sessionID, AtSequence: atSeq})
		if err != nil {
			s.Scope.Post(func() { s.NotifyError(err.Error()) })
			return
		}
		s.Scope.Post(func() {
			if s.ActiveHostID.GetUntracked() != host {
				return
			}
			s.upsertSession(forked)
			if s.SelectedWorkspaceID.GetUntracked() != wsID || s.SelectedSessionID.GetUntracked() != open {
				s.Toasts.Show(ui.ToastContent{Title: locales.SessionForked(s.Scope, forked.Title), Action: locales.ShellOpen(s.Scope), OnAction: s.openStarted(forked)})
				return
			}
			s.SelectSession(forked.ID)
			s.NotifyInfo(locales.SessionForked(s.Scope, forked.Title))
		})
	}()
}

// SubscribeKilnProgress registers a callback for daemon kiln.progress push events.
func (s *AppState) SubscribeKilnProgress(fn func(protocol.KilnProgressEvent)) func() {
	s.studioSubsMu.Lock()
	s.studioSubSeq++
	id := s.studioSubSeq
	if s.kilnProgressSubs == nil {
		s.kilnProgressSubs = make(map[uint64]func(protocol.KilnProgressEvent))
	}
	s.kilnProgressSubs[id] = fn
	s.studioSubsMu.Unlock()
	return func() {
		s.studioSubsMu.Lock()
		delete(s.kilnProgressSubs, id)
		s.studioSubsMu.Unlock()
	}
}

func (s *AppState) dispatchKilnProgress(ev protocol.KilnProgressEvent) {
	s.studioSubsMu.Lock()
	fns := make([]func(protocol.KilnProgressEvent), 0, len(s.kilnProgressSubs))
	for _, fn := range s.kilnProgressSubs {
		fns = append(fns, fn)
	}
	s.studioSubsMu.Unlock()
	for _, fn := range fns {
		fn(ev)
	}
}

// SubscribeGoogleWorkConnectDone registers a callback for daemon googlework.connect_done push events.
func (s *AppState) SubscribeGoogleWorkConnectDone(fn func(protocol.GoogleWorkConnectDoneEvent)) func() {
	s.studioSubsMu.Lock()
	s.studioSubSeq++
	id := s.studioSubSeq
	if s.googleConnectSubs == nil {
		s.googleConnectSubs = make(map[uint64]func(protocol.GoogleWorkConnectDoneEvent))
	}
	s.googleConnectSubs[id] = fn
	s.studioSubsMu.Unlock()
	return func() {
		s.studioSubsMu.Lock()
		delete(s.googleConnectSubs, id)
		s.studioSubsMu.Unlock()
	}
}

func (s *AppState) dispatchGoogleWorkConnectDone(ev protocol.GoogleWorkConnectDoneEvent) {
	s.studioSubsMu.Lock()
	fns := make([]func(protocol.GoogleWorkConnectDoneEvent), 0, len(s.googleConnectSubs))
	for _, fn := range s.googleConnectSubs {
		fns = append(fns, fn)
	}
	s.studioSubsMu.Unlock()
	for _, fn := range fns {
		fn(ev)
	}
}

// CreateDemoWorkspace asks the daemon to create and seed a sample Git workspace & launches a demo agent.
func (s *AppState) CreateDemoWorkspace() {
	s.StartDemoWorkspace(func(err error) {
		if err != nil {
			s.NotifyError(err.Error())
		}
	})
}

// StartDemoWorkspace reports the result on the UI thread so setup can stay open on failure. The demo RPC creates a new repository on each call and must not be retried automatically.
func (s *AppState) StartDemoWorkspace(done func(error)) {
	host := s.ActiveHostID.GetUntracked()
	go func() {
		cl := s.WaitClient(5 * time.Second)
		s.mu.Lock()
		current := cl != nil && cl == s.client && s.clientHostID == host
		s.mu.Unlock()
		if !current {
			s.Scope.Post(func() { done(errNotConnected) })
			return
		}

		// The workspace shows in the list also when its answer comes too late to open it, so a busy computer gets time.
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		resp, err := cl.CreateDemoWorkspace(ctx)
		s.Scope.Post(func() {
			if s.Client() != cl || s.ActiveHostID.GetUntracked() != host {
				done(errNotConnected)
				return
			}
			if err != nil {
				done(err)
				return
			}
			s.upsertWorkspace(resp.Workspace)
			if resp.Session != nil {
				s.upsertSession(*resp.Session)
			}
			s.SelectWorkspace(resp.Workspace.ID)
			if resp.Session != nil {
				s.SelectSession(resp.Session.ID)
			}
			done(nil)
			s.RefreshAll()
		})
	}()
}

// giveToSessionBot has the bot that gets new sessions take the first one of req, on the agent that req names.
func (s *AppState) giveToSessionBot(req *protocol.CreateWorkspaceRequest) {
	first := req.InitialSession
	if req.BotID != "" || req.ProjectID == "" || req.Placement != nil || first == nil || first.Labels["kaji.bot_id"] != "" {
		return
	}
	req.BotID = core.Untracked(s.Scope, func() string { return s.Bots.sessionTarget(req.ProjectID) })
	if req.BotID != "" && first.Provider != "" {
		cfg := *first
		cfg.BotModelOverride = true
		req.InitialSession = &cfg
	}
}

// CreateWorkspace creates a new workspace (optionally worktree) and selects it. The request is keyed, so it is resent safely if the connection drops, and its milestones drive WorkspaceCreation.
func (s *AppState) CreateWorkspace(req protocol.CreateWorkspaceRequest) {
	s.CreateWorkspaceInPane(req, "", nil)
}

// CreateWorkspaceInPane keeps the requested destination with this creation, even if the launch selector changes before the daemon replies. onCreated, which may be nil, runs once the workspace exists and not when the creation failed; it reports whether to go there. When it says no, or the user went to another conversation meanwhile, a notice offers the workspace instead.
func (s *AppState) CreateWorkspaceInPane(req protocol.CreateWorkspaceRequest, pane PaneKind, onCreated func() bool) {
	s.applyCreationRules(&req)
	s.giveToSessionBot(&req)
	if strings.TrimSpace(req.IdempotencyKey) == "" {
		req.IdempotencyKey = newIdempotencyKey(protocol.CreationKindWorkspace)
	}
	req.Subscribe = true
	key := req.IdempotencyKey
	from := s.Place()
	s.Scope.Post(func() {
		s.WorkspaceCreation.Set(&protocol.CreationSnapshot{Kind: protocol.CreationKindWorkspace, IdempotencyKey: key, Phase: protocol.CreationAccepted})
	})
	go func() {
		resp, err := s.requestWorkspace(req)
		if err != nil {
			s.dropPendingTerminalLaunch(key)
			s.Scope.Post(func() {
				s.finishWorkspaceCreation(key)
				s.NotifyError(s.UserError(err))
			})
			return
		}
		s.Scope.Post(func() {
			s.finishWorkspaceCreation(key)
			if from.On(s) {
				s.upsertWorkspace(resp.Workspace)
				if resp.Session != nil {
					s.upsertSession(*resp.Session)
				}
			}
			show := func() {
				s.NewWorkspaceOpen.Set(false)
				terminal := s.readyTerminalLaunch(key)
				s.SelectWorkspace(resp.Workspace.ID)
				if resp.Session != nil {
					s.SelectSession(resp.Session.ID)
				}
				if terminal {
					s.ShowPane(PaneTerminal)
				} else if pane != "" {
					s.ShowPane(pane)
				}
			}
			name := cmp.Or(resp.Workspace.Title, resp.Workspace.ID)
			away := func() { s.OpenHostWorkspace(HostWorkspace{HostID: from.host, Workspace: resp.Workspace}) }
			if onCreated == nil || onCreated() {
				s.Arrive(from, name, show, away)
			} else {
				s.offer(from, name, show, away)
			}
		})
		s.RefreshAll()
	}()
}

// CreateWorkspaceInBackground creates a new workspace and starts its session while the user stays where they are, as Home's dispatch bar does for a task sent with mod+shift+enter; a toast opens the session. A failure puts the prompt back on restore.
func (s *AppState) CreateWorkspaceInBackground(req protocol.CreateWorkspaceRequest, restore func(prompt string)) {
	s.applyCreationRules(&req)
	s.giveToSessionBot(&req)
	if strings.TrimSpace(req.IdempotencyKey) == "" {
		req.IdempotencyKey = newIdempotencyKey(protocol.CreationKindWorkspace)
	}
	req.Subscribe = true
	go func() {
		resp, err := s.requestWorkspace(req)
		s.Scope.Post(func() {
			if err != nil {
				t := ui.ToastContent{Type: ui.ToastError, Title: s.UserError(err)}
				if restore != nil && req.InitialPrompt != "" {
					t.Action = locales.ComposerRestorePrompt(s.Scope)
					t.OnAction = func() { restore(req.InitialPrompt) }
				}
				s.Toasts.Show(t)
				return
			}
			s.upsertWorkspace(resp.Workspace)
			if resp.Session != nil {
				s.upsertSession(*resp.Session)
				s.notifyBackgroundStart(*resp.Session)
			}
		})
		if err == nil {
			s.RefreshAll()
		}
	}()
}

// WorkspacePath is where the selected workspace has a file of a diff, for opening it.
func (s *AppState) WorkspacePath(file string) string { return s.inWorkspace(s.CheckoutPath(file)) }

// CheckoutPath is where GitWorkspace has a file of a diff, for handing it to git there. The diff names the file from the repository root, and the workspace can be a folder below that.
func (s *AppState) CheckoutPath(file string) string {
	st, ws := s.CheckoutStatus.GetUntracked(), s.GitWorkspace()
	if st == nil || ws == nil || st.Cwd != ws.Cwd || st.Dir == "" {
		return file
	}
	rel, err := filepath.Rel(filepath.FromSlash(st.Dir), filepath.FromSlash(file))
	if err != nil {
		return file
	}
	return filepath.ToSlash(rel)
}

// OpenFile loads a workspace file into a tab in the multi-tab Editor pane. While the host is unreachable it opens the copy kept from the last time the file was viewed (file_cache.go).
func (s *AppState) OpenFile(relPath string) {
	s.leaveTerminal()
	s.EditorReveal.Set(EditorReveal{})
	s.setSourceView(relPath, false)
	cl := s.Client()
	ws := s.SelectedWorkspace()
	if ws == nil || relPath == "" {
		return
	}
	// If already open in a tab, just activate it.
	for _, tab := range s.OpenFiles.GetUntracked() {
		if tab.Path == relPath {
			s.SwitchOpenFile(relPath)
			if s.ActivePane.GetUntracked() != PaneEditor && s.SplitPane.GetUntracked() != PaneEditor {
				s.ShowPane(PaneEditor)
			}
			s.revealTool()
			return
		}
	}
	host := s.ActiveHostID.GetUntracked()
	cwd := ws.Cwd
	if cl == nil {
		s.openOfflineCopy(host, cwd, relPath, errNotConnected)
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		res, err := cl.ReadFile(ctx, cwd, relPath)
		if err != nil {
			s.Scope.Post(func() {
				if !s.workspaceSelected(cwd) {
					return
				}
				if outboxRetryable(err) {
					s.openOfflineCopy(host, cwd, relPath, err)
					return
				}
				if outsideWorkspace(err) {
					s.NotifyError(locales.RepositoryOutsideWorkspace(s.Scope, relPath))
					return
				}
				s.NotifyError(err.Error())
			})
			return
		}
		s.Scope.Post(func() {
			s.ViewedFiles.PutRead(host, cwd, res)
			// The tab is one of the files of the workspace on screen, and saving it writes there.
			if s.workspaceSelected(cwd) && s.showOpenFileTab(openFileTabFrom(res)) {
				// An empty file, such as one just made, has nothing to preview, and is opened to write in it. A table is written in its preview.
				if !res.Binary && res.Content == "" && PreviewKind(res.Path, res.Kind) != "table" {
					s.setSourceView(res.Path, true)
				}
				s.subscribeOpenFile(cl, cwd, res.Path)
			}
		})
	}()
}

// showOpenFileTab puts tab into the editor, replacing an open tab of the same file unless that has unsaved edits, and makes it the active one; it reports whether the tab is new.
func (s *AppState) showOpenFileTab(tab OpenFileTab) bool {
	tabs := append([]OpenFileTab(nil), s.OpenFiles.GetUntracked()...)
	found := false
	for i := range tabs {
		if tabs[i].Path == tab.Path {
			found = true
			if tabs[i].Dirty() {
				// Pressed twice, the file is read twice, and the second answer must not take what was typed since the first.
				tab = tabs[i]
				break
			}
			tab.SubscriptionID = tabs[i].SubscriptionID
			tabs[i] = tab
			break
		}
	}
	if !found {
		tabs = append(tabs, tab)
	}
	s.OpenFiles.Set(tabs)
	s.OpenFilePath.Set(tab.Path)
	s.OpenFileLang.Set(tab.Language)
	s.OpenFileContent.Set(tab.Content)
	s.OpenFileOriginal.Set(tab.Original)
	if s.ActivePane.GetUntracked() != PaneEditor && s.SplitPane.GetUntracked() != PaneEditor {
		s.ShowPane(PaneEditor)
	}
	s.revealTool()
	return !found
}

// SwitchOpenFile activates an already-open editor tab.
func (s *AppState) SwitchOpenFile(relPath string) {
	for _, tab := range s.OpenFiles.GetUntracked() {
		if tab.Path == relPath {
			s.OpenFilePath.Set(tab.Path)
			s.OpenFileLang.Set(tab.Language)
			s.OpenFileContent.Set(tab.Content)
			s.OpenFileOriginal.Set(tab.Original)
			return
		}
	}
}

// UpdateOpenFileContent keeps the active tab's buffer in sync with editor edits.
func (s *AppState) UpdateOpenFileContent(next string) {
	s.OpenFileContent.Set(next)
	cur := s.OpenFilePath.GetUntracked()
	if cur == "" {
		return
	}
	tabs := append([]OpenFileTab(nil), s.OpenFiles.GetUntracked()...)
	for i := range tabs {
		if tabs[i].Path == cur {
			tabs[i].Content = next
			s.OpenFiles.Set(tabs)
			return
		}
	}
}

// CloseOpenFile closes a single tab in the multi-tab editor.
func (s *AppState) CloseOpenFile(relPath string) {
	tabs := s.OpenFiles.GetUntracked()
	next := make([]OpenFileTab, 0, len(tabs))
	for _, t := range tabs {
		if t.Path != relPath {
			next = append(next, t)
		} else {
			s.unsubscribeOpenFiles([]OpenFileTab{t})
		}
	}
	s.OpenFiles.Set(next)
	if s.OpenFilePath.GetUntracked() == relPath {
		if len(next) > 0 {
			last := next[len(next)-1]
			s.OpenFilePath.Set(last.Path)
			s.OpenFileLang.Set(last.Language)
			s.OpenFileContent.Set(last.Content)
			s.OpenFileOriginal.Set(last.Original)
		} else {
			s.OpenFilePath.Set("")
			s.OpenFileLang.Set("plaintext")
			s.OpenFileContent.Set("")
			s.OpenFileOriginal.Set("")
		}
	}
}

// SaveOpenFile writes the currently open editor file back to the daemon, refusing to overwrite a file that changed on disk since it was loaded.
func (s *AppState) SaveOpenFile() {
	if rel := s.OpenFilePath.GetUntracked(); rel != "" {
		s.saveOpenFiles([]string{rel}, false)
	}
}

// SaveAllOpenFiles saves every dirty open tab to the daemon.
func (s *AppState) SaveAllOpenFiles() {
	var paths []string
	for _, t := range s.OpenFiles.GetUntracked() {
		if t.Dirty() {
			paths = append(paths, t.Path)
		}
	}
	s.saveOpenFiles(paths, true)
}

// KillTerminal destroys a terminal on the daemon and releases local PTY buffers.
func (s *AppState) KillTerminal(id string) {
	cl := s.askedClient()
	if cl == nil || id == "" {
		return
	}
	ws := s.SelectedWorkspaceID.GetUntracked()
	found := false
	for _, term := range s.Terminals.GetUntracked() {
		if term.ID == id && term.WorkspaceID == ws {
			found = true
			break
		}
	}
	if !found {
		return
	}
	s.killTerminal(id, func() {})
}

// killTerminal ends a terminal on the daemon and then runs done, whether or not that worked.
func (s *AppState) killTerminal(id string, done func()) {
	cl, ws := s.Client(), s.SelectedWorkspaceID.GetUntracked()
	if cl == nil {
		s.Scope.Post(done)
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		err := cl.KillTerminal(ctx, id)
		s.Scope.Post(func() {
			defer done()
			if s.Client() != cl {
				return
			}
			if err != nil {
				s.NotifyError(err.Error())
				return
			}
			if s.SelectedWorkspaceID.GetUntracked() == ws {
				s.dropTerminal(id)
			}
		})
	}()
}

// AttachLocalFile uploads a local file via binary file transfer into the workspace and queues it as a prompt attachment.
func (s *AppState) AttachLocalFile(absPath string) {
	if absPath != "" {
		s.AttachFiles([]CardFile{{Path: absPath}})
	}
}

// AttachFiles uploads files into the workspace and queues them as prompt attachments of the composer on screen.
func (s *AppState) AttachFiles(files []CardFile) {
	if ws := s.SelectedWorkspace(); ws != nil {
		for _, f := range files {
			s.attachFileTo(s.Chat.ActiveDraftKey(), ws.Cwd, f)
		}
	}
}

func (s *AppState) RemoveAttachment(path string) {
	cur := s.PendingAttachments.GetUntracked()
	next := make([]protocol.SessionAttachment, 0, len(cur))
	for _, a := range cur {
		if a.Path != path {
			next = append(next, a)
		}
	}
	s.PendingAttachments.Set(next)
}

// LoadScheduleRuns fetches execution history for a schedule into ScheduleRuns.
func (s *AppState) LoadScheduleRuns(scheduleID string) {
	cl := s.Client()
	if cl == nil || scheduleID == "" {
		return
	}
	s.mu.Lock()
	another := s.scheduleRunsFor != scheduleID
	s.scheduleRunsFor = scheduleID
	s.scheduleRunsSeq++
	seq := s.scheduleRunsSeq
	s.mu.Unlock()
	if another {
		s.ScheduleRuns.Set(nil)
		s.ScheduleRunsOf.Set("")
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		runs, err := cl.ScheduleRuns(ctx, scheduleID, 30)
		s.Scope.Post(func() {
			s.mu.Lock()
			latest := seq == s.scheduleRunsSeq
			s.mu.Unlock()
			switch {
			case !latest:
			case err != nil:
				// The runs of this schedule that are shown stay, and nothing is wrong on screen.
				if len(s.ScheduleRuns.GetUntracked()) == 0 {
					s.NotifyError(err.Error())
				}
			default:
				s.ScheduleRuns.Set(runs)
				s.ScheduleRunsOf.Set(scheduleID)
			}
		})
	}()
}

// clearScheduleRuns drops the shown history when it is schedule id's, e.g. once that schedule is deleted.
func (s *AppState) clearScheduleRuns(id string) {
	s.mu.Lock()
	shown := s.scheduleRunsFor == id
	if shown {
		s.scheduleRunsFor = ""
		s.scheduleRunsSeq++
	}
	s.mu.Unlock()
	if shown {
		s.ScheduleRuns.Set(nil)
		s.ScheduleRunsOf.Set("")
	}
}

// ToggleScheduleRuns shows the history of a schedule, or puts away the one that it shows.
func (s *AppState) ToggleScheduleRuns(id string) {
	if s.ScheduleRunsOf.GetUntracked() == id {
		s.clearScheduleRuns(id)
		return
	}
	s.LoadScheduleRuns(id)
}

// clearHostChoices drops the previous host's options and account usage before the new host can populate them.
func (s *AppState) clearHostChoices() {
	s.Home.configChosen = false
	s.Home.worktreeChosen = false
	s.draftChosen, s.draftSettled, s.draftNames = false, false, nil
	s.Chat.resetPreferences()
	s.Projects.Set(nil)
	s.Boards.ProjectID.Set("")
	s.Boards.BoardID.Set("")
	// The next computer does not know the label, so its sidebar would show no workspace and no label to take away.
	s.SelectedLabelID.Set("")
	s.Shell.leaveHost()
	s.Cloudflare.leaveHost()
	s.Providers.Set(nil)
	s.UsageSnapshots.Set(nil)
	s.usageReadAt = time.Time{}
	s.ProviderSessions.Set(nil)
	s.Workflows.Set(nil)
	s.WorkflowRuns.Set(nil)
	s.ScheduleResults.clear()
	s.Tunnels.Set(nil)
	s.ListeningPorts.Set(nil)
	s.Speech.LocalModels.Set(nil)
	s.PushDevices.Set(nil)
	s.SharedPages.List.Set(protocol.SharedPageList{})
	s.Prompts.leaveHost()
	s.ProviderAuth.leaveHost()
	s.Cleanup.leaveHost()
	s.Topics.Edit.Set(nil)
	// The question names a process of the computer the app leaves, and yes would ask the next one to end it.
	s.Resources.EndTarget.Set(nil)
	s.Bots.ImportPlan.Set(nil)
	s.SpeechStatus.Set(protocol.SpeechStatus{})
	s.Profiles.Set(nil)
	s.Skills.Set(nil)
	s.Shell.ProjectSuggestions.Set(nil)
	s.Shell.ProjectSuggestionsLoaded.Set(false)
	s.Shell.ProjectSuggestionsLoading.Set(false)
}

// RemoveHost removes a non-local host from the persisted host list.
func (s *AppState) RemoveHost(id string) {
	cur := s.Hosts.GetUntracked()
	next := make([]HostEntry, 0, len(cur))
	for _, h := range cur {
		if h.ID == id && !h.IsLocal {
			s.forgetHostCredential(h)
			continue
		}
		next = append(next, h)
	}
	s.Hosts.Set(next)
	s.persistRemoteHosts(next)
	s.closeSSHProxy(id)
	if id == demohost.ID {
		s.hostExt.endDemo()
	}
	s.Browser.forgetComputer(id)
	s.PhoneCopy.forget(id)
	standsOn := s.forgetFleetEntries(id)
	s.SyncBackgroundHosts()
	s.Control.forgetArchive()
	if s.ActiveHostID.GetUntracked() != id && !standsOn {
		s.Control.LoadArchive()
		return
	}
	if len(next) > 0 {
		go s.ConnectHost(next[0])
		return
	}
	// Removing the console's last paired computer also ends its session.
	s.mu.Lock()
	s.reconnectSeq++
	old := s.client
	s.client = nil
	s.clientHostID = ""
	s.clientHost = HostEntry{}
	s.dialingHost = HostEntry{}
	s.dialingSeq = 0
	s.mu.Unlock()
	s.Scope.Batch(func() {
		s.swapHostLists("")
		s.clearHostChoices()
		s.ActiveHostID.Set("")
	})
	s.ConnStatus.Set("disconnected")
	s.PairingOffer.Set(nil)
	s.PairingLink.Set("")
	if old != nil {
		go old.Close()
	}
}

func (s *AppState) persistRemoteHosts(all []HostEntry) {
	var remote []HostEntry
	for _, h := range all {
		if !h.IsLocal && (h.Token == "" || h.HasCredential) {
			remote = append(remote, h)
		}
	}
	if b, err := marshalJSON(remote); err == nil {
		_ = s.RemoteHostsPref.Set(string(b))
	}
}

// CreateAndAttachTerminal spawns a PTY terminal on the daemon and shows it.
func (s *AppState) CreateAndAttachTerminal() {
	s.CreateAndAttachTerminalWithProfile("")
}

// CreateAndAttachTerminalWithProfile spawns a terminal from a terminal profile ("" for the default shell) and shows it. Its title follows the shell until renamed.
func (s *AppState) CreateAndAttachTerminalWithProfile(profileID string) {
	s.createTerminal(profileID, false)
}

// CreateDockTerminal opens the dock after the chosen shell exists so the empty desk does not also start a default shell.
func (s *AppState) CreateDockTerminal(profileID string) {
	s.createTerminal(profileID, true)
}

func (s *AppState) createTerminal(profileID string, revealDock bool) {
	cl := s.askedClient()
	ws := s.SelectedWorkspace()
	if cl == nil || ws == nil {
		return
	}
	desk := s.TerminalDesk.GetUntracked()
	if desk != nil && desk.key.workspace == ws.ID && desk.key.host == s.ActiveHostID.GetUntracked() {
		if desk.starting.GetUntracked() {
			return
		}
		desk.starting.Set(true)
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		info, err := cl.CreateTerminal(ctx, protocol.CreateTerminalRequest{
			WorkspaceID: ws.ID,
			Cwd:         ws.Cwd,
			ProfileID:   profileID,
			Rows:        24,
			Cols:        80,
		})
		s.Scope.Post(func() {
			if desk != nil && s.TerminalDesk.GetUntracked() == desk {
				desk.starting.Set(false)
			}
			switch {
			case s.Client() != cl:
			case err != nil:
				s.NotifyError(s.UserError(err))
			default:
				// The desk gives it a tab.
				s.activateTerminal(info)
				if revealDock && s.SelectedWorkspaceID.GetUntracked() == ws.ID && core.Untracked(s.Scope, s.DockAvailable) && !core.Untracked(s.Scope, s.DockVisible) {
					s.Shell.ToggleTerminalDock()
				}
			}
		})
	}()
}

func (s *AppState) tailnetDialer(host HostEntry) func(context.Context) (relay.Transport, error) {
	if host.Transport != protocol.SessionTransportTailscale {
		return nil
	}
	return client.TailnetDialer(s.Tailnet, host.URL, host.PubKey)
}

// OpenAddHost requests the scanner only after a user action on a phone or tablet.
func (s *AppState) OpenAddHost() {
	env := s.Scope.Env()
	s.ScanOnOpen = (env.Idiom() == core.IdiomPhone || env.Idiom() == core.IdiomTablet || s.ActiveHostID.GetUntracked() == "") && env.CanScanCode()
	s.AddHostOpen.Set(true)
}

// AddHostFromPairing parses a kaji://pair link, a direct ws:// URL or an anytls:// link and connects.
func (s *AppState) AddHostFromPairing(input, customName string) error {
	input = strings.TrimSpace(input)
	if input == "" {
		return errors.New(locales.PairingBadLink(s.Scope))
	}
	var host HostEntry
	if strings.HasPrefix(input, "ws://") || strings.HasPrefix(input, "wss://") {
		name := customName
		if name == "" {
			name = input
		}
		host = HostEntry{
			ID:    "host-" + uuid.NewString()[:8],
			Name:  name,
			URL:   input,
			Color: "sky",
		}
	} else if anytls.IsURI(input) {
		return s.AddAnyTLSHost(AnyTLSHost{Name: customName, Server: input})
	} else {
		offer, err := relay.DecodePairingURL(input)
		if err != nil {
			// The decoder's own words help nobody who opened the link, and can repeat it with its token.
			return errors.New(locales.PairingBadLink(s.Scope))
		}
		name := customName
		if name == "" {
			name = offer.Hostname
			if name == "" {
				name = offer.ServerID
			}
		}
		if offer.DirectURL == "" && offer.TailnetURL == "" {
			return errors.New(locales.PairingNoAddress(s.Scope))
		}
		host = HostEntry{
			ID:     offer.ServerID,
			Name:   name,
			URL:    offer.DirectURL,
			Token:  offer.AuthToken,
			Color:  "emerald",
			PubKey: offer.DaemonPublicKey,
		}
		if offer.TailnetURL == "" && anytls.IsURI(offer.DirectURL) {
			if err := s.anyTLSReady(); err != nil {
				return err
			}
			t, err := anytls.ParseURI(offer.DirectURL)
			if err != nil {
				return err
			}
			if err := host.useAnyTLS(t); err != nil {
				return err
			}
		}
		if offer.TailnetURL != "" {
			if !tailnet.Supported {
				return errors.New(locales.PairingNeedsApp(s.Scope, "Tailscale"))
			}
			if !tailnet.ValidEndpoint(offer.TailnetURL) || offer.ServerID == "" || offer.ServerID == "local" || offer.AuthToken == "" || offer.DirectURL != "" {
				return errors.New(locales.PairingBadLink(s.Scope))
			}
			if _, err := relay.DecodeKeyBase64(offer.DaemonPublicKey); err != nil {
				return errors.New(locales.PairingBadLink(s.Scope))
			}
			host.Transport = protocol.SessionTransportTailscale
			host.URL = offer.TailnetURL
		}
		host.useAddresses(offer)
		s.noteAddresses(host, host.Addresses)
	}
	s.saveAndConnectHost(host)
	return nil
}

// --- Toast helpers ---

func (s *AppState) NotifyInfo(msg string) {
	s.Toasts.Show(ui.ToastContent{Title: msg})
}

func (s *AppState) NotifyError(msg string) {
	msg = s.friendlyErrorText(msg)
	if msg == "" {
		return
	}
	s.Toasts.Show(ui.ToastContent{ID: errorToastID(msg), Title: msg, Type: ui.ToastError})
}

// --- Internal state updaters (called on engine goroutine) ---

func (s *AppState) upsertProject(p protocol.Project) {
	list := append([]protocol.Project(nil), s.Projects.GetUntracked()...)
	i := slices.IndexFunc(list, func(have protocol.Project) bool { return have.ID == p.ID })
	if i >= 0 && s.projectWrites.late(p.ID, list[i].Sequence, p.Sequence) {
		return
	}
	s.projectWrites.mark(p.ID)
	for i := range list {
		if list[i].ID == p.ID {
			list[i] = p
			s.Projects.Set(list)
			return
		}
	}
	list = append(list, p)
	s.Projects.Set(list)
}

func (s *AppState) upsertWorkspace(w protocol.Workspace) {
	list := append([]protocol.Workspace(nil), s.Workspaces.GetUntracked()...)
	i := slices.IndexFunc(list, func(have protocol.Workspace) bool { return have.ID == w.ID })
	if i >= 0 && s.workspaceWrites.late(w.ID, list[i].Sequence, w.Sequence) {
		return
	}
	s.workspaceWrites.mark(w.ID)
	for i := range list {
		if list[i].ID == w.ID {
			prev := list[i]
			list[i] = withNewestStatus(w, prev)
			s.Workspaces.Set(list)
			s.noteWorktreeRemoval(&prev, w)
			return
		}
	}
	list = append([]protocol.Workspace{w}, list...)
	s.Workspaces.Set(list)
	s.noteWorktreeRemoval(nil, w)
}

func (s *AppState) upsertLabel(l protocol.WorkspaceLabel) {
	if s.labelWrites.gone[l.ID] {
		return
	}
	list := append([]protocol.WorkspaceLabel(nil), s.Labels.GetUntracked()...)
	i := slices.IndexFunc(list, func(have protocol.WorkspaceLabel) bool { return have.ID == l.ID })
	if i >= 0 && s.labelWrites.late(l.ID, list[i].Sequence, l.Sequence) {
		return
	}
	s.labelWrites.mark(l.ID)
	for i := range list {
		if list[i].ID == l.ID {
			list[i] = l
			s.Labels.Set(list)
			return
		}
	}
	list = append(list, l)
	s.Labels.Set(list)
}

func (s *AppState) stripResolvedPermissions(a protocol.SessionSnapshot) protocol.SessionSnapshot {
	if len(a.PendingPermissions) == 0 {
		return a
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.resolvedPerms) == 0 {
		return a
	}
	rem := make([]protocol.SessionPermissionRequest, 0, len(a.PendingPermissions))
	for _, p := range a.PendingPermissions {
		if _, done := s.resolvedPerms[p.ID]; !done {
			rem = append(rem, p)
		}
	}
	a.PendingPermissions = rem
	return a
}

func (s *AppState) upsertSession(a protocol.SessionSnapshot) {
	if s.sessionWrites.gone[a.ID] || s.trackVoiceSession(a) {
		return
	}
	a = s.stripResolvedPermissions(a)
	list := s.Sessions.GetUntracked()
	idx := s.sessionIdx.findSession(list, a.ID)
	if idx >= 0 && s.sessionWrites.late(a.ID, list[idx].Sequence, a.Sequence) {
		return
	}
	s.sessionWrites.mark(a.ID)
	if a.Archived {
		s.releaseSideChatPane(a.ID)
	}
	if idx >= 0 {
		prev := &list[idx]
		prevBadge := !prev.Archived && sessionAttentionPtr(prev) <= AttentionUsageLimited
		newBadge := !a.Archived && sessionAttentionPtr(&a) <= AttentionUsageLimited
		var prevRetire, newRetire string
		if prev.AttentionRequired && !prev.Archived {
			prevRetire = cmp.Or(protocol.AttentionKind(prev.AttentionReason), prev.AttentionReason)
		}
		if a.AttentionRequired && !a.Archived {
			newRetire = cmp.Or(protocol.AttentionKind(a.AttentionReason), a.AttentionReason)
		}
		prevWSID := prev.WorkspaceID
		prevParentID := prev.ParentSessionID
		prevSideChatOf := prev.SideChatOf
		prevArchived := prev.Archived
		prevWorking := !prev.Archived && sessionWorkingPtr(prev)
		newWorking := !a.Archived && sessionWorkingPtr(&a)
		workUnchanged := prevWSID == a.WorkspaceID &&
			prevParentID == a.ParentSessionID &&
			prev.Archived == a.Archived &&
			prevWorking == newWorking &&
			EqualTime(prev.CreatedAt, a.CreatedAt) &&
			EqualTimePtr(prev.TurnStartedAt, a.TurnStartedAt)
		prevRunning := prev.Status == protocol.SessionStatusRunning || prev.Status == protocol.SessionStatusInitializing
		newRunning := a.Status == protocol.SessionStatusRunning || a.Status == protocol.SessionStatusInitializing
		prevCompleted := !prevRunning && prev.LastSequence > 0 && prev.Status == protocol.SessionStatusIdle
		newCompleted := !newRunning && a.LastSequence > 0 && a.Status == protocol.SessionStatusIdle
		summaryUnchanged := prevWSID == a.WorkspaceID &&
			prevParentID == a.ParentSessionID &&
			prev.Archived == a.Archived &&
			prevRunning == newRunning &&
			prevCompleted == newCompleted &&
			sessionBucketPtr(prev) == sessionBucketPtr(&a) &&
			sessionAttentionPtr(prev) == sessionAttentionPtr(&a) &&
			sessionNeedsInputPtr(prev) == sessionNeedsInputPtr(&a)
		list[idx] = a
		s.lastSessionUpsert = sessionUpsertDelta{
			seq:              s.lastSessionUpsert.seq + 1,
			listPtr:          sliceHead(list),
			listLen:          len(list),
			idx:              idx,
			id:               a.ID,
			prevWSID:         prevWSID,
			newWSID:          a.WorkspaceID,
			prevParentID:     prevParentID,
			newParentID:      a.ParentSessionID,
			prevSideChatOf:   prevSideChatOf,
			newSideChatOf:    a.SideChatOf,
			prevArchived:     prevArchived,
			newArchived:      a.Archived,
			prevBadge:        prevBadge,
			newBadge:         newBadge,
			prevRetireKind:   prevRetire,
			newRetireKind:    newRetire,
			workUnchanged:    workUnchanged,
			summaryUnchanged: summaryUnchanged,
		}
		s.Sessions.Set(list)
		return
	}
	next := make([]protocol.SessionSnapshot, len(list)+1)
	next[0] = a
	copy(next[1:], list)
	s.Sessions.Set(next)
}

func (s *AppState) removeSession(id string) {
	s.sessionWrites.remove(id)
	list := s.Sessions.GetUntracked()
	next := make([]protocol.SessionSnapshot, 0, len(list))
	for _, a := range list {
		if a.ID != id {
			next = append(next, a)
		}
	}
	s.Sessions.Set(next)
	if s.SelectedSessionID.GetUntracked() == id {
		s.StartNewSessionDraft()
	}
	s.releaseSideChatPane(id)
	s.forgetTimeline(id)
	s.Chat.Read.forget(s.Chat.Read.key(id))
}

func (s *AppState) applyStreamEvent(ev protocol.SessionStreamEvent) {
	if ev.SubagentID != "" {
		s.applySubagentStreamEvent(ev)
		return
	}
	if ev.Row != nil {
		sig := s.TimelineSignal(ev.SessionID)
		rows := sig.GetUntracked()
		seq := ev.Row.Sequence
		n := len(rows)
		idx := -1
		if n > 0 && rows[n-1].Sequence == seq {
			idx = n - 1
		} else if n > 0 && seq < rows[n-1].Sequence {
			if pos, found := slices.BinarySearchFunc(rows, seq, func(r protocol.TimelineRow, target int64) int {
				return cmp.Compare(r.Sequence, target)
			}); found {
				idx = pos
			}
		}
		affectsCheckpoint := rowAffectsTurnDiff(ev.Row)
		affectsPrompts := rowAffectsPrompts(ev.Row)
		affectsTodos := rowAffectsTodos(ev.Row)
		affectsPages := rowAffectsPages(ev.Row)
		changed := true
		rowIdx := idx
		switch {
		case ev.Row.Retired:
			if idx >= 0 {
				if rowAffectsTurnDiff(&rows[idx]) {
					affectsCheckpoint = true
				}
				if rowAffectsPrompts(&rows[idx]) {
					affectsPrompts = true
				}
				if rowAffectsTodos(&rows[idx]) {
					affectsTodos = true
				}
				affectsPages = true
				rows = slices.Delete(rows, idx, idx+1)
				rowIdx = idx
			} else {
				changed = false
			}
		case idx >= 0:
			if rowAffectsTurnDiff(&rows[idx]) {
				affectsCheckpoint = true
			}
			if rowAffectsPrompts(&rows[idx]) {
				affectsPrompts = true
			}
			if rowAffectsTodos(&rows[idx]) {
				affectsTodos = true
			}
			if idx < n-1 || rowAffectsPages(&rows[idx]) {
				affectsPages = true
			}
			rows[idx] = *ev.Row
		default:
			if n == 0 || seq > rows[n-1].Sequence {
				rows = append(rows, *ev.Row)
				rowIdx = n
			} else {
				rows, rowIdx = s.placeLiveTimelineRowAt(rows, *ev.Row)
				affectsPages = true
			}
			s.restoreCanceledPrompt(ev.SessionID, *ev.Row)
		}
		if changed {
			if s.timelineMeta == nil {
				s.timelineMeta = make(map[string]*timelineStreamMeta)
			}
			meta := s.timelineMeta[ev.SessionID]
			if meta == nil {
				meta = &timelineStreamMeta{}
				s.timelineMeta[ev.SessionID] = meta
			}
			// The rows came from somewhere else since the last live one, such as a page read after a reconnect: nothing worked out from the ones before holds any longer.
			if replaced := sig.GetUntracked(); meta.slicePtr != sliceHead(replaced) || meta.sliceLen != len(replaced) {
				affectsCheckpoint, affectsPrompts, affectsTodos, affectsPages = true, true, true, true
			}
			meta.applySeq++
			if affectsCheckpoint {
				meta.checkpointSeq++
			}
			if affectsPrompts {
				meta.promptSeq++
			}
			if affectsTodos {
				meta.todoSeq++
			}
			if affectsPages {
				meta.pageSeq++
			}
			meta.slicePtr = sliceHead(rows)
			meta.sliceLen = len(rows)
			sig.Set(rows)
		}
		s.noteLiveTimelineRowDelta(ev.Row, rowIdx, rows)
	}
	s.voiceTurnEnded(ev)
	s.Call.follow(ev)
	if s.Shell != nil && s.Shell.Pages != nil {
		if h := s.Shell.Pages.TurnHaptic(ev); h != 0 {
			s.Scope.PlayHaptic(h)
		}
	}
	if ev.Type == protocol.StreamTurnCompleted {
		if ws := s.SelectedWorkspace(); ws != nil {
			s.RefreshWorkspaceSurface(ws.ID, ws.Cwd, ws.BaseBranch)
			// The turn may have cloned one.
			s.SearchRepositories()
		}
		if !s.Call.active() && s.VoiceModeEnabled.GetUntracked() && (ev.SessionID == s.SelectedSessionID.GetUntracked() || ev.SessionID == s.Speech.VoiceSessionID()) {
			rows := s.TimelineSignal(ev.SessionID).GetUntracked()
			for i := len(rows) - 1; i >= 0; i-- {
				if rows[i].Item.Type == protocol.TimelineAssistantMessage && strings.TrimSpace(rows[i].Item.Text) != "" {
					s.SpeakText(rows[i].Item.Text)
					break
				}
			}
		}
	}
}

func (s *AppState) upsertTerminal(ti protocol.TerminalInfo) {
	if ti.WorkspaceID != "" && ti.WorkspaceID != s.SelectedWorkspaceID.GetUntracked() {
		return
	}
	s.terminalRevision++
	list := append([]protocol.TerminalInfo(nil), s.Terminals.GetUntracked()...)
	for i := range list {
		if list[i].ID == ti.ID {
			list[i] = ti
			s.Terminals.Set(list)
			return
		}
	}
	list = append(list, ti)
	s.Terminals.Set(list)
}

func (s *AppState) upsertScript(st protocol.ScriptStatus) {
	if st.WorkspaceID != s.SelectedWorkspaceID.GetUntracked() {
		return
	}
	list := append([]protocol.ScriptStatus(nil), s.WorkspaceScripts.GetUntracked()...)
	for i := range list {
		if list[i].ScriptID == st.ScriptID {
			if prev := list[i].StartedAt; prev != nil && (st.StartedAt == nil || prev.After(*st.StartedAt) || (prev.Equal(*st.StartedAt) && !list[i].Running && st.Running)) {
				return
			}
			s.scriptRevision++
			list[i] = st
			s.WorkspaceScripts.Set(list)
			return
		}
	}
	s.scriptRevision++
	list = append(list, st)
	s.WorkspaceScripts.Set(list)
}

func (s *AppState) upsertSchedule(sc protocol.Schedule) {
	// The daemon pushes a schedule after each run it starts or settles; the history on screen follows it instead of staying at Running.
	s.mu.Lock()
	shown := s.scheduleRunsFor == sc.ID
	s.mu.Unlock()
	if shown {
		s.LoadScheduleRuns(sc.ID)
	}
	s.scheduleWrites.mark(sc.ID)
	list := append([]protocol.Schedule(nil), s.Schedules.GetUntracked()...)
	for i := range list {
		if list[i].ID == sc.ID {
			list[i] = sc
			s.Schedules.Set(list)
			return
		}
	}
	list = append([]protocol.Schedule{sc}, list...)
	s.Schedules.Set(list)
}
