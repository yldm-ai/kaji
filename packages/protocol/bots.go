package protocol

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Orca Bots RPC message types and real-time events.
const (
	MsgBotListReq         = "bot.list.request"
	MsgBotListResp        = "bot.list.response"
	MsgBotGetReq          = "bot.get.request"
	MsgBotGetResp         = "bot.get.response"
	MsgBotCreateReq       = "bot.create.request"
	MsgBotCreateResp      = "bot.create.response"
	MsgBotUpdateReq       = "bot.update.request"
	MsgBotUpdateResp      = "bot.update.response"
	MsgBotSetPrimaryReq   = "bot.primary.set.request"
	MsgBotSetPrimaryResp  = "bot.primary.set.response"
	MsgBotDeleteReq       = "bot.delete.request"
	MsgBotDeleteResp      = "bot.delete.response"
	MsgBotTemplatesReq    = "bot.templates.request"
	MsgBotTemplatesResp   = "bot.templates.response"
	MsgBotChatReq         = "bot.chat.request"
	MsgBotChatResp        = "bot.chat.response"
	MsgBotCallReq         = "bot.call.request"
	MsgBotCallResp        = "bot.call.response"
	MsgBotWorkerSpawnReq  = "bot.worker.spawn.request"
	MsgBotWorkerSpawnResp = "bot.worker.spawn.response"

	MsgBotMemoryGetReq       = "bot.memory.get.request"
	MsgBotMemoryGetResp      = "bot.memory.get.response"
	MsgBotSoulSetReq         = "bot.soul.set.request"
	MsgBotSoulSetResp        = "bot.soul.set.response"
	MsgBotMemorySetReq       = "bot.memory.set.request"
	MsgBotMemorySetResp      = "bot.memory.set.response"
	MsgBotMemoryTopicSetReq  = "bot.memory.topic.set.request"
	MsgBotMemoryTopicSetResp = "bot.memory.topic.set.response"
	MsgBotSkillSetReq        = "bot.skill.set.request"
	MsgBotSkillSetResp       = "bot.skill.set.response"
	MsgBotMemoryUpkeepReq    = "bot.memory.upkeep.request"
	MsgBotMemoryUpkeepResp   = "bot.memory.upkeep.response"
	MsgBotMemoryUndoReq      = "bot.memory.undo.request"
	MsgBotMemoryUndoResp     = "bot.memory.undo.response"

	MsgBotItemListReq      = "bot.item.list.request"
	MsgBotItemListResp     = "bot.item.list.response"
	MsgBotItemUpsertReq    = "bot.item.upsert.request"
	MsgBotItemUpsertResp   = "bot.item.upsert.response"
	MsgBotItemReplyReq     = "bot.item.reply.request"
	MsgBotItemReplyResp    = "bot.item.reply.response"
	MsgBotItemReassignReq  = "bot.item.reassign.request"
	MsgBotItemReassignResp = "bot.item.reassign.response"
	MsgBotItemDeleteReq    = "bot.item.delete.request"
	MsgBotItemDeleteResp   = "bot.item.delete.response"

	MsgBotLookAroundReq         = "bot.look_around.run.request"
	MsgBotLookAroundResp        = "bot.look_around.run.response"
	MsgBotSuggestionListReq     = "bot.suggestion.list.request"
	MsgBotSuggestionListResp    = "bot.suggestion.list.response"
	MsgBotSuggestionAcceptReq   = "bot.suggestion.accept.request"
	MsgBotSuggestionAcceptResp  = "bot.suggestion.accept.response"
	MsgBotSuggestionDismissReq  = "bot.suggestion.dismiss.request"
	MsgBotSuggestionDismissResp = "bot.suggestion.dismiss.response"

	MsgBotGroupListReq        = "bot.group.list.request"
	MsgBotGroupListResp       = "bot.group.list.response"
	MsgBotGroupUpsertReq      = "bot.group.upsert.request"
	MsgBotGroupUpsertResp     = "bot.group.upsert.response"
	MsgBotGroupDeleteReq      = "bot.group.delete.request"
	MsgBotGroupDeleteResp     = "bot.group.delete.response"
	MsgBotGroupMessagesReq    = "bot.group.messages.request"
	MsgBotGroupMessagesResp   = "bot.group.messages.response"
	MsgBotGroupSendReq        = "bot.group.send.request"
	MsgBotGroupSendResp       = "bot.group.send.response"
	MsgBotGroupStopReq        = "bot.group.stop.request"
	MsgBotGroupStopResp       = "bot.group.stop.response"
	MsgBotGroupClearReq       = "bot.group.clear.request"
	MsgBotGroupClearResp      = "bot.group.clear.response"
	MsgBotGroupContinueReq    = "bot.group.continue.request"
	MsgBotGroupContinueResp   = "bot.group.continue.response"
	MsgBotGroupMemoryGetReq   = "bot.group.memory.get.request"
	MsgBotGroupMemoryGetResp  = "bot.group.memory.get.response"
	MsgBotGroupMemorySetReq   = "bot.group.memory.set.request"
	MsgBotGroupMemorySetResp  = "bot.group.memory.set.response"
	MsgBotGroupFileWriteReq   = "bot.group.file.write.request"
	MsgBotGroupFileWriteResp  = "bot.group.file.write.response"
	MsgBotGroupFileDeleteReq  = "bot.group.file.delete.request"
	MsgBotGroupFileDeleteResp = "bot.group.file.delete.response"

	MsgBotAccessListReq       = "bot.access.list.request"
	MsgBotAccessListResp      = "bot.access.list.response"
	MsgBotAccessAddReq        = "bot.access.add.request"
	MsgBotAccessAddResp       = "bot.access.add.response"
	MsgBotAccessRemoveReq     = "bot.access.remove.request"
	MsgBotAccessRemoveResp    = "bot.access.remove.response"
	MsgBotAccessOwnerOnlyReq  = "bot.access.owner_only.request"
	MsgBotAccessOwnerOnlyResp = "bot.access.owner_only.response"

	MsgBotConnectorListReq       = "bot.connector.list.request"
	MsgBotConnectorListResp      = "bot.connector.list.response"
	MsgBotConnectorUpsertReq     = "bot.connector.upsert.request"
	MsgBotConnectorUpsertResp    = "bot.connector.upsert.response"
	MsgBotConnectorRotateKeyReq  = "bot.connector.rotate_key.request"
	MsgBotConnectorRotateKeyResp = "bot.connector.rotate_key.response"
	MsgBotConnectorDeleteReq     = "bot.connector.delete.request"
	MsgBotConnectorDeleteResp    = "bot.connector.delete.response"
	MsgBotAppScanStartReq        = "bot.app_scan.start.request" // with a BotConnector, like an upsert
	MsgBotAppScanStartResp       = "bot.app_scan.start.response"
	MsgBotAppScanFinishReq       = "bot.app_scan.finish.request"
	MsgBotAppScanFinishResp      = "bot.app_scan.finish.response"
	MsgBotChatListReq            = "bot.chat.list.request"
	MsgBotChatListResp           = "bot.chat.list.response"
	MsgBotChatSendReq            = "bot.chat.send.request"
	MsgBotChatSendResp           = "bot.chat.send.response"
	MsgBotChatSetReq             = "bot.chat.set.request"
	MsgBotChatSetResp            = "bot.chat.set.response"

	MsgBotImportScanReq   = "bot.import.scan.request"
	MsgBotImportScanResp  = "bot.import.scan.response"
	MsgBotImportApplyReq  = "bot.import.apply.request"
	MsgBotImportApplyResp = "bot.import.apply.response"

	// Broadcast events pushed to subscribed clients when bot state changes.
	MsgBotChangedEvent           = "bot.changed"
	MsgBotItemChangedEvent       = "bot.item.changed"
	MsgBotGroupChangedEvent      = "bot.group.changed"
	MsgBotGroupMessageEvent      = "bot.group.message"
	MsgBotSuggestionChangedEvent = "bot.suggestion.changed"
)

