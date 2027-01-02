package forms

import (
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/changelog"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Sheets draw the app's dialogs as the sheets of a phone. A dialog keeps its state and its actions in one place and asks for its look here.
type Sheets struct {
	AddHost         func(cx *core.Scope, app *state.AppState, f AddHostForm) core.Node
	AddProject      func(cx *core.Scope, app *state.AppState, f AddProjectForm) core.Node
	TeamImport      func(cx *core.Scope, app *state.AppState, f TeamImportForm) core.Node
	ArchiveConfirm  func(cx *core.Scope, app *state.AppState, archive func(deleteWorktree bool)) core.Node
	Arena           func(cx *core.Scope, app *state.AppState, f ArenaForm) core.Node
	BulkArchive     func(cx *core.Scope, app *state.AppState) core.Node
	Changelog       func(cx *core.Scope, app *state.AppState, visible func() []changelog.Release, hasMore func() bool, more func(), keys func(*core.Scope) core.Node) core.Node
	ChatSearch      func(cx *core.Scope, app *state.AppState) core.Node
	Commit          func(cx *core.Scope, app *state.AppState, f CommitForm) core.Node
	ContentSearch   func(cx *core.Scope, app *state.AppState) core.Node
	ContextWindow   func(cx *core.Scope, app *state.AppState) core.Node
	Diagnostics     func(cx *core.Scope, app *state.AppState) core.Node
	DirtyClose      func(cx *core.Scope, app *state.AppState) core.Node
	Goal            func(cx *core.Scope, form GoalForm) core.Node
	ImportSession   func(cx *core.Scope, app *state.AppState) core.Node
	LabelManager    func(cx *core.Scope, app *state.AppState, name, color *core.Signal[string], saving func() bool, create func()) core.Node
	Loop            func(cx *core.Scope, form LoopForm) core.Node
	ModelBrowser    func(cx *core.Scope, app *state.AppState) core.Node
	NewBot          func(cx *core.Scope, app *state.AppState, f NewBotForm) core.Node
	NewBotGroup     func(cx *core.Scope, app *state.AppState, f NewBotGroupForm) core.Node
	NewWorkspace    func(cx *core.Scope, app *state.AppState, f NewWorkspaceForm) core.Node
	Onboarding      func(cx *core.Scope, app *state.AppState, f OnboardingForm) core.Node
	PairDevice      func(cx *core.Scope, app *state.AppState, qr func() []byte, caption func() string, copyLink func()) core.Node
	PromptDelete    func(cx *core.Scope, app *state.AppState, title, description, confirm func() string) core.Node
	PromptEditor    func(cx *core.Scope, app *state.AppState, f PromptEditorForm) core.Node
	PromptImport    func(cx *core.Scope, app *state.AppState, title, description func() string) core.Node
	PromptForm      func(cx *core.Scope, app *state.AppState, f PromptForm) core.Node
	ReplaceDraft    func(cx *core.Scope, app *state.AppState) core.Node
	ResourceEnd     func(cx *core.Scope, app *state.AppState, title, text func() string) core.Node
	Rewind          func(cx *core.Scope, app *state.AppState, mode *core.Signal[string]) core.Node
	SaveChat        func(cx *core.Scope, app *state.AppState) core.Node
	SessionFiles    func(cx *core.Scope, app *state.AppState) core.Node
	SessionMove     func(cx *core.Scope, app *state.AppState, move func() *protocol.SessionMoveSnapshot, hostName func() string) core.Node
	ShareTarget     func(cx *core.Scope, app *state.AppState, f ShareForm) core.Node
	SignInLink      func(cx *core.Scope, app *state.AppState, text func() string) core.Node
	Storage         func(cx *core.Scope, app *state.AppState) core.Node
	Time            func(cx *core.Scope, choice TimeChoice, day *core.Signal[base.DateValue], clock *core.Signal[base.TimeOfDay], disabled func(time.Time) bool, valid func() bool, closeSheet, save func()) core.Node
	TitleRegenerate func(cx *core.Scope, app *state.AppState, question func() string) core.Node
	TopicName       func(cx *core.Scope, app *state.AppState, title func() string, name *core.Signal[string], save func()) core.Node
	Translation     func(cx *core.Scope, app *state.AppState) core.Node
	WorkspaceMirror func(cx *core.Scope, app *state.AppState, source func() state.MirrorSource) core.Node
	WorkspaceRename func(cx *core.Scope, app *state.AppState, name, status *core.Signal[string], save func()) core.Node
}

// AddProjectForm is what the add project dialog and its phone sheet share.
type AddProjectForm struct {
	Folder, Repo, CloneDir, Parent, Name *core.Signal[string]
	Github                               *GitHubImport
	Err                                  func() string
	Busy                                 func() bool
	Tabs                                 func() []ui.Option[string]
	SetTab                               func(string)
	// tab is what shows on one of the tabs.
	Tab         func(id string, build func(cx *core.Scope) core.Node) core.Node
	Submit      func()
	SubmitLabel func() string
	Close       func()
	// added runs once suggested folders have become projects.
	Added func()
}

// TeamImportForm is the GitHub organization import flow shared by the desktop dialog and phone sheet.
type TeamImportForm struct {
	Github        *GitHubImport
	Organization  *core.Signal[string]
	Organizations func() []string
	Repositories  func() []protocol.ForgeRepoSummary
	Selected      func() []protocol.ForgeRepoSummary
	Toggle        func(protocol.ForgeRepoSummary)
	Choose        func(string)
	Back          func()
	Import        func()
	Close         func()
	Busy          func() bool
	Error         func() string
}

// ShareForm is what the share dialog and its phone sheet share.
type ShareForm struct {
	Text, Target, Query, Session, Workspace, Provider *core.Signal[string]

	Files              func() []state.OutboxFile
	RemoveFile         func(path string)
	Hosts              func() []ui.Option[string]
	Switching, CanSend func() bool
	EffectiveWorkspace func() string
	Send, Discard      func()
}

// AddHostForm is what the add computer dialog and its phone sheet share.
type AddHostForm struct {
	Name, Link, Err *core.Signal[string]
	TailnetReady    *core.Signal[bool]
	// scanned is the link a QR code held and the name of its computer, which forget drops.
	Scanned      func() (link, host string)
	Forget       func()
	Scan, Submit func()
	// added runs once submit has saved the computer, and read once a code was scanned.
	Added, Read *func()
	// anyTLS takes what a pasted anytls:// link leaves open.
	AnyTLS AnyTLSForm
}

// OnboardingForm is what the wizard and its phone sheet share.
type OnboardingForm struct {
	Title, Failure, NextLabel  func() string
	Busy                       func() bool
	Next, Back, RunDemo, Close func()
}

// PromptForm is what the dialog that fills in a saved prompt and its phone sheet share.
type PromptForm struct {
	Values      func() map[string]string
	Set         func(name, value string)
	Attach      func(field protocol.PromptField, files []state.CardFile)
	Detach      func(field protocol.PromptField, path string)
	Missing     func() []string
	Ready       func() bool
	Submit      func()
	SubmitLabel func() string
	// Used are the earlier uses of the prompt, the newest first, Listing whether they show in place of the fields, Use fills in the fields as they were, and Forget removes one.
	Used    func() []protocol.PromptUse
	Listing *core.Signal[bool]
	Use     func(protocol.PromptUse)
	Forget  func(protocol.PromptUse)
	// First is the first field that is typed in.
	First *core.Ref
}

// PromptEditorForm is what the prompt editor and its phone sheet share.
type PromptEditorForm struct {
	Name, Title, Desc, Body, Provider, Model, Mode, Thinking *core.Signal[string]

	Heading, Problem      func() string
	Variables             []string
	Rows                  func() []PromptEditorRow
	UpdateRow             func(key string, edit func(*protocol.PromptField))
	AddField              func() (key string)
	RemoveField           func(key string)
	FieldTypes            func() []ui.Option[protocol.PromptFieldType]
	SetProvider, SetModel func(string)

	Providers, Models, Modes, Thinkings func() []ui.Option[string]
	// known is whether the provider is one the host has, and thinks whether its model has thinking levels.
	Known, Thinks, Saving, Valid func() bool
	Save                         func()
}

// ArenaForm is what the arena launcher and its phone sheet share.
type ArenaForm struct {
	Unavailable         func() bool
	Base, Prompt, Check *core.Signal[string]
	Checks              func() bool
	Slots               func() []ArenaSlotDraft
	Workspaces          func() []protocol.Workspace
	Providers           func() []protocol.ProviderSnapshotEntry
	SetProvider         func(slotID string, p protocol.ProviderSnapshotEntry)
	Add, Launch         func()
	Remove              func(slotID string)
}

// NewWorkspaceForm is what the new workspace dialog and its phone sheet share.
type NewWorkspaceForm struct {
	Path, Title, Branch, Prompt *core.Signal[string]
	Worktree                    func() bool
	SetWorktree                 func(bool)
	Launches, Providers         func() []ui.Option[string]
	Launch, Provider            func() string
	SetLaunch, SetProvider      func(string)
	Submit                      func()
}

// NewBotForm is what the new bot dialog and its phone sheet share.
type NewBotForm struct {
	Name, Handle, Purpose, Provider, Category, ImportDir, ImportReply *core.Signal[string]

	Permission    func() string
	SetPermission func(string)

	Templates              func() []protocol.BotTemplate
	Providers, Permissions func() []ui.Option[string]
	Use                    func(protocol.BotTemplate)
	Create, Scan, Apply    func()
}

// NewBotGroupForm is what the new bot group dialog and its phone sheet share.
type NewBotGroupForm struct {
	Name, Purpose, Routing, Lead *core.Signal[string]
	Members                      func() []string
	Toggle                       func(botID string)
	Routings, LeadOptions        func() []ui.Option[string]
	Leads                        func() bool
	Create                       func()
}
