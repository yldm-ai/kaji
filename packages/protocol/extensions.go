package protocol

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"
)

// GitCloneTimeout bounds a clone on the host. Whoever asks for one waits a little longer, to hear how it ended.
const GitCloneTimeout = 30 * time.Minute

// Extended session message types covering Search, Queue, Profiles, Skills,
// GitHub Forge, Usage, Workflows, Tunnels, Hub, Directory Sync, Push, Speech/Voice,
// Browser automation, and Plugin RPC/Settings.
const (
	// Session Search & Queue
	MsgSessionSearchReq          = "session.search.request"
	MsgSessionSearchResp         = "session.search.response"
	MsgSessionFindByFileReq      = "session.find_by_file.request"
	MsgSessionFindByFileResp     = "session.find_by_file.response"
	MsgSessionFilesReq           = "session.files.request"
	MsgSessionFilesResp          = "session.files.response"
	MsgSessionQueueRemoveReq     = "session.queue.remove.request"
	MsgSessionQueueRemoveResp    = "session.queue.remove.response"
	MsgSessionQueueReorderReq    = "session.queue.reorder.request"
	MsgSessionQueueReorderResp   = "session.queue.reorder.response"
	MsgSessionQueueSendNowReq    = "session.queue.send_now.request"
	MsgSessionQueueSendNowResp   = "session.queue.send_now.response"
	MsgSessionQuestionAnswerReq  = "session.question.answer.request"
	MsgSessionQuestionAnswerResp = "session.question.answer.response"

	// Session Profiles & Skills
	MsgProfileListReq    = "profile.list.request"
	MsgProfileListResp   = "profile.list.response"
	MsgProfileSaveReq    = "profile.save.request"
	MsgProfileSaveResp   = "profile.save.response"
	MsgProfileDeleteReq  = "profile.delete.request"
	MsgProfileDeleteResp = "profile.delete.response"
	MsgSkillListReq      = "skill.list.request"
	MsgSkillListResp     = "skill.list.response"

	// Provider Management (install / version check)
	MsgProviderCheckUpdatesReq  = "provider.updates.check.request"
	MsgProviderCheckUpdatesResp = "provider.updates.check.response"
	MsgProviderInstallReq       = "provider.install.request"
	MsgProviderInstallResp      = "provider.install.response"

	// GitHub Forge & Clone & Worktree
	MsgForgePRListReq      = "checkout.forge.pr.list.request"
	MsgForgePRListResp     = "checkout.forge.pr.list.response"
	MsgForgePRChecksReq    = "checkout.forge.pr.checks.request"
	MsgForgePRChecksResp   = "checkout.forge.pr.checks.response"
	MsgForgeRepoSearchReq  = "forge.repo.search.request"
	MsgForgeRepoSearchResp = "forge.repo.search.response"
	MsgGitCloneReq         = "git.clone.request"
	MsgGitCloneResp        = "git.clone.response"
	MsgWorktreeListReq     = "worktree.list.request"
	MsgWorktreeListResp    = "worktree.list.response"
	MsgWorktreeCreateReq   = "worktree.create.request"
	MsgWorktreeCreateResp  = "worktree.create.response"
	MsgWorktreeRemoveReq   = "worktree.remove.request"
	MsgWorktreeRemoveResp  = "worktree.remove.response"

	// Usage Dashboard
	MsgUsageSnapshotReq  = "usage.snapshot.request"
	MsgUsageSnapshotResp = "usage.snapshot.response"

	// Plugin Settings & RPC
	MsgPluginSettingsGetReq  = "plugin.settings.get.request"
	MsgPluginSettingsGetResp = "plugin.settings.get.response"
	MsgPluginSettingsSetReq  = "plugin.settings.set.request"
	MsgPluginSettingsSetResp = "plugin.settings.set.response"
	MsgPluginInvokeReq       = "plugin.invoke.request"
	MsgPluginInvokeResp      = "plugin.invoke.response"

	// Workflows Engine
	MsgWorkflowListReq         = "workflow.list.request"
	MsgWorkflowListResp        = "workflow.list.response"
	MsgWorkflowSaveReq         = "workflow.save.request"
	MsgWorkflowSaveResp        = "workflow.save.response"
	MsgWorkflowDeleteReq       = "workflow.delete.request"
	MsgWorkflowDeleteResp      = "workflow.delete.response"
	MsgWorkflowRunReq          = "workflow.run.request"
	MsgWorkflowRunResp         = "workflow.run.response"
	MsgWorkflowRunsReq         = "workflow.runs.request"
	MsgWorkflowRunsResp        = "workflow.runs.response"
	MsgWorkflowCancelReq       = "workflow.cancel.request"
	MsgWorkflowCancelResp      = "workflow.cancel.response"
	MsgWorkflowGateResolveReq  = "workflow.gate.resolve.request"
	MsgWorkflowGateResolveResp = "workflow.gate.resolve.response"
	MsgAutomationSeenReq       = "automation.seen.request"
	MsgAutomationSeenResp      = "automation.seen.response"
	MsgWorkflowUpdateEvent     = "workflow_update"

	// automation.alerts lists the AutomationAlerts of the daemon.
	MsgAutomationAlertsReq  = "automation.alerts.request"
	MsgAutomationAlertsResp = "automation.alerts.response"

	// Network Tunnels (Tailscale Funnel / Cloudflared)
	MsgTunnelStatusReq  = "tunnel.status.request"
	MsgTunnelStatusResp = "tunnel.status.response"
	MsgTunnelStartReq   = "tunnel.start.request"
	MsgTunnelStartResp  = "tunnel.start.response"
	MsgTunnelStopReq    = "tunnel.stop.request"
	MsgTunnelStopResp   = "tunnel.stop.response"

	// Hub & Connected Hosts & Directory Sync
	MsgHubHostsReq         = "hub.hosts.list.request"
	MsgHubHostsResp        = "hub.hosts.list.response"
	MsgHubAddHostReq       = "hub.hosts.add.request"
	MsgHubAddHostResp      = "hub.hosts.add.response"
	MsgHubRemoveReq        = "hub.hosts.remove.request"
	MsgHubRemoveResp       = "hub.hosts.remove.response"
	MsgHubProbeReq         = "hub.hosts.probe.request"
	MsgHubProbeResp        = "hub.hosts.probe.response"
	MsgDirSyncReq          = "directory.sync.request"
	MsgDirSyncResp         = "directory.sync.response"
	MsgDirSyncManifestReq  = "directory.sync.manifest.request"
	MsgDirSyncManifestResp = "directory.sync.manifest.response"
	MsgDirSyncReadReq      = "directory.sync.read.request"
	MsgDirSyncReadResp     = "directory.sync.read.response"
	MsgDirSyncApplyReq     = "directory.sync.apply.request"
	MsgDirSyncApplyResp    = "directory.sync.apply.response"

	// Push Notifications
	MsgPushRegisterReq    = "push.register.request"
	MsgPushRegisterResp   = "push.register.response"
	MsgPushUnregisterReq  = "push.unregister.request"
	MsgPushUnregisterResp = "push.unregister.response"
	MsgPushListReq        = "push.list.request"
	MsgPushListResp       = "push.list.response"
	MsgPushTestReq        = "push.test.request"
	MsgPushTestResp       = "push.test.response"

	// Speech / Dictation / Voice
	MsgSpeechStatusReq      = "speech.status.request"
	MsgSpeechStatusResp     = "speech.status.response"
	MsgSpeechTranscribeReq  = "speech.transcribe.request"
	MsgSpeechTranscribeResp = "speech.transcribe.response"
	MsgSpeechSynthesizeReq  = "speech.synthesize.request"
	MsgSpeechSynthesizeResp = "speech.synthesize.response"
	MsgSpeechKeySetReq      = "speech.key.set.request"
	MsgSpeechKeySetResp     = "speech.key.set.response"
	MsgSpeechVoicesReq      = "speech.voices.request"
	MsgSpeechVoicesResp     = "speech.voices.response"

	// Browser Automation Bridge (MCP -> UI WebView)
	MsgBrowserCommandEvent = "browser.command"
	MsgBrowserResultReq    = "browser.result.request"
	MsgBrowserResultResp   = "browser.result.response"

	// Plugin Executable Slash Commands
	MsgPluginExecCommandReq  = "plugins.exec_command.request"
	MsgPluginExecCommandResp = "plugins.exec_command.response"

	// Mid-Turn Session Steer (e.g. Codex turn/steer)
	MsgSessionSteerReq  = "session.steer.request"
	MsgSessionSteerResp = "session.steer.response"

	// Orca ADE Extensions: Board Status, Per-Workspace Env, Live Ports, Parallel Worktree Arena, GitHub Issues
	MsgWorkspaceBoardStatusReq  = "workspace.board_status.set.request"
	MsgWorkspaceBoardStatusResp = "workspace.board_status.set.response"
	MsgWorkspaceEnvGetReq       = "workspace.env.get.request"
	MsgWorkspaceEnvGetResp      = "workspace.env.get.response"
	MsgWorkspaceEnvSetReq       = "workspace.env.set.request"
	MsgWorkspaceEnvSetResp      = "workspace.env.set.response"
	MsgPortsListReq             = "ports.list.request"
	MsgPortsListResp            = "ports.list.response"
	MsgArenaLaunchReq           = "arena.launch.request"
	MsgArenaLaunchResp          = "arena.launch.response"
	MsgArenaAdoptReq            = "arena.adopt.request"
	MsgArenaAdoptResp           = "arena.adopt.response"
	MsgForgeIssueListReq        = "checkout.forge.issues.list.request"
	MsgForgeIssueListResp       = "checkout.forge.issues.list.response"
	MsgLinearIssueListReq       = "checkout.linear.issues.list.request"
	MsgLinearIssueListResp      = "checkout.linear.issues.list.response"
	MsgJiraIssueListReq         = "checkout.jira.issues.list.request"
	MsgJiraIssueListResp        = "checkout.jira.issues.list.response"
)