// BotPermissionMode governs what actions a bot's session conversations may run without asking.
type BotPermissionMode string

const (
	BotPermAsk         BotPermissionMode = "ask"
	BotPermAcceptEdits BotPermissionMode = "accept_edits"
	BotPermAuto        BotPermissionMode = "auto"
	BotPermFull        BotPermissionMode = "full"
)

// BotMemoryUpkeepFrequency configures scheduled memory tidy-up runs.
type BotMemoryUpkeepFrequency string

const (
	BotMemoryUpkeepDaily  BotMemoryUpkeepFrequency = "daily"
	BotMemoryUpkeepWeekly BotMemoryUpkeepFrequency = "weekly"
	BotMemoryUpkeepOff    BotMemoryUpkeepFrequency = "off"
)

// BotItemStatus classifies a bot work item on the bot's Home panel.
type BotItemStatus string

const (
	BotItemNeedsYou   BotItemStatus = "needs_you"
	BotItemInProgress BotItemStatus = "in_progress"
	BotItemWaiting    BotItemStatus = "waiting"
	BotItemPlanned    BotItemStatus = "planned"
	BotItemClosed     BotItemStatus = "closed"
)

// BotItemStatuses are all of them, in the order of the lists that group work items. An item with another one shows up in no list.
var BotItemStatuses = []BotItemStatus{BotItemNeedsYou, BotItemInProgress, BotItemWaiting, BotItemPlanned, BotItemClosed}

// BotSuggestionStatus tracks a read-only Look Around suggestion.
type BotSuggestionStatus string

const (
	BotSuggestionOpen      BotSuggestionStatus = "open"
	BotSuggestionAccepted  BotSuggestionStatus = "accepted"
	BotSuggestionDismissed BotSuggestionStatus = "dismissed"
)

// BotConnectorKind names a connector attached to a bot.
type BotConnectorKind string

const (
	BotConnectorSlack   BotConnectorKind = "slack"
	BotConnectorGitHub  BotConnectorKind = "github"
	BotConnectorLinear  BotConnectorKind = "linear"
	BotConnectorGoogle  BotConnectorKind = "google"
	BotConnectorWebhook BotConnectorKind = "webhook"
	BotConnectorMCP     BotConnectorKind = "mcp"
	// BotConnectorTelegram reads and answers messages as a Telegram bot. The daemon fetches them, so it needs no public address. SigningSecret holds the bot's token, ChannelOrRepo the ID of the only chat it listens to, when set.
	BotConnectorTelegram BotConnectorKind = "telegram"
	// BotConnectorDiscord is the same for a Discord bot.
	BotConnectorDiscord BotConnectorKind = "discord"
	// BotConnectorFeishu is the bot of an app in Feishu. AppID names the app and SigningSecret holds its secret.
	BotConnectorFeishu BotConnectorKind = "feishu"
	// BotConnectorLark is the same in Lark, which is Feishu outside of China and has its own accounts.
	BotConnectorLark BotConnectorKind = "lark"
	// BotConnectorDingTalk is the robot of an app in DingTalk. AppID holds the app's Client ID and SigningSecret its Client Secret.
	BotConnectorDingTalk BotConnectorKind = "dingtalk"
	// BotConnectorPlugin brings the messages of a chat service that Kaji does not know itself, through the installed plugin that AppID names. It has no secret. Who Can Ask holds chats instead of people here, each as PluginChatPrincipal, and never everybody.
	BotConnectorPlugin BotConnectorKind = "plugin"
)

// BotConnectorKinds are all kinds of connectors, which are also the sources that a BotAccessRule can name.
var BotConnectorKinds = []BotConnectorKind{
	BotConnectorSlack, BotConnectorGitHub, BotConnectorLinear, BotConnectorGoogle, BotConnectorWebhook, BotConnectorMCP,
	BotConnectorTelegram, BotConnectorDiscord, BotConnectorFeishu, BotConnectorLark, BotConnectorDingTalk, BotConnectorPlugin,
}

// PluginChatPrincipal names a chat of a plugin in Who Can Ask. The plugin is part of it, so that no other plugin can bring messages under the same ID.
func PluginChatPrincipal(pluginID, chat string) string { return pluginID + ":" + chat }

// CutPluginChat is the reverse of PluginChatPrincipal.
func CutPluginChat(principal string) (pluginID, chat string, ok bool) {
	pluginID, chat, ok = strings.Cut(principal, ":")
	return pluginID, chat, ok && pluginID != "" && chat != ""
}

// ChatService reports whether k connects a bot to people who write to it in another app.
func (k BotConnectorKind) ChatService() bool {
	return k == BotConnectorTelegram || k == BotConnectorDiscord || k == BotConnectorPlugin || k.NeedsApp()
}

// Inbound reports whether k gives a bot what another service sends to its address.
func (k BotConnectorKind) Inbound() bool {
	switch k {
	case BotConnectorWebhook, BotConnectorGitHub, BotConnectorSlack, BotConnectorLinear:
		return true
	}
	return false
}

// NeedsApp reports whether the bot belongs to an app, which has an ID and a secret instead of one token.
func (k BotConnectorKind) NeedsApp() bool {
	return k == BotConnectorFeishu || k == BotConnectorLark || k == BotConnectorDingTalk
}

// BotsConfig holds daemon-wide Orca Bots settings under DaemonConfig.
type BotsConfig struct {
	// Disabled turns off the Bots feature globally (hiding Bots in UI and pausing bot runs without deleting bot folders).
	Disabled bool `json:"disabled,omitempty" yaml:"disabled,omitempty"`
	// PrimaryBotID identifies the optional global Main / Chief-of-Staff bot that can orchestrate other bots and create groups.
	PrimaryBotID string `json:"primaryBotId,omitempty" yaml:"primary_bot_id,omitempty"`
	// DefaultPermissionMode is given to new bots for which nobody chooses one ("ask", "accept_edits", "auto", "full"). Without it they follow the default mode of their provider.
	DefaultPermissionMode BotPermissionMode `json:"defaultPermissionMode,omitempty" yaml:"default_permission_mode,omitempty"`
	// DefaultLookAroundHours sets the default read-only Look Around interval in hours (default 4, 0 disables).
	DefaultLookAroundHours int `json:"defaultLookAroundHours,omitempty" yaml:"default_look_around_hours,omitempty"`
	// DefaultMemoryUpkeep sets the default nightly memory upkeep frequency ("daily", "weekly", "off").
	DefaultMemoryUpkeep BotMemoryUpkeepFrequency `json:"defaultMemoryUpkeep,omitempty" yaml:"default_memory_upkeep,omitempty"`
}

// EffectiveEnabled reports whether Orca Bots are enabled on this daemon.
func (c BotsConfig) EffectiveEnabled() bool {
	return !c.Disabled
}

// EffectivePermissionMode returns the normalized default permission mode. Full stands for the default of most providers when none is set.
func (c BotsConfig) EffectivePermissionMode() BotPermissionMode {
	switch c.DefaultPermissionMode {
	case BotPermAsk, BotPermAcceptEdits, BotPermAuto, BotPermFull:
		return c.DefaultPermissionMode
	default:
		return BotPermFull
	}
}

// EffectiveLookAroundHours returns the default Look Around interval in hours (4 when unset, 0 when explicitly off via < 0).
func (c BotsConfig) EffectiveLookAroundHours() int {
	if c.DefaultLookAroundHours < 0 {
		return 0
	}
	if c.DefaultLookAroundHours == 0 {
		return 4
	}
	return c.DefaultLookAroundHours
}

