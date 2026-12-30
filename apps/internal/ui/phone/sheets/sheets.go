package sheets

import (
	formdata "github.com/yldm-ai/kaji/apps/internal/ui/modals/forms"
)

func New() *formdata.Sheets {
	return &formdata.Sheets{
		AddHost:         AddHostSheet,
		AddProject:      AddProjectSheet,
		TeamImport:      TeamImportSheet,
		ArchiveConfirm:  ArchiveConfirmSheet,
		Arena:           ArenaSheet,
		BulkArchive:     BulkArchiveSheet,
		Changelog:       ChangelogSheet,
		ChatSearch:      ChatSearchSheet,
		Commit:          CommitSheet,
		ContentSearch:   ContentSearchSheet,
		ContextWindow:   ContextWindowSheet,
		Diagnostics:     DiagnosticsSheet,
		DirtyClose:      DirtyCloseSheet,
		Goal:            GoalSheet,
		ImportSession:   ImportSessionSheet,
		LabelManager:    LabelManagerSheet,
		Loop:            LoopSheet,
		ModelBrowser:    ModelBrowserSheet,
		NewBot:          NewBotSheet,
		NewBotGroup:     NewBotGroupSheet,
		NewWorkspace:    NewWorkspaceSheet,
		Onboarding:      OnboardingSheet,
		PairDevice:      PairDeviceSheet,
		PromptDelete:    PromptDeleteSheet,
		PromptEditor:    PromptEditorSheet,
		PromptForm:      PromptFormSheet,
		PromptImport:    PromptImportSheet,
		ReplaceDraft:    ReplaceDraftSheet,
		ResourceEnd:     ResourceEndSheet,
		Rewind:          RewindSheet,
		SaveChat:        SaveConversationSheet,
		SessionFiles:    SessionFilesSheet,
		SessionMove:     SessionMoveSheet,
		ShareTarget:     ShareTargetSheet,
		SignInLink:      SignInLinkSheet,
		Storage:         StorageSheet,
		Time:            TimeSheet,
		TitleRegenerate: TitleRegenerateSheet,
		TopicName:       TopicNameSheet,
		Translation:     TranslationSheet,
		WorkspaceMirror: WorkspaceMirrorSheet,
		WorkspaceRename: WorkspaceRenameSheet,
	}
}