// --- Session Search & Queue ---

// SearchSessionsRequest searches session titles, messages, tool calls and touched files with the query language in search_query.go. WorkspaceID scopes the search; query fields only narrow inside it.
type SearchSessionsRequest struct {
	Query       string `json:"query"`
	WorkspaceID string `json:"workspaceId,omitempty"`
	Limit       int    `json:"limit,omitempty"`
	Offset      int    `json:"offset,omitempty"`
}

type ChatSearchMatch struct {
	SessionID    string `json:"sessionId"`
	SessionTitle string `json:"sessionTitle"`
	WorkspaceID  string `json:"workspaceId"`
	Provider     string `json:"provider"`
	Archived     bool   `json:"archived,omitempty"`
	Sequence     int64  `json:"sequence"`
	ItemType     string `json:"itemType"`
	// MatchKind is what matched: SearchKindTitle, SearchKindMessage, SearchKindTool or SearchKindFile; Path is the touched file of a file match.
	MatchKind string    `json:"matchKind"`
	Path      string    `json:"path,omitempty"`
	Snippet   string    `json:"snippet"`
	Timestamp time.Time `json:"timestamp"`
}

type SearchSessionsResponse struct {
	Query   string            `json:"query"`
	Matches []ChatSearchMatch `json:"matches"`
	// Warnings word the query tokens that were not used as written (SearchWarning.String).
	Warnings []string `json:"warnings,omitempty"`
	// HasMore reports more matches past Offset+len(Matches).
	HasMore bool `json:"hasMore,omitempty"`
}