// EffectiveMemoryUpkeep returns the normalized default memory upkeep frequency.
func (c BotsConfig) EffectiveMemoryUpkeep() BotMemoryUpkeepFrequency {
	switch c.DefaultMemoryUpkeep {
	case BotMemoryUpkeepDaily, BotMemoryUpkeepWeekly, BotMemoryUpkeepOff:
		return c.DefaultMemoryUpkeep
	default:
		return BotMemoryUpkeepDaily
	}
}

// Bot is a persistent, folder-backed AI teammate with its own soul, memory, abilities, items, automations, and connectors.
type Bot struct {
	ID                 string                   `json:"id"`
	Handle             string                   `json:"handle"`
	Name               string                   `json:"name"`
	Purpose            string                   `json:"purpose,omitempty"`
	Mascot             string                   `json:"mascot,omitempty"`
	AvatarColor        string                   `json:"avatarColor,omitempty"`
	Provider           string                   `json:"provider"`
	Model              string                   `json:"model,omitempty"`
	PermissionMode     BotPermissionMode        `json:"permissionMode"`
	Paused             bool                     `json:"paused,omitempty"`
	IsPrimary          bool                     `json:"isPrimary,omitempty"`
	TemplateID         string                   `json:"templateId,omitempty"`
	Dir                string                   `json:"dir,omitempty"`
	HomeSessionID      string                   `json:"homeSessionId,omitempty"`
	LookAroundEnabled  bool                     `json:"lookAroundEnabled"`
	LookAroundHours    int                      `json:"lookAroundHours"`
	MemoryUpkeep       BotMemoryUpkeepFrequency `json:"memoryUpkeep"`
	LastLookAroundAt   *time.Time               `json:"lastLookAroundAt,omitempty"`
	LastMemoryUpkeepAt *time.Time               `json:"lastMemoryUpkeepAt,omitempty"`
	NeedsYouCount      int                      `json:"needsYouCount,omitempty"`
	OpenItemsCount     int                      `json:"openItemsCount,omitempty"`
	OpenSuggestions    int                      `json:"openSuggestions,omitempty"`
	ActiveWorkers      int                      `json:"activeWorkers,omitempty"`
	CreatedAt          time.Time                `json:"createdAt"`
	UpdatedAt          time.Time                `json:"updatedAt"`
	// Order is the bot's place by hand, from 1 on. It is zero without one (see SortBots).
	Order int `json:"order,omitempty"`
	// WaitingOn is the ID of the bot whose answer a blocked item of this one waits for, empty when none does.
	WaitingOn string `json:"waitingOn,omitempty"`
	// Held is what the bot takes up only in its own folder, until the owner chooses a project for it or has seen it. It is an AutomationAlert.
	Held BotHeldWork `json:"held,omitzero"`
	// DefaultAgent marks the bot the host made by itself while nobody has chosen Provider and Model for it. They follow what the host starts new work with.
	DefaultAgent bool `json:"defaultAgent,omitempty"`
	// HostMade marks the bot the host made by itself, also once somebody chose Provider or Model for it. A bot from before this field has it only while DefaultAgent is set.
	HostMade bool `json:"hostMade,omitempty"`
	// PermissionModeChosen says that the owner chose PermissionMode explicitly (see FollowsProviderMode).
	PermissionModeChosen bool `json:"permissionModeChosen,omitempty"`
	// HadPerson is set once somebody who can be alone with the bot was let in, and stays when they are removed. The first one gets BotReachAll with their rule, nobody after does by themselves.
	HadPerson bool `json:"hadPerson,omitempty"`
}

// BotPermissionFor is the permission mode of a bot that follows a provider with this default session mode.
func BotPermissionFor(defaultModeID string) BotPermissionMode {
	switch defaultModeID {
	case SessionModeFullAccess:
		return BotPermFull
	case SessionModeAuto:
		return BotPermAuto
	}
	return BotPermAsk
}

// FollowsProviderMode reports whether nobody chose the permission mode of b, so that it is the default one of its provider. BotPermAsk without PermissionModeChosen is no choice: every client sent it for a new bot. The other modes were picked by somebody, unless the host made the bot.
// Note: see .agents/notes/implemented/bug-fix/2026-12-27-everyapi-sessions-do-not-ask.md.
func (b *Bot) FollowsProviderMode() bool {
	return !b.PermissionModeChosen && (b.HostMade || b.DefaultAgent || b.PermissionMode == BotPermAsk || b.PermissionMode == "")
}

// BotHeldWork is a connector or a group for which no project is chosen.
type BotHeldWork struct {
	// Address is that of BotChatSetRequest.
	Address string `json:"address"`
	// Source names the service and the place there, as in "GitHub acme/site" or "Telegram Family".
	Source string    `json:"source"`
	At     time.Time `json:"at"`
}

// BotOwnFolder is the ProjectID of an inbound connector whose events the owner keeps in the bot's own folder.
const BotOwnFolder = "own-folder"

// BotTemplateSchedule describes a schedule shipped paused with a bot template.
type BotTemplateSchedule struct {
	ID     string `json:"id"`
	When   string `json:"when"`
	What   string `json:"what"`
	Cron   string `json:"cron"`
	Prompt string `json:"prompt"`
}

// BotTemplateEvent describes an event that a bot of the template is meant for. No trigger is made of it: events reach a bot through its connectors, all of them and without this prompt.
type BotTemplateEvent struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Source string `json:"source"`
	Event  string `json:"event"`
	Prompt string `json:"prompt"`
}

// BotTemplate defines one of the 24 built-in Orca bot templates.
type BotTemplate struct {
	ID         string                `json:"id"`
	Category   string                `json:"category"`
	Name       string                `json:"name"`
	Line       string                `json:"line"`
	FirstChat  string                `json:"firstChat"`
	Mascot     string                `json:"mascot"`
	Color      string                `json:"color"`
	Watches    string                `json:"watches"`
	Does       string                `json:"does"`
	Reports    string                `json:"reports"`
	Connectors []BotConnectorKind    `json:"connectors,omitempty"`
	Schedules  []BotTemplateSchedule `json:"schedules,omitempty"`
	Events     []BotTemplateEvent    `json:"events,omitempty"`
	Skills     []string              `json:"skills,omitempty"`
	NeedsSetup string                `json:"needsSetup,omitempty"`
	Example    []string              `json:"example,omitempty"`
}

// BotCreateRequest creates a new bot from scratch or from a template.
type BotCreateRequest struct {
	EnsurePrimary  bool              `json:"ensurePrimary,omitempty"`
	Name           string            `json:"name"`
	Handle         string            `json:"handle,omitempty"`
	Purpose        string            `json:"purpose,omitempty"`
	Mascot         string            `json:"mascot,omitempty"`
	AvatarColor    string            `json:"avatarColor,omitempty"`
	Provider       string            `json:"provider,omitempty"`
	Model          string            `json:"model,omitempty"`
	PermissionMode BotPermissionMode `json:"permissionMode,omitempty"`
	// PermissionModeChosen says that somebody chose PermissionMode. Without it BotPermAsk counts as left out (see Bot.FollowsProviderMode).
	PermissionModeChosen bool                     `json:"permissionModeChosen,omitempty"`
	TemplateID           string                   `json:"templateId,omitempty"`
	LookAroundEnabled    *bool                    `json:"lookAroundEnabled,omitempty"`
	LookAroundHours      int                      `json:"lookAroundHours,omitempty"`
	MemoryUpkeep         BotMemoryUpkeepFrequency `json:"memoryUpkeep,omitempty"`
	IsPrimary            bool                     `json:"isPrimary,omitempty"`
}

// BotUpdateRequest updates an existing bot's profile, runtime, or proactive settings.
type BotUpdateRequest struct {
	BotID             string                    `json:"botId"`
	Name              *string                   `json:"name,omitempty"`
	Purpose           *string                   `json:"purpose,omitempty"`
	Mascot            *string                   `json:"mascot,omitempty"`
	AvatarColor       *string                   `json:"avatarColor,omitempty"`
	Provider          *string                   `json:"provider,omitempty"`
	Model             *string                   `json:"model,omitempty"`
	PermissionMode    *BotPermissionMode        `json:"permissionMode,omitempty"`
	Paused            *bool                     `json:"paused,omitempty"`
	LookAroundEnabled *bool                     `json:"lookAroundEnabled,omitempty"`
	LookAroundHours   *int                      `json:"lookAroundHours,omitempty"`
	MemoryUpkeep      *BotMemoryUpkeepFrequency `json:"memoryUpkeep,omitempty"`
}

// BotChatRequest sends a direct prompt to a bot, starting or continuing its home conversation.
type BotChatRequest struct {
	BotID          string `json:"botId"`
	Prompt         string `json:"prompt"`
	NewChat        bool   `json:"newChat,omitempty"`
	ItemID         string `json:"itemId,omitempty"`
	AskedBy        string `json:"askedBy,omitempty"`
	Source         string `json:"source,omitempty"`
	UntrustedInput bool   `json:"untrustedInput,omitempty"`
	// SentFor is SendSessionMessageRequest.SentFor of the prompt.
	SentFor string `json:"-"`
	// Automation is SendSessionMessageRequest.Automation of the prompt.
	Automation string `json:"-"`
	// OpenOnly opens the home conversation without a prompt.
	OpenOnly bool `json:"-"`
}

// BotCallRequest opens a bot's home conversation for a voice call, starting one when the bot has none that fits its settings. It sends nothing to the bot and is answered with a BotChatResponse.
type BotCallRequest struct {
	BotID string `json:"botId"`
}

// BotChatResponse returns the session handling the bot chat turn.
type BotChatResponse struct {
	Bot     Bot             `json:"bot"`
	Session SessionSnapshot `json:"session"`
	ItemID  string          `json:"itemId,omitempty"`
}

// BotWorkerSpawnRequest delegates code work from a bot to an isolated git worktree worker session.
type BotWorkerSpawnRequest struct {
	BotID     string `json:"botId"`
	ProjectID string `json:"projectId,omitempty"`
	Cwd       string `json:"cwd,omitempty"`
	Title     string `json:"title,omitempty"`
	Branch    string `json:"branch,omitempty"`
	Prompt    string `json:"prompt"`
	ItemID    string `json:"itemId,omitempty"`
	Provider  string `json:"provider,omitempty"`
	Model     string `json:"model,omitempty"`
	// CallerSessionID is the session that asks for the worker, which then works for it; empty when the user does.
	CallerSessionID string `json:"callerSessionId,omitempty"`
}

// BotWorkerSpawnResponse links the newly spawned worktree workspace and worker session back to the bot.
type BotWorkerSpawnResponse struct {
	Bot       Bot             `json:"bot"`
	Workspace Workspace       `json:"workspace"`
	Session   SessionSnapshot `json:"session"`
	Item      *BotItem        `json:"item,omitempty"`
}