// FindSessionsRequest asks which sessions touched files matching Path (an exact path, a directory or a glob), as git blame does for lines. Since and Until take the after:/before: forms (ISO dates, today, 3d).
type FindSessionsRequest struct {
	Path            string `json:"path"`
	Since           string `json:"since,omitempty"`
	Until           string `json:"until,omitempty"`
	Provider        string `json:"provider,omitempty"`
	IncludeArchived bool   `json:"includeArchived,omitempty"`
	WorkspaceID     string `json:"workspaceId,omitempty"`
	Limit           int    `json:"limit,omitempty"`
}

// Sources of a SessionFileTouch.
const (
	SessionFileSourceTool = "tool"
	SessionFileSourceDiff = "diff"
)

// SessionFileTouch is one session's latest recorded change to a file: from an edit or write tool call (SessionFileSourceTool) or from the diff of a finished turn (SessionFileSourceDiff). TurnSeq is the timeline row the change is recorded on.
type SessionFileTouch struct {
	SessionID    string    `json:"sessionId"`
	SessionTitle string    `json:"sessionTitle"`
	WorkspaceID  string    `json:"workspaceId"`
	Path         string    `json:"path"`
	TurnSeq      int64     `json:"turnSeq"`
	Timestamp    time.Time `json:"timestamp"`
	Source       string    `json:"source"`
}

// FindSessionsResponse lists the sessions that touched matching files, newest first.
type FindSessionsResponse struct {
	Path string             `json:"path"`
	Rows []SessionFileTouch `json:"rows"`
}

// SessionFilesRequest asks for the files a session wrote or edited.
type SessionFilesRequest struct {
	SessionID string `json:"sessionId"`
}

// SessionFile is a file a session wrote or edited. Path is relative to the session's folder for a file in it, and TurnSeq the timeline row its last change is recorded on. Deleted is only told of a file in the session's folder.
type SessionFile struct {
	Path      string    `json:"path"`
	Timestamp time.Time `json:"timestamp"`
	TurnSeq   int64     `json:"turnSeq"`
	Deleted   bool      `json:"deleted,omitempty"`
}

// SessionFilesResponse lists a session's files, the last changed first. Truncated means that there are older ones.
type SessionFilesResponse struct {
	Files     []SessionFile `json:"files"`
	Truncated bool          `json:"truncated,omitempty"`
}

type QueueRemoveRequest struct {
	SessionID string `json:"sessionId"`
	MessageID string `json:"messageId"`
}

type QueueReorderRequest struct {
	// ExpectedIDs rejects stale edits when supplied. Older clients may still submit a partial order.
	ExpectedIDs []string `json:"expectedIds,omitempty"`
	SessionID   string   `json:"sessionId"`
	MessageIDs  []string `json:"messageIds"`
}

type QueueSendNowRequest struct {
	SessionID string `json:"sessionId"`
	MessageID string `json:"messageId"`
}

// --- Session Profiles & Skills ---

type SessionProfile struct {
	ID             string                     `json:"id"`
	Name           string                     `json:"name"`
	Description    string                     `json:"description,omitempty"`
	Provider       string                     `json:"provider"`
	Model          string                     `json:"model,omitempty"`
	Mode           string                     `json:"mode,omitempty"`
	ThinkingOption string                     `json:"thinkingOption,omitempty"`
	SystemPrompt   string                     `json:"systemPrompt,omitempty"`
	Skills         []string                   `json:"skills,omitempty"`
	McpServers     map[string]McpServerConfig `json:"mcpServers,omitempty"`
	Builtin        bool                       `json:"builtin,omitempty"`
	UpdatedAt      time.Time                  `json:"updatedAt,omitempty"`
	// ProviderOptions are the profile's provider option controls (feature toggles and selects).
	ProviderOptions map[string]any `json:"providerOptions,omitempty"`
}

type AgentSkill struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Source      string `json:"source"` // "workspace" | "user" | "builtin"
	Path        string `json:"path,omitempty"`
	Content     string `json:"content,omitempty"`
	// Agents are the provider IDs of the agents known to read the folders the skill is in, whether they are installed or not.
	Agents []string `json:"agents,omitempty"`
}