// BotMemoryTopic represents one Markdown file inside a bot's memory/ subfolder.
type BotMemoryTopic struct {
	Slug      string    `json:"slug"`
	Content   string    `json:"content"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// BotSkillFile represents one ability (SKILL.md) inside a bot's skills/ subfolder.
type BotSkillFile struct {
	Slug      string    `json:"slug"`
	Content   string    `json:"content"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// BotMemorySnapshot returns the plain Markdown files that define a bot's soul, memory, and abilities.
type BotMemorySnapshot struct {
	BotID          string           `json:"botId"`
	Dir            string           `json:"dir"`
	Soul           string           `json:"soul"`
	Memory         string           `json:"memory"`
	Topics         []BotMemoryTopic `json:"topics,omitempty"`
	Skills         []BotSkillFile   `json:"skills,omitempty"`
	CanUndoMemory  bool             `json:"canUndoMemory"`
	LastMemoryDiff string           `json:"lastMemoryDiff,omitempty"`
	LastMemoryAt   *time.Time       `json:"lastMemoryAt,omitempty"`
}

// BotTextUpdateRequest updates a bot's SOUL.md, MEMORY.md, a memory topic, or a skill file.
type BotTextUpdateRequest struct {
	BotID   string `json:"botId"`
	Slug    string `json:"slug,omitempty"`
	Content string `json:"content"`
}

// BotMemoryUpkeepResult reports what a memory tidy-up run updated and whether Undo is available.
type BotMemoryUpkeepResult struct {
	BotID    string            `json:"botId"`
	Changed  bool              `json:"changed"`
	Summary  string            `json:"summary"`
	Snapshot BotMemorySnapshot `json:"snapshot"`
}

// BotItemLink connects a bot work item to an external PR, issue, Slack thread, or workspace.
type BotItemLink struct {
	Kind  string `json:"kind"`
	Label string `json:"label"`
	URL   string `json:"url"`
}

// BotItemComment records a note, decision, or handoff entry on a bot work item.
type BotItemComment struct {
	ID         string    `json:"id"`
	AuthorType string    `json:"authorType"` // "owner" | "bot" | "system"
	AuthorName string    `json:"authorName"`
	Body       string    `json:"body"`
	CreatedAt  time.Time `json:"createdAt"`
}

// BotItem represents a tracked unit of work owned by a bot or bot group.
type BotItem struct {
	Studio           *StudioMission   `json:"studio,omitempty"`
	ID               string           `json:"id"`
	Number           int              `json:"number"`
	BotID            string           `json:"botId"`
	GroupID          string           `json:"groupId,omitempty"`
	Title            string           `json:"title"`
	Summary          string           `json:"summary,omitempty"`
	Status           BotItemStatus    `json:"status"`
	WaitReason       string           `json:"waitReason,omitempty"`
	AssigneeType     string           `json:"assigneeType"` // "bot" | "owner"
	AssigneeID       string           `json:"assigneeId,omitempty"`
	SessionID        string           `json:"sessionId,omitempty"`
	WorkspaceID      string           `json:"workspaceId,omitempty"`
	SuggestedReplies []string         `json:"suggestedReplies,omitempty"`
	Links            []BotItemLink    `json:"links,omitempty"`
	Comments         []BotItemComment `json:"comments,omitempty"`
	Source           string           `json:"source,omitempty"`
	AskedBy          string           `json:"askedBy,omitempty"`
	Help             *BotItemHelp     `json:"help,omitempty"`
	CreatedAt        time.Time        `json:"createdAt"`
	UpdatedAt        time.Time        `json:"updatedAt"`
}

// BotItemHelp is what a bot asked another one about an item it is blocked on. The daemon keeps it, and takes the answer back to the session that asked.
type BotItemHelp struct {
	// BotID is the bot that was asked last, and SessionID where it works on the answer.
	BotID     string `json:"botId"`
	SessionID string `json:"sessionId"`
	// AskedFrom is the session that waits for the answer.
	AskedFrom string `json:"askedFrom"`
	// Times counts the questions about this item, and Depth how many bots wait for each other up to this one.
	Times int `json:"times"`
	Depth int `json:"depth"`
	// Open is true until the answer came, or the owner took the item over.
	Open bool `json:"open,omitempty"`
}

// HelpOpen reports whether another bot still owes an answer about the item.
func (it BotItem) HelpOpen() bool {
	return it.Help != nil && it.Help.Open && it.Status != BotItemClosed
}

// BotItemListRequest lists work items for a bot, a group, or across all bots.
type BotItemListRequest struct {
	BotID         string        `json:"botId,omitempty"`
	GroupID       string        `json:"groupId,omitempty"`
	Status        BotItemStatus `json:"status,omitempty"`
	IncludeClosed bool          `json:"includeClosed,omitempty"`
}

// BotItemReplyRequest answers a Needs You item or adds a comment and wakes the assigned bot.
type BotItemReplyRequest struct {
	ItemID  string `json:"itemId"`
	Reply   string `json:"reply"`
	WakeBot *bool  `json:"wakeBot,omitempty"`
}

// BotItemReassignRequest hands an open item to the owner or another bot on the same host.
type BotItemReassignRequest struct {
	ItemID       string `json:"itemId"`
	AssigneeType string `json:"assigneeType"` // "owner" | "bot"
	AssigneeID   string `json:"assigneeId,omitempty"`
	Note         string `json:"note,omitempty"`
}

// BotSuggestion is a read-only next-step proposal created by Look Around.
type BotSuggestion struct {
	ID           string              `json:"id"`
	BotID        string              `json:"botId"`
	Title        string              `json:"title"`
	Reason       string              `json:"reason"`
	ActionPrompt string              `json:"actionPrompt"`
	Status       BotSuggestionStatus `json:"status"`
	ItemID       string              `json:"itemId,omitempty"`
	CreatedAt    time.Time           `json:"createdAt"`
	UpdatedAt    time.Time           `json:"updatedAt"`
}

// BotLookAroundResult returns newly discovered read-only suggestions from a Look Around run.
type BotLookAroundResult struct {
	BotID     string `json:"botId"`
	SessionID string `json:"sessionId,omitempty"`
	Summary   string `json:"summary"`
	// NewSuggestions counts the suggestions this run added; Suggestions lists every open one.
	NewSuggestions int             `json:"newSuggestions"`
	Suggestions    []BotSuggestion `json:"suggestions"`
	RanAt          time.Time       `json:"ranAt"`
}

// BotGroupRoutingMode controls which member bots reply when an owner message has no explicit @mention.
type BotGroupRoutingMode string

const (
	// BotGroupRoutingAuto lets all active bots review a plain message and self-select (irrelevant bots reply [PASS] silently), matching Grok Bot group chats.
	BotGroupRoutingAuto BotGroupRoutingMode = "auto"
	// BotGroupRoutingLead wakes the group's Lead/Coordinator bot (or best-fit member) who can answer or @mention specialists.
	BotGroupRoutingLead BotGroupRoutingMode = "lead"
	// BotGroupRoutingAll wakes every active member bot in parallel and posts all replies.
	BotGroupRoutingAll BotGroupRoutingMode = "all"
	// BotGroupRoutingMentionOnly only wakes bots explicitly targeted via @handle, @all, or ReplyToID.
	BotGroupRoutingMentionOnly BotGroupRoutingMode = "mention_only"
)

// BotGroup is a shared workspace/chat where multiple bots collaborate via @mentions, lead routing, autonomous participation, and handoffs.
type BotGroup struct {
	// A missing field keeps the current link on edits by older clients. An explicit empty ID removes it.
	ProjectID          *string             `json:"projectId,omitempty"`
	ID                 string              `json:"id"`
	Name               string              `json:"name"`
	Description        string              `json:"description,omitempty"`
	MemberBotIDs       []string            `json:"memberBotIds"`
	RoutingMode        BotGroupRoutingMode `json:"routingMode,omitempty"`
	LeadBotID          string              `json:"leadBotId,omitempty"`
	MaxAutoHops        int                 `json:"maxAutoHops,omitempty"`
	DisableAutoHandoff bool                `json:"disableAutoHandoff,omitempty"`
	ReadOnly           bool                `json:"readOnly,omitempty"`
	Dir                string              `json:"dir,omitempty"`
	// MemberSessions maps member bot ID -> dedicated group-scoped session ID so group threads stay isolated from 1-on-1 chats.
	MemberSessions map[string]string `json:"memberSessions,omitempty"`
	CreatedAt      time.Time         `json:"createdAt"`
	UpdatedAt      time.Time         `json:"updatedAt"`
}

func (g BotGroup) ProjectKey() string {
	if g.ProjectID == nil {
		return ""
	}
	return *g.ProjectID
}

// ProjectLead follows the designated coordinator or the first member in roster order.
func (g BotGroup) ProjectLead() string {
	if g.LeadBotID != "" {
		return g.LeadBotID
	}
	if len(g.MemberBotIDs) > 0 {
		return g.MemberBotIDs[0]
	}
	return ""
}

// EffectiveRoutingMode returns the group's routing mode, defaulting to lead/coordinator routing.
func (g BotGroup) EffectiveRoutingMode() BotGroupRoutingMode {
	switch g.RoutingMode {
	case BotGroupRoutingAuto, BotGroupRoutingLead, BotGroupRoutingAll, BotGroupRoutingMentionOnly:
		return g.RoutingMode
	default:
		return BotGroupRoutingLead
	}
}

// EffectiveMaxAutoHops returns the maximum bot-to-bot handoff depth allowed per owner message.
func (g BotGroup) EffectiveMaxAutoHops() int {
	if g.DisableAutoHandoff {
		return 0
	}
	if g.MaxAutoHops <= 0 {
		return 4
	}
	if g.MaxAutoHops > 10 {
		return 10
	}
	return g.MaxAutoHops
}

// BotGroupMessage is one message in a bot group's shared transcript.
type BotGroupMessage struct {
	ID             string    `json:"id"`
	GroupID        string    `json:"groupId"`
	SenderType     string    `json:"senderType"` // "owner" | "bot" | "system"
	SenderID       string    `json:"senderId,omitempty"`
	SenderHandle   string    `json:"senderHandle,omitempty"`
	SenderName     string    `json:"senderName"`
	Provider       string    `json:"provider,omitempty"`
	Model          string    `json:"model,omitempty"`
	Content        string    `json:"content"`
	Mentions       []string  `json:"mentions,omitempty"`
	SessionID      string    `json:"sessionId,omitempty"`
	ItemID         string    `json:"itemId,omitempty"`
	ReplyToID      string    `json:"replyToId,omitempty"`
	ReplyToSender  string    `json:"replyToSender,omitempty"`
	ReplyToSnippet string    `json:"replyToSnippet,omitempty"`
	Hop            int       `json:"hop,omitempty"`
	IsError        bool      `json:"isError,omitempty"`
	CreatedAt      time.Time `json:"createdAt"`
}

// BotGroupFile represents one shared document or artifact inside a bot group's shared folder.
type BotGroupFile struct {
	Name      string    `json:"name"`
	RelPath   string    `json:"relPath"`
	Content   string    `json:"content,omitempty"`
	SizeBytes int64     `json:"sizeBytes"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// BotGroupMemorySnapshot returns a group's shared folder, persistent SHARED_MEMORY.md, and shared files.
type BotGroupMemorySnapshot struct {
	GroupID      string         `json:"groupId"`
	Dir          string         `json:"dir"`
	SharedMemory string         `json:"sharedMemory"`
	Files        []BotGroupFile `json:"files,omitempty"`
}

// BotGroupMemoryUpdateRequest updates a group's shared SHARED_MEMORY.md.
type BotGroupMemoryUpdateRequest struct {
	GroupID string `json:"groupId"`
	Content string `json:"content"`
	Mode    string `json:"mode,omitempty"` // "replace" | "append"
}

// BotGroupFileWriteRequest writes a shared file or note inside a bot group's shared folder.
type BotGroupFileWriteRequest struct {
	GroupID string `json:"groupId"`
	Name    string `json:"name"`
	Content string `json:"content"`
}

// BotGroupFileDeleteRequest deletes a shared file from a bot group's shared folder.
type BotGroupFileDeleteRequest struct {
	GroupID string `json:"groupId"`
	Name    string `json:"name"`
}

// IsGroupPassReply reports whether a bot returned nothing but the silent [PASS] sentinel to skip posting in auto routing mode. A turn with several messages can hold it several times.
func IsGroupPassReply(text string) bool {
	const around = "`*_~.!\"' \t\r\n"
	s := strings.ToUpper(strings.Trim(text, around))
	if s == "" {
		return false
	}
	for s != "" {
		rest, ok := s, false
		for _, mark := range append(silentMarks, "PASS") {
			if rest, ok = strings.CutPrefix(s, mark); ok {
				break
			}
		}
		if !ok {
			return false
		}
		s = strings.TrimLeft(rest, around)
	}
	return true
}

// silentMarks are the ways to write the sentinel that no sentence contains by chance.
var silentMarks = []string{"[NO_REPLY]", "[PASS]", "[SKIP]", "NO_REPLY"}

func silentMarkAt(s string) string {
	for _, mark := range silentMarks {
		if strings.HasPrefix(s, mark) {
			return mark
		}
	}
	return ""
}

// WithoutSilentParts leaves out the messages of a reply that are only the silent sentinel, and is empty when there is no other. The messages of a turn follow each other without a space, so a sentinel counts as one where the text before it is complete and the text after it starts anew. One inside a sentence stays.
func WithoutSilentParts(text string) string {
	text = strings.TrimSpace(text)
	var parts []string
	keep := func(s string) {
		if s = strings.TrimSpace(s); s != "" {
			parts = append(parts, s)
		}
	}
	from := 0
	for i := 0; i < len(text); {
		mark := silentMarkAt(text[i:])
		if mark == "" {
			i++
			continue
		}
		before, after := text[from:i], text[i+len(mark):]
		first, last := strings.TrimSpace(before) == "", after == ""
		prev, _ := utf8.DecodeLastRuneInString(before)
		next, _ := utf8.DecodeRuneInString(after)
		starts := first || strings.HasSuffix(before, "\n\n") || strings.ContainsRune(".!?。！？…)）]*", prev) || last && (prev == '\n' || unicode.IsLetter(prev) || unicode.IsDigit(prev))
		ends := last || strings.HasPrefix(after, "\n\n") || first && next == '\n' || unicode.IsLetter(next) || unicode.IsDigit(next) || silentMarkAt(after) != ""
		i += len(mark)
		if starts && ends {
			keep(before)
			from = i
		}
	}
	keep(text[from:])
	return strings.Join(parts, "\n\n")
}

// BotGroupSendRequest posts a message to a bot group and wakes targeted member bots.
type BotGroupSendRequest struct {
	GroupID    string `json:"groupId"`
	SenderType string `json:"senderType,omitempty"` // default "owner"
	SenderID   string `json:"senderId,omitempty"`
	Content    string `json:"content"`
	ItemID     string `json:"itemId,omitempty"`
	ReplyToID  string `json:"replyToId,omitempty"`
	Hop        int    `json:"hop,omitempty"`
	// Kickoff lets a bot-initiated group creation kickoff obey @all and routingMode without waking the sender itself.
	Kickoff bool `json:"kickoff,omitempty"`
	// CallerSessionID is the session whose tool posts the message; empty when the user does.
	CallerSessionID string `json:"callerSessionId,omitempty"`
}

// BotGroupSendResponse returns the posted message and the member bots woken by routing or @mentions.
type BotGroupSendResponse struct {
	Message    BotGroupMessage `json:"message"`
	WokenBots  []string        `json:"wokenBots,omitempty"`
	SessionIDs []string        `json:"sessionIds,omitempty"`
}

// BotGroupChangedEvent is broadcast whenever a bot group is created, updated, cleared, or deleted.
type BotGroupChangedEvent struct {
	GroupID string    `json:"groupId"`
	Deleted bool      `json:"deleted,omitempty"`
	Cleared bool      `json:"cleared,omitempty"`
	Group   *BotGroup `json:"group,omitempty"`
}

// BotGroupContinueRequest hands off recent group context into a private 1-on-1 chat with one member bot.
type BotGroupContinueRequest struct {
	GroupID string `json:"groupId"`
	BotID   string `json:"botId"`
	Prompt  string `json:"prompt,omitempty"`
}

// BotGroupContinueResponse returns the resulting 1-on-1 bot chat response.
type BotGroupContinueResponse struct {
	Bot     Bot             `json:"bot"`
	Session SessionSnapshot `json:"session"`
}

// BotAccessRule allows one external teammate or identity to ask a bot on a specific connector.
type BotAccessRule struct {
	ID          string           `json:"id"`
	BotID       string           `json:"botId"`
	Source      BotConnectorKind `json:"source"`
	Principal   string           `json:"principal"`
	DisplayName string           `json:"displayName,omitempty"`
	// MayDecide lets the person answer in the chat what a session of the bot asks its owner. It counts only when NamesPerson.
	MayDecide bool `json:"mayDecide,omitempty"`
	// Reach is how far the bot goes for the person when the two are alone. It counts only when AloneWithBot. Empty on a new rule leaves it to the daemon, which gives BotReachAll to the first person that the bot ever gets and to nobody after (Bot.HadPerson).
	Reach   BotReach  `json:"reach,omitempty"`
	AddedAt time.Time `json:"addedAt"`
}

// BotReach is how far a bot goes for a person who writes to it from outside.
type BotReach string

const (
	// BotReachAll lets the person have the bot work in every project and read every conversation of the host, as its owner can.
	BotReachAll BotReach = "all"
	// BotReachChat keeps the bot to the project of the chat, as in a group.
	BotReachChat BotReach = "chat"
)

// AloneWithBot reports whether the rule names somebody who can write to the bot alone: a person, or a chat of a plugin.
func (r BotAccessRule) AloneWithBot() bool {
	return (r.Source.ChatService() || r.Source == BotConnectorSlack) && strings.TrimSpace(r.Principal) != "*"
}

// BotConnector binds an external channel, forge, Google service, webhook, or MCP server to a bot.
type BotConnector struct {
	ID             string           `json:"id"`
	BotID          string           `json:"botId"`
	Kind           BotConnectorKind `json:"kind"`
	Enabled        bool             `json:"enabled"`
	AccountLabel   string           `json:"accountLabel,omitempty"`
	ChannelOrRepo  string           `json:"channelOrRepo,omitempty"`
	HowToAsk       string           `json:"howToAsk,omitempty"`
	WebhookURL     string           `json:"webhookUrl,omitempty"`
	WebhookKeyHint string           `json:"webhookKeyHint,omitempty"`
	SigningEnabled bool             `json:"signingEnabled,omitempty"`
	// AppID names the app in a chat service whose bots belong to one, or the plugin of a BotConnectorPlugin. Empty on upsert keeps the saved one.
	AppID string `json:"appId,omitempty"`
	// SigningSecret is write-only on upsert (e.g. pasting a Slack/GitHub/Linear signing secret); never echoed back.
	SigningSecret string            `json:"signingSecret,omitempty"`
	Config        map[string]string `json:"config,omitempty"`
	UpdatedAt     time.Time         `json:"updatedAt"`
	// Problem says why a chat connector receives no messages now: one of the BotConnectorProblem values.
	Problem string `json:"problem,omitempty"`
	// Refused are the last people a chat connector did not answer because Who Can Ask does not name them, newest first.
	Refused []BotConnectorCaller `json:"refused,omitempty"`
	// OpenURL is the page of a chat service from which one writes to the bot or adds it to a server.
	OpenURL string `json:"openUrl,omitempty"`
	// ProjectID and Prompt are what BotChat has under these names, for everything that comes in through a connector whose kind is Inbound. They are set with BotChatSetRequest and the connector's ID as the address, and ignored on upsert.
	ProjectID string `json:"projectId,omitempty"`
	Prompt    string `json:"prompt,omitempty"`
	// DefaultProjectID is the project that counts while ProjectID is empty: the only one of the host with the repository of a GitHub connector. A connector without a repository has none here, and each event is taken up in the project of its own.
	DefaultProjectID string `json:"defaultProjectId,omitempty"`
}

// BotConnectorScanStartResponse is the page on which the user confirms the app that Feishu or Lark makes for a bot, usually behind a QR code. The daemon waits for that by itself and saves the connector with the new app's ID and secret, which no client ever gets.
type BotConnectorScanStartResponse struct {
	ID  string `json:"id"`
	URL string `json:"url"`
	// ExpiresIn is how many seconds the page works.
	ExpiresIn int `json:"expiresIn"`
}

// BotConnectorScanFinishRequest waits until the user confirmed, or stops waiting for it. A client that lost its connection may ask again.
type BotConnectorScanFinishRequest struct {
	ID     string `json:"id"`
	Cancel bool   `json:"cancel,omitempty"`
}

// BotConnectorScanFinishResponse has the new connector, whose kind is that of the user's account, or says with a BotConnectorScan value why there is none. Both are empty after a Cancel.
type BotConnectorScanFinishResponse struct {
	Connector *BotConnector `json:"connector,omitempty"`
	Problem   string        `json:"problem,omitempty"`
}

const (
	// BotConnectorScanDenied means that the user or their company refused the app.
	BotConnectorScanDenied = "denied"
	// BotConnectorScanExpired means that nobody confirmed in time.
	BotConnectorScanExpired = "expired"
)

const (
	// BotConnectorProblemToken means that the service refused the token, or the ID and secret of the app.
	BotConnectorProblemToken = "token"
	// BotConnectorProblemTaken means that another program receives the bot's messages.
	BotConnectorProblemTaken = "taken"
	// BotConnectorProblemNoBot means that the app has no bot, or only one in a version that is not published. BotAppPage switches it on.
	BotConnectorProblemNoBot = "no_bot"
	// BotConnectorProblemPluginGone means that the plugin of the connector is not installed. The connector was switched off when it went.
	BotConnectorProblemPluginGone = "plugin_gone"
	// BotConnectorProblemPluginOff means that the plugin is switched off.
	BotConnectorProblemPluginOff = "plugin_off"
	// BotConnectorProblemPluginChats means that the plugin brings no chat messages, or none any more.
	BotConnectorProblemPluginChats = "plugin_chats"
)

// BotConnectorCaller is a person in a chat service. ID never changes there, Username may. Of a BotConnectorPlugin it is a chat, whose ID is its PluginChatPrincipal.
type BotConnectorCaller struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Username string `json:"username,omitempty"`
}

// BotChat is a chat in a chat service that a bot may write to without being asked: somebody who may ask the bot wrote there.
type BotChat struct {
	// Address names the chat in BotChatSendRequest and in Schedule.DeliverTo.
	Address string           `json:"address"`
	BotID   string           `json:"botId"`
	BotName string           `json:"botName"`
	Kind    BotConnectorKind `json:"kind"`
	// AccountLabel is the bot in the chat service, or the plugin that brings the chats.
	AccountLabel string `json:"accountLabel,omitempty"`
	// Name is the group, or the person in a conversation with the bot alone.
	Name  string `json:"name"`
	Group bool   `json:"group,omitempty"`
	// Problem says why nothing can be sent there now: one of the BotConnectorProblem values.
	Problem string `json:"problem,omitempty"`
	// ProjectID is the project in whose folder the bot answers there, and Prompt what the owner tells it for this chat only.
	ProjectID string `json:"projectId,omitempty"`
	Prompt    string `json:"prompt,omitempty"`
}

// MaxBotChatPrompt is how many characters BotChat.Prompt may have.
const MaxBotChatPrompt = 8000

// BotChatSetRequest replaces what the owner set for a chat. The daemon answers with the BotChat. It needs a daemon with ServerFeatures.BotChatSettings.
type BotChatSetRequest struct {
	// Address is that of a chat, or the ID of an inbound connector, for which ProjectID may be BotOwnFolder.
	Address   string `json:"address"`
	ProjectID string `json:"projectId,omitempty"`
	Prompt    string `json:"prompt,omitempty"`
}