// SkillSwitchAgents are the provider IDs of the agents that DaemonConfig.DisabledSkills holds for. The others have no way to be told for one session.
var SkillSwitchAgents = []string{"claude", "codex", KajiAgentProviderID}

// Folder is the name of the folder the skill is in, by which agents tell skills apart.
func (s AgentSkill) Folder() string {
	_, folder, _ := strings.Cut(s.ID, ":")
	return folder
}

// SetSkillEnabled switches the skill in a folder of this name on or off.
func (c *DaemonConfig) SetSkillEnabled(folder string, on bool) {
	c.DisabledSkills = slices.DeleteFunc(slices.Clone(c.DisabledSkills), func(name string) bool { return name == folder })
	if !on {
		c.DisabledSkills = append(c.DisabledSkills, folder)
	}
}

// SkillEnabled reports whether sessions have the skill sk.
func (c DaemonConfig) SkillEnabled(sk AgentSkill) bool {
	return sk.Path == "" || !slices.Contains(c.DisabledSkills, sk.Folder())
}

// --- GitHub Forge & Worktree ---

type ForgeRepoSummary struct {
	FullName      string `json:"fullName"`
	Description   string `json:"description,omitempty"`
	CloneURL      string `json:"cloneUrl"`
	HTMLURL       string `json:"htmlUrl"`
	DefaultBranch string `json:"defaultBranch,omitempty"`
	Private       bool   `json:"private,omitempty"`
	Stars         int    `json:"stars,omitempty"`
	UpdatedAt     string `json:"updatedAt,omitempty"`
}

type WorktreeEntry struct {
	Path   string `json:"path"`
	Head   string `json:"head"`
	Branch string `json:"branch,omitempty"`
	Bare   bool   `json:"bare,omitempty"`
	Main   bool   `json:"main,omitempty"`
}

// --- Usage Dashboard ---

type UsageMetric struct {
	Label       string  `json:"label"`
	Used        float64 `json:"used,omitempty"`
	Limit       float64 `json:"limit,omitempty"`
	Unit        string  `json:"unit,omitempty"`
	UsedPercent float64 `json:"usedPercent,omitempty"`
	ResetAt     string  `json:"resetAt,omitempty"`
	// ID is the stable window or balance identity ("five_hour", "weekly", "credits") used to merge live observations and to pin windows.
	ID string `json:"id,omitempty"`
	// ShortLabel names the window where space is tight ("5h", "wk").
	ShortLabel string `json:"shortLabel,omitempty"`
	// DurationSeconds is the full length of the quota window when known; the app forecasts pace from it.
	DurationSeconds int64 `json:"durationSeconds,omitempty"`
	// Model names the model family a window counts alone ("opus"), empty for a window that holds for every model.
	Model string `json:"model,omitempty"`
	// Summary marks windows shown in the sidebar usage summary until the user pins windows of their own.
	Summary bool `json:"summary,omitempty"`
	// CostUnknown says of a recorded cost that nobody knows what some of it cost, which Used leaves out.
	CostUnknown bool `json:"costUnknown,omitempty"`
}

type UsageSnapshot struct {
	Provider    string        `json:"provider"`
	Label       string        `json:"label"`
	Status      string        `json:"status"` // "ok" | "unavailable" | "error"; an error can still carry the windows read before it, as of FetchedAt
	Plan        string        `json:"plan,omitempty"`
	UsedPercent float64       `json:"usedPercent,omitempty"`
	CostUSD     float64       `json:"costUsd,omitempty"`
	InputTokens int64         `json:"inputTokens,omitempty"`
	OutputToken int64         `json:"outputTokens,omitempty"`
	Sessions    int           `json:"sessions,omitempty"`
	ResetAt     string        `json:"resetAt,omitempty"`
	Metrics     []UsageMetric `json:"metrics,omitempty"`
	Error       string        `json:"error,omitempty"`
	// ErrorCode names a known reason for Error, so a client can say it in the user's language.
	ErrorCode string `json:"errorCode,omitempty"`
	// CostUnknown says that nobody knows what some turns cost, which CostUSD leaves out.
	CostUnknown bool `json:"costUnknown,omitempty"`
	// AccountCost says that CostUSD is what the provider charged the whole account, which the other computers signed in to it report too.
	AccountCost bool      `json:"accountCost,omitempty"`
	FetchedAt   time.Time `json:"fetchedAt"`
}

// Usage snapshot error codes.
const (
	UsageErrorNoCredentials = "no_credentials"
	UsageErrorNotInstalled  = "not_installed"
	UsageErrorNoQuota       = "no_quota"
	// UsageErrorExpired means the provider no longer accepts the sign-in.
	UsageErrorExpired = "expired"
	// UsageErrorRateLimited means the provider refused to say because it was asked too often.
	UsageErrorRateLimited = "rate_limited"
	// UsageErrorUnreachable means the provider could not be asked, or did not answer with usage.
	UsageErrorUnreachable = "unreachable"
)

// UsagePlanLocalHistory is the plan of a snapshot built from the daemon's own session history.
const UsagePlanLocalHistory = "Local history"

// --- Workflows Engine ---

type WorkflowStep struct {
	BotID       string            `json:"botId,omitempty" yaml:"bot_id,omitempty"`
	WorkspaceID string            `json:"workspaceId,omitempty" yaml:"workspace_id,omitempty"`
	ID          string            `json:"id" yaml:"id"`
	Name        string            `json:"name,omitempty" yaml:"name,omitempty"`
	Kind        string            `json:"kind" yaml:"kind"` // "session" | "bot" | "shell" | "condition" | "parallel" | "delay" | "gate"
	Provider    string            `json:"provider,omitempty" yaml:"provider,omitempty"`
	Model       string            `json:"model,omitempty" yaml:"model,omitempty"`
	Mode        string            `json:"mode,omitempty" yaml:"mode,omitempty"`
	Prompt      string            `json:"prompt,omitempty" yaml:"prompt,omitempty"`
	Command     string            `json:"command,omitempty" yaml:"command,omitempty"`
	Cwd         string            `json:"cwd,omitempty" yaml:"cwd,omitempty"`
	Condition   string            `json:"condition,omitempty" yaml:"condition,omitempty"` // simple expression e.g. "{{steps.check.exitCode}} == 0"
	Choices     GateChoices       `json:"choices,omitempty" yaml:"choices,omitempty"`     // for kind == "gate"
	Then        []WorkflowStep    `json:"then,omitempty" yaml:"then,omitempty"`
	Else        []WorkflowStep    `json:"else,omitempty" yaml:"else,omitempty"`
	Branches    []WorkflowStep    `json:"branches,omitempty" yaml:"branches,omitempty"`
	TimeoutS    int               `json:"timeoutSeconds,omitempty" yaml:"timeout_seconds,omitempty"`
	Env         map[string]string `json:"env,omitempty" yaml:"env,omitempty"`

	WorkflowStateFields `yaml:",inline"`
}

type WorkflowGateState struct {
	StepID      string               `json:"stepId"`
	Prompt      string               `json:"prompt"`
	Choices     []string             `json:"choices"`
	Options     []WorkflowGateChoice `json:"options,omitempty"`
	Summary     string               `json:"summary,omitempty"`
	Recommended string               `json:"recommended,omitempty"`
}

type WorkflowSpec struct {
	ID          string            `json:"id" yaml:"id"`
	Name        string            `json:"name" yaml:"name"`
	Description string            `json:"description,omitempty" yaml:"description,omitempty"`
	Cwd         string            `json:"cwd,omitempty" yaml:"cwd,omitempty"`
	Trigger     string            `json:"trigger,omitempty" yaml:"trigger,omitempty"` // "manual" | "cron:<expr>" | "hook:<event>" | "webhook:<preset>[:<event>,...]"
	Variables   map[string]string `json:"variables,omitempty" yaml:"variables,omitempty"`
	Steps       []WorkflowStep    `json:"steps" yaml:"steps"`
	YAMLSource  string            `json:"yamlSource,omitempty" yaml:"-"`
	UpdatedAt   time.Time         `json:"updatedAt,omitempty" yaml:"-"`
	// Paused keeps the trigger from starting the workflow, which can still be run by hand. Removing the project it works in sets it.
	Paused bool `json:"paused,omitempty" yaml:"-"`

	WorkflowMachineFields `yaml:",inline"`
}

type WorkflowStepRun struct {
	StepID     string     `json:"stepId"`
	Name       string     `json:"name"`
	Kind       string     `json:"kind"`
	Status     string     `json:"status"` // "pending" | "running" | "completed" | "failed" | "skipped"
	SessionID  string     `json:"sessionId,omitempty"`
	Output     string     `json:"output,omitempty"`
	ExitCode   int        `json:"exitCode,omitempty"`
	Error      string     `json:"error,omitempty"`
	StartedAt  time.Time  `json:"startedAt"`
	FinishedAt *time.Time `json:"finishedAt,omitempty"`

	WorkflowAttemptFields
}

type WorkflowRun struct {
	ID          string             `json:"id"`
	WorkflowID  string             `json:"workflowId"`
	Name        string             `json:"name"`
	Status      string             `json:"status"` // "queued" | "running" | "waiting_gate" | "completed" | "failed" | "canceled" | "skipped"
	Cwd         string             `json:"cwd"`
	Variables   map[string]string  `json:"variables,omitempty"`
	Steps       []WorkflowStepRun  `json:"steps"`
	PendingGate *WorkflowGateState `json:"pendingGate,omitempty"`
	Error       string             `json:"error,omitempty"`
	StartedAt   time.Time          `json:"startedAt"`
	FinishedAt  *time.Time         `json:"finishedAt,omitempty"`
	// Automation is AutomationByWorkflow for a run that its trigger started, and empty for one of the user.
	Automation string `json:"automation,omitempty"`
	// Skips is how many starts of a cron trigger in a row a "skipped" run stands for.
	Skips int `json:"skips,omitempty"`
	// Unseen is set on a failed run until the user has seen it or a later run of the workflow succeeds.
	Unseen bool `json:"unseen,omitempty"`

	WorkflowMachineRunFields
}

// --- Network Tunnels ---

type TunnelStatus struct {
	Provider  string     `json:"provider"` // "tailscale" | "cloudflared"
	Installed bool       `json:"installed"`
	Running   bool       `json:"running"`
	PublicURL string     `json:"publicUrl,omitempty"`
	LocalAddr string     `json:"localAddr,omitempty"`
	Error     string     `json:"error,omitempty"`
	StartedAt *time.Time `json:"startedAt,omitempty"`
}