// MaxBotChatFileBytes is how much all files of a BotChatSendRequest may hold together.
const MaxBotChatFileBytes = 10 << 20

// BotChatSendRequest writes to a chat for a bot, with text, files or both.
type BotChatSendRequest struct {
	Address string        `json:"address"`
	Text    string        `json:"text,omitempty"`
	Files   []BotChatFile `json:"files,omitempty"`
}

// BotChatFile is a file for a chat.
type BotChatFile struct {
	Name string `json:"name"`
	Data []byte `json:"data"`
}

// BotConnectorRotateKeyResponse returns the updated connector and newly minted webhook secret once.
type BotConnectorRotateKeyResponse struct {
	Connector     BotConnector `json:"connector"`
	WebhookSecret string       `json:"webhookSecret"`
}

// BotImportEntry describes one discovered item during a bot import scan.
type BotImportEntry struct {
	Kind    string `json:"kind"` // soul | memory | topic | skill | schedule | connector | skipped
	Label   string `json:"label"`
	Source  string `json:"source,omitempty"`
	Detail  string `json:"detail,omitempty"`
	Content string `json:"content,omitempty"`
}

// BotImportPlan is shown to the user before creating a bot from an external folder or reply.
type BotImportPlan struct {
	SourceDir       string           `json:"sourceDir"`
	SuggestedName   string           `json:"suggestedName"`
	SuggestedHandle string           `json:"suggestedHandle"`
	ComesOver       []BotImportEntry `json:"comesOver,omitempty"`
	Changes         []string         `json:"changes,omitempty"`
	StaysBehind     []BotImportEntry `json:"staysBehind,omitempty"`
	SkippedSecrets  int              `json:"skippedSecrets"`
	RedactedLines   int              `json:"redactedLines"`
}

// BotImportScanRequest inspects a local directory (and optional pasted reply) without modifying it.
type BotImportScanRequest struct {
	SourceDir   string `json:"sourceDir"`
	PastedReply string `json:"pastedReply,omitempty"`
}

// BotImportApplyRequest creates a new bot from an approved import plan; imported automations start paused.
type BotImportApplyRequest struct {
	SourceDir   string   `json:"sourceDir"`
	PastedReply string   `json:"pastedReply,omitempty"`
	Name        string   `json:"name"`
	Handle      string   `json:"handle,omitempty"`
	Provider    string   `json:"provider,omitempty"`
	Model       string   `json:"model,omitempty"`
	Exclude     []string `json:"exclude,omitempty"`
}

// BotImportApplyResponse returns the imported bot, memory snapshot, and paused schedules created.
type BotImportApplyResponse struct {
	Bot             Bot               `json:"bot"`
	Plan            BotImportPlan     `json:"plan"`
	Memory          BotMemorySnapshot `json:"memory"`
	PausedSchedules int               `json:"pausedSchedules"`
}

// BotChangedEvent is broadcast whenever a bot is created, updated, or deleted.
type BotChangedEvent struct {
	BotID   string `json:"botId"`
	Deleted bool   `json:"deleted,omitempty"`
	Bot     *Bot   `json:"bot,omitempty"`
}

func isBotMentionPreByte(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') ||
		c == '.' || c == '_' || c == '%' || c == '+' || c == '-'
}

func isBotMentionWordByte(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') ||
		c == '_' || c == '-'
}

func isBotHandleAlnum(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')
}