// --- Hub & Connected Hosts & Directory Sync ---

type ConnectedHost struct {
	ID            string     `json:"id"`
	Name          string     `json:"name"`
	URL           string     `json:"url"`
	AuthToken     string     `json:"authToken,omitempty"`
	Status        string     `json:"status"` // "online" | "offline" | "unknown" | "connecting" | "error" | "disabled" | "busy", which is on but does not answer in time
	ServerID      string     `json:"serverId,omitempty"`
	Version       string     `json:"version,omitempty"`
	SessionsCount int        `json:"sessionsCount,omitempty"`
	LatencyMs     int64      `json:"latencyMs,omitempty"`
	LastSeenAt    *time.Time `json:"lastSeenAt,omitempty"`
	CreatedAt     time.Time  `json:"createdAt"`
	Disabled      bool       `json:"disabled,omitempty"` // opt out of the persistent daemon link
	Error         string     `json:"error,omitempty"`    // last link error (identity mismatch, auth, unreachable)
	// FromFleet marks a host that another daemon told this one about, not a user.
	FromFleet bool `json:"fromFleet,omitempty"`
	// EntryAddresses and EntryKey are where a paired device can enter the fleet by this host instead, see FleetMember.
	EntryAddresses string `json:"entryAddresses,omitempty"`
	EntryKey       string `json:"entryKey,omitempty"`
}

// FindConnectedHost returns the host that ref means: its ID or server ID, or its name in any case. A name that several hosts share is an error, since a guess could send files or a session to the wrong computer.
func FindConnectedHost(hosts []ConnectedHost, ref string) (ConnectedHost, error) {
	ref = strings.TrimSpace(ref)
	var named []ConnectedHost
	for _, h := range hosts {
		if ref != "" && (h.ID == ref || h.ServerID == ref) {
			return h, nil
		}
		if strings.EqualFold(h.Name, ref) {
			named = append(named, h)
		}
	}
	switch {
	case ref == "" || len(named) == 0:
		return ConnectedHost{}, fmt.Errorf("connected host %q not found", ref)
	case len(named) == 1:
		return named[0], nil
	}
	ids := make([]string, len(named))
	for i, h := range named {
		ids[i] = cmp.Or(h.ID, h.ServerID)
	}
	return ConnectedHost{}, fmt.Errorf("%d connected hosts are called %q, use an ID: %s", len(named), ref, strings.Join(ids, ", "))
}

type DirectorySyncRequest struct {
	SourceDir    string   `json:"sourceDir"`
	TargetDir    string   `json:"targetDir"`
	TargetHostID string   `json:"targetHostId,omitempty"` // optional ConnectedHost ID for remote WS sync
	Direction    string   `json:"direction,omitempty"`    // "push" (default) | "pull"
	Include      []string `json:"include,omitempty"`      // has never narrowed a sync, so the daemon refuses a request that has it
	Exclude      []string `json:"exclude,omitempty"`
	DeleteExtra  bool     `json:"deleteExtra,omitempty"`
	DryRun       bool     `json:"dryRun,omitempty"`
}

type DirectorySyncResult struct {
	Copied   []string `json:"copied,omitempty"`
	Updated  []string `json:"updated,omitempty"`
	Deleted  []string `json:"deleted,omitempty"`
	Skipped  int      `json:"skipped,omitempty"`
	Bytes    int64    `json:"bytes,omitempty"`
	DryRun   bool     `json:"dryRun,omitempty"`
	Remote   bool     `json:"remote,omitempty"`
	HostName string   `json:"hostName,omitempty"`
	// LeftOut names the source's files that the target has no place for: at or behind a link or special file, or beside a file whose name its disk does not tell from theirs.
	LeftOut []string `json:"leftOut,omitempty"`
	// TargetReadError is the first part of the target that could not be read, whose extra files are neither named nor deleted.
	TargetReadError string `json:"targetReadError,omitempty"`
}

type DirSyncFileMeta struct {
	RelPath string `json:"relPath"`
	Size    int64  `json:"size"`
	SHA256  string `json:"sha256"`
	Mode    uint32 `json:"mode"`
	ModTime int64  `json:"modTime"`
}

type DirSyncManifestRequest struct {
	Dir     string   `json:"dir"`
	Exclude []string `json:"exclude,omitempty"`
}

type DirSyncManifestResponse struct {
	Files []DirSyncFileMeta `json:"files,omitempty"`
	// Found tells an empty directory from one that does not exist. Older daemons never set it.
	Found bool `json:"found,omitempty"`
	// LeftOut names the links, special files, excluded entries and files of the host's own Kaji database that are not in Files.
	LeftOut []string `json:"leftOut,omitempty"`
	// FoldsCase tells that the disk takes names that differ only in case for the same file.
	FoldsCase bool `json:"foldsCase,omitempty"`
	// FoldsForm tells that the disk takes the composed and the decomposed spelling of an accented letter for the same name.
	FoldsForm bool `json:"foldsForm,omitempty"`
	// ReadError is the first part of the directory that could not be read, so Files is incomplete.
	ReadError string `json:"readError,omitempty"`
}