// NormalizeBotHandle turns a display name or raw handle into a lowercase URL/mention-safe handle.
func NormalizeBotHandle(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	// Fast path: pure ASCII already in canonical handle form needs zero allocations.
	clean := len(s) <= 32 && s[0] != '-' && s[len(s)-1] != '-'
	ascii := true
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 0x80 {
			ascii = false
			clean = false
			break
		}
		if clean && !isBotHandleAlnum(c) && (c != '-' || (i > 0 && s[i-1] == '-')) {
			clean = false
		}
	}
	if clean {
		return s
	}
	if !ascii {
		s = strings.ToLower(s)
	}
	s = strings.TrimPrefix(s, "@")
	var buf [32]byte
	n := 0
	pendingDash := false
	for i := 0; i < len(s) && n < len(buf); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if isBotHandleAlnum(c) {
			if pendingDash && n > 0 {
				buf[n] = '-'
				n++
				if n == len(buf) {
					break
				}
			}
			pendingDash = false
			buf[n] = c
			n++
		} else if n > 0 {
			pendingDash = true
		}
	}
	for n > 0 && buf[n-1] == '-' {
		n--
	}
	if n == 0 {
		return ""
	}
	return string(buf[:n])
}

// ValidateBotHandle checks that a normalized bot handle is non-empty and safe as a folder name.
func ValidateBotHandle(handle string) error {
	h := NormalizeBotHandle(handle)
	if h == "" {
		return errors.New("bot handle must contain at least one letter or digit")
	}
	if h != handle {
		return fmt.Errorf("bot handle %q must be lowercase letters, digits, or hyphens (try %q)", handle, h)
	}
	return nil
}

// ExtractBotMentions returns unique lowercase @handles referenced in text, preserving order.
func ExtractBotMentions(text string) []string {
	if strings.IndexByte(text, '@') < 0 {
		return nil
	}
	var seen map[string]bool
	var out []string
	n := len(text)
	for pos := 0; pos < n; {
		off := strings.IndexByte(text[pos:], '@')
		if off < 0 {
			break
		}
		at := pos + off
		pos = at + 1
		if at > 0 && isBotMentionPreByte(text[at-1]) {
			continue
		}
		if pos >= n {
			break
		}
		first := text[pos]
		if !((first >= 'a' && first <= 'z') || (first >= 'A' && first <= 'Z') || (first >= '0' && first <= '9')) {
			continue
		}
		end := pos + 1
		limit := min(n, pos+32)
		for end < limit && isBotMentionWordByte(text[end]) {
			end++
		}
		h := NormalizeBotHandle(text[pos:end])
		pos = end
		if h == "" {
			continue
		}
		if seen == nil {
			seen = map[string]bool{h: true}
			out = append(out, h)
		} else if !seen[h] {
			seen[h] = true
			out = append(out, h)
		}
	}
	return out
}

// HasBroadcastMention reports whether text contains a group-wide @all / @everyone / @所有人 mention.
func HasBroadcastMention(text string) bool {
	if strings.IndexByte(text, '@') < 0 {
		return false
	}
	n := len(text)
	for pos := 0; pos < n; {
		off := strings.IndexByte(text[pos:], '@')
		if off < 0 {
			return false
		}
		at := pos + off
		pos = at + 1
		if at > 0 && isBotMentionPreByte(text[at-1]) {
			continue
		}
		rest := text[pos:]
		matchLen := 0
		switch {
		case len(rest) >= 3 && strings.EqualFold(rest[:3], "all"):
			matchLen = 3
		case len(rest) >= 8 && strings.EqualFold(rest[:8], "everyone"):
			matchLen = 8
		case strings.HasPrefix(rest, "所有人"):
			matchLen = len("所有人")
		case strings.HasPrefix(rest, "全员"):
			matchLen = len("全员")
		case strings.HasPrefix(rest, "全員"):
			matchLen = len("全員")
		}
		if matchLen > 0 {
			after := pos + matchLen
			if after == n || !isBotMentionWordByte(text[after]) {
				return true
			}
		}
	}
	return false
}

// MatchGroupMemberMentions resolves @handle and @DisplayName mentions against a group's member roster: first the members named by handle, then those named by display name, each in mention order. One mention names the member whose handle or name is the longest that fits there, so "@Scout Two" is not also a mention of Scout.
func MatchGroupMemberMentions(text string, members []Bot) []string {
	if len(members) == 0 || strings.IndexByte(text, '@') < 0 {
		return nil
	}
	byHandle := make(map[string]string, len(members))
	names := make([]string, len(members))
	for i, m := range members {
		if strings.TrimSpace(m.Handle) == "" {
			continue
		}
		byHandle[strings.ToLower(m.Handle)] = m.Handle
		names[i] = strings.ToLower(strings.TrimSpace(m.Name))
	}
	var handles, named []string
	lower := strings.ToLower(text)
	for pos := 0; ; {
		off := strings.IndexByte(lower[pos:], '@')
		if off < 0 {
			break
		}
		at := pos + off
		pos = at + 1
		if at > 0 && isBotMentionPreByte(lower[at-1]) {
			continue
		}
		rest := lower[pos:]
		word := 0
		for word < min(len(rest), 32) && isBotMentionWordByte(rest[word]) {
			word++
		}
		longest := 0
		handle, isHandle := byHandle[NormalizeBotHandle(rest[:word])]
		if isHandle = isHandle && isBotHandleAlnum(rest[0]); isHandle {
			longest = word
		}
		var here []string
		for i, name := range names {
			if name == "" || len(name) < longest || !strings.HasPrefix(rest, name) {
				continue
			}
			// A name that ends like a word ends where the word does. Names in scripts without spaces have no such end.
			if end := len(name); end < len(rest) && isBotMentionWordByte(name[end-1]) && isBotMentionWordByte(rest[end]) {
				continue
			}
			if len(name) > longest {
				longest, here, isHandle = len(name), here[:0], false
			}
			here = append(here, members[i].Handle)
		}
		if isHandle && !slices.Contains(handles, handle) {
			handles = append(handles, handle)
		}
		for _, h := range here {
			if !slices.Contains(named, h) {
				named = append(named, h)
			}
		}
	}
	for _, h := range named {
		if !slices.Contains(handles, h) {
			handles = append(handles, h)
		}
	}
	return handles
}

// FormatBotHowToAsk returns the user-facing "How to ask" line for a connector and bot handle.
func FormatBotHowToAsk(kind BotConnectorKind, handle, target string) string {
	h := NormalizeBotHandle(handle)
	if h == "" {
		h = "bot"
	}
	switch kind {
	case BotConnectorSlack:
		if target != "" {
			return fmt.Sprintf("Mention @%s in %s or DM @%s", h, target, h)
		}
		return fmt.Sprintf("Mention @%s in a channel or send a DM", h)
	case BotConnectorGitHub:
		if target != "" {
			return fmt.Sprintf("Mention @kaji %s on an issue or PR in %s", h, target)
		}
		return fmt.Sprintf("Mention @kaji %s on an issue or pull request", h)
	case BotConnectorLinear:
		return fmt.Sprintf("Mention @Kaji %s on an issue or add label bot:%s", h, h)
	case BotConnectorGoogle:
		return "Nothing from Google reaches the bot by itself"
	case BotConnectorWebhook:
		return "POST JSON to the webhook URL with X-Kaji-Signature-256"
	case BotConnectorMCP:
		return "Available as a bot-scoped MCP tool server"
	case BotConnectorTelegram:
		return "Write to the bot in Telegram, or mention it in a group"
	case BotConnectorDiscord:
		return "Write to the bot in Discord, or mention it in a channel"
	case BotConnectorFeishu:
		return "Write to the bot in Feishu, or mention it in a group"
	case BotConnectorLark:
		return "Write to the bot in Lark, or mention it in a group"
	case BotConnectorDingTalk:
		return "Write to the robot in DingTalk, or mention it in a group"
	case BotConnectorPlugin:
		return "Write in a chat of the plugin that may ask"
	default:
		return fmt.Sprintf("Ask @%s in chat", h)
	}
}

// PrimaryBotTarget addresses the host's primary bot while its roster is still loading.
const PrimaryBotTarget = ":primary"