type DirSyncReadRequest struct {
	Dir   string   `json:"dir"`
	Paths []string `json:"paths"`
}

type DirSyncFilePayload struct {
	RelPath       string `json:"relPath"`
	Mode          uint32 `json:"mode"`
	ContentBase64 string `json:"contentBase64"`
}

type DirSyncReadResponse struct {
	Files []DirSyncFilePayload `json:"files,omitempty"`
}

type DirSyncApplyRequest struct {
	Dir         string               `json:"dir"`
	Files       []DirSyncFilePayload `json:"files,omitempty"`
	DeletePaths []string             `json:"deletePaths,omitempty"`
	// DryRun only checks whether the changes can be made; the files need no content then. Older daemons check the paths alone.
	DryRun bool `json:"dryRun,omitempty"`
}

type DirSyncApplyResponse struct {
	Written int   `json:"written"`
	Deleted int   `json:"deleted"`
	Bytes   int64 `json:"bytes"`
}

// --- Push Notifications ---

type PushDevice struct {
	Token        string    `json:"token"`
	Platform     string    `json:"platform"` // "ios" | "android" | "macos" | "web" | "webhook"
	DeviceName   string    `json:"deviceName,omitempty"`
	EndpointURL  string    `json:"endpointUrl,omitempty"`
	RegisteredAt time.Time `json:"registeredAt"`
	// Preferences filters which attention pushes reach this device; nil means the defaults.
	Preferences *NotificationPreferences `json:"preferences,omitempty"`
}

// --- Speech / Dictation / Voice ---

type SpeechStatus struct {
	Enabled     bool   `json:"enabled"`
	STTReady    bool   `json:"sttReady"`
	TTSReady    bool   `json:"ttsReady"`
	STTProvider string `json:"sttProvider"` // "openai" | "whisper-cli" | "native"
	TTSProvider string `json:"ttsProvider"` // "openai" | "macos-say" | "none"
	Model       string `json:"model,omitempty"`
	Voice       string `json:"voice,omitempty"`
	// Per-site resolution (dictation / voiceMode) and the local model directory.
	Dictation *SpeechSiteStatus `json:"dictation,omitempty"`
	VoiceMode *SpeechSiteStatus `json:"voiceMode,omitempty"`
	// ReadAloud has the voice only. Hosts that do not know SpeechSiteReadAloud leave it out.
	ReadAloud      *SpeechSiteStatus `json:"readAloud,omitempty"`
	LocalModelsDir string            `json:"localModelsDir,omitempty"`
	// KeySet means that the host keeps a key that was entered for the speech service of its settings.
	KeySet bool `json:"keySet,omitempty"`
}

// SpeechKeySetRequest gives the host the key of the speech service, for the addresses of its settings only. An empty one removes it. No answer ever holds it.
type SpeechKeySetRequest struct {
	Key string `json:"key"`
}

// SpeechVoice is one of the voices of the speech service. Name is empty when it has no other than ID.
type SpeechVoice struct {
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
}

type SpeechTranscribeRequest struct {
	AudioBase64 string `json:"audioBase64"`
	MimeType    string `json:"mimeType,omitempty"` // "audio/wav" | "audio/webm"
	Language    string `json:"language,omitempty"`
	Site        string `json:"site,omitempty"` // "dictation" (default) | "voiceMode" | "dictationStandIn" | "voiceModeStandIn"
}

type SpeechTranscribeResponse struct {
	Text     string `json:"text"`
	Provider string `json:"provider,omitempty"`
}

type SpeechSynthesizeRequest struct {
	Text  string `json:"text"`
	Voice string `json:"voice,omitempty"`
	Site  string `json:"site,omitempty"` // "voiceMode" (default) | "readAloud" | "dictation" | "call"
}

type SpeechSynthesizeResponse struct {
	AudioBase64 string `json:"audioBase64,omitempty"`
	MimeType    string `json:"mimeType,omitempty"`
	Provider    string `json:"provider,omitempty"`
	SpokenLocal bool   `json:"spokenLocal,omitempty"`
}

// --- Browser Automation Bridge ---

type BrowserCommand struct {
	ID     string  `json:"id"`
	Action string  `json:"action"` // "navigate" | "evaluate" | "click" | "type" | "key" | "reload" | "get_url"
	URL    string  `json:"url,omitempty"`
	Script string  `json:"script,omitempty"`
	Text   string  `json:"text,omitempty"`
	Key    string  `json:"key,omitempty"`
	X      float64 `json:"x,omitempty"`
	Y      float64 `json:"y,omitempty"`
}

type BrowserCommandResult struct {
	ID     string `json:"id"`
	OK     bool   `json:"ok"`
	Result string `json:"result,omitempty"`
	URL    string `json:"url,omitempty"`
	Error  string `json:"error,omitempty"`
}

// --- Plugin Command Execution ---

type PluginExecCommandRequest struct {
	Command string `json:"command"`
	Args    string `json:"args,omitempty"`
	Cwd     string `json:"cwd,omitempty"`
}

type PluginCommandResult struct {
	PluginID string `json:"pluginId"`
	Command  string `json:"command"`
	Stdout   string `json:"stdout,omitempty"`
	Stderr   string `json:"stderr,omitempty"`
	Prompt   string `json:"prompt,omitempty"`
	ExitCode int    `json:"exitCode"`
}

type SteerSessionRequest struct {
	SessionID string `json:"sessionId"`
	Text      string `json:"text"`
	// ClientMessageID makes the steer idempotent, as SendSessionMessageRequest's does, on daemons with ServerFeatures.IdempotentSteer; a steer and a message with the same ID and text are one message.
	ClientMessageID string `json:"clientMessageId,omitempty"`
}

// --- Orca ADE Extensions ---

type WorkspaceBoardStatusRequest struct {
	WorkspaceID string               `json:"workspaceId"`
	Status      WorkspaceBoardStatus `json:"status"`
}

type WorkspaceEnvRequest struct {
	WorkspaceID string            `json:"workspaceId"`
	Env         map[string]string `json:"env,omitempty"`
	SyncDotEnv  bool              `json:"syncDotEnv,omitempty"`
	// Names limits a change to these variables: one that Env has gets its value, any other is removed, and what else was set stays. Older daemons ignore it and make the variables exactly Env, so Env still has to hold them all.
	Names []string `json:"names,omitempty"`
}

type WorkspaceEnvResponse struct {
	WorkspaceID string            `json:"workspaceId"`
	Env         map[string]string `json:"env"`
	DotEnvPath  string            `json:"dotEnvPath,omitempty"`
	// DotEnvError says why Env lacks the variables of a .env file that is there but could not be read.
	DotEnvError string `json:"dotEnvError,omitempty"`
	// Unused names the variables of .env that terminals, scripts and other processes do not get, because they steer programs, such as PATH: the user sets those in Kaji, a repository cannot.
	Unused []string `json:"unused,omitempty"`
	// Secrets names the secrets in effect for the workspace, which processes get over Env; never their values.
	Secrets []SecretInfo `json:"secrets,omitempty"`
}

type ListeningPort struct {
	Port        int    `json:"port"`
	PID         int    `json:"pid"`
	Process     string `json:"process"`
	Address     string `json:"address"`
	URL         string `json:"url"`
	Cwd         string `json:"cwd,omitempty"`
	WorkspaceID string `json:"workspaceId,omitempty"`
}

type PortsListRequest struct {
	WorkspaceID string `json:"workspaceId,omitempty"`
	Cwd         string `json:"cwd,omitempty"`
}

type ArenaSlot struct {
	Provider       string `json:"provider"`
	Model          string `json:"model,omitempty"`
	Mode           string `json:"mode,omitempty"`
	ThinkingOption string `json:"thinkingOption,omitempty"`
	Label          string `json:"label,omitempty"`
}

type ArenaLaunchRequest struct {
	Rules           []AppliedRule       `json:"rules,omitempty"`
	Attachments     []SessionAttachment `json:"attachments,omitempty"`
	IdempotencyKey  string              `json:"idempotencyKey,omitempty"`
	BaseWorkspaceID string              `json:"baseWorkspaceId,omitempty"`
	Cwd             string              `json:"cwd,omitempty"`
	Title           string              `json:"title,omitempty"`
	Prompt          string              `json:"prompt"`
	BaseBranch      string              `json:"baseBranch,omitempty"`
	Slots           []ArenaSlot         `json:"slots"`
	// Check is a command that judges each entry's work (ArenaCheck).
	Check string `json:"check,omitempty"`
}

type ArenaLane struct {
	Workspace Workspace        `json:"workspace"`
	Session   *SessionSnapshot `json:"session,omitempty"`
}

type ArenaLaneFailure struct {
	Index int    `json:"index"`
	Label string `json:"label"`
	Error string `json:"error"`
	// Final marks a failure that launching again with the same key only repeats.
	Final bool `json:"final,omitempty"`
}

type ArenaLaunchResponse struct {
	Failures []ArenaLaneFailure `json:"failures,omitempty"`
	GroupID  string             `json:"groupId"`
	Prompt   string             `json:"prompt"`
	Lanes    []ArenaLane        `json:"lanes"`
}

type ArenaAdoptRequest struct {
	WinnerWorkspaceID string `json:"winnerWorkspaceId"`
	ArchiveLosers     bool   `json:"archiveLosers"`
}

type ArenaAdoptResponse struct {
	WinnerWorkspaceID string   `json:"winnerWorkspaceId"`
	MergedBranch      string   `json:"mergedBranch,omitempty"`
	TargetCwd         string   `json:"targetCwd,omitempty"`
	ArchivedIDs       []string `json:"archivedIds,omitempty"`
	Message           string   `json:"message"`
}

type ForgeIssue struct {
	Provider   string    `json:"provider,omitempty"`
	Identifier string    `json:"identifier,omitempty"`
	Number     int       `json:"number"`
	Title      string    `json:"title"`
	Body       string    `json:"body,omitempty"`
	State      string    `json:"state"`
	URL        string    `json:"url"`
	Author     string    `json:"author,omitempty"`
	Labels     []string  `json:"labels,omitempty"`
	UpdatedAt  time.Time `json:"updatedAt"`
}

type ForgeIssueListRequest struct {
	Cwd   string `json:"cwd"`
	State string `json:"state,omitempty"` // "open" | "closed" | "all"
	Limit int    `json:"limit,omitempty"`
}
