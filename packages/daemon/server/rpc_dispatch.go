//go:build !js

package server

import (
	"bytes"
	"context"
	"encoding/json"
	"sync"

	jsonv2 "github.com/go-json-experiment/json"
	"github.com/go-json-experiment/json/jsontext"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Pre-encoded JSON payloads for common fixed-shape RPC replies.
// marshalSessionReply emits json.RawMessage bytes directly via jsontext.Value without map allocations.
var (
	rawJSONOKTrue           = json.RawMessage(`{"ok":true}`)
	rawJSONOKFalse          = json.RawMessage(`{"ok":false}`)
	rawJSONDeletedTrue      = json.RawMessage(`{"deleted":true}`)
	rawJSONRemovedTrue      = json.RawMessage(`{"removed":true}`)
	rawJSONRemovedFalse     = json.RawMessage(`{"removed":false}`)
	rawJSONStoppedTrue      = json.RawMessage(`{"stopped":true}`)
	rawJSONCanceledTrue     = json.RawMessage(`{"canceled":true}`)
	rawJSONSavedTrue        = json.RawMessage(`{"saved":true}`)
	rawJSONClearedTrue      = json.RawMessage(`{"cleared":true}`)
	rawJSONClearedFalse     = json.RawMessage(`{"cleared":false}`)
	rawJSONClosedTrue       = json.RawMessage(`{"closed":true}`)
	rawJSONClosedFalse      = json.RawMessage(`{"closed":false}`)
	rawJSONUnsubscribedTrue = json.RawMessage(`{"unsubscribed":true}`)
	rawJSONResolvedTrue     = json.RawMessage(`{"resolved":true}`)
	rawJSONResolvedFalse    = json.RawMessage(`{"resolved":false}`)
	rawJSONAbortedTrue      = json.RawMessage(`{"aborted":true}`)
	rawJSONKilledTrue       = json.RawMessage(`{"killed":true}`)
	rawJSONMergedTrue       = json.RawMessage(`{"merged":true}`)
	rawJSONRenamedTrue      = json.RawMessage(`{"renamed":true}`)
	rawJSONEnabledTrue      = json.RawMessage(`{"enabled":true}`)
	rawJSONEnabledFalse     = json.RawMessage(`{"enabled":false}`)
)

func rawJSONBool(t, f json.RawMessage, v bool) json.RawMessage {
	if v {
		return t
	}
	return f
}

// sessionRouteHandler dispatches one SessionMessage to its leaf handler group.
type sessionRouteHandler func(d *Daemon, ctx context.Context, client *wsClient, sm protocol.SessionMessage) bool

// sessionSubRoutes maps every sub-handler RPC message type directly to its leaf handler
// in O(1), avoiding the 20+ sequential switch cascade in handleSessionRPC.
var sessionSubRoutes = buildSessionSubRoutes()

func buildSessionSubRoutes() map[string]sessionRouteHandler {
	m := make(map[string]sessionRouteHandler, 260)
	add := func(fn sessionRouteHandler, types ...string) {
		for _, t := range types {
			m[t] = fn
		}
	}

	// Pre-switch handlers in server.go
	add(func(d *Daemon, _ context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleAccessSessionRPC(c, sm)
	},
		protocol.MsgAccessPrincipalsListReq,
		protocol.MsgAccessPrincipalUpdateReq,
		protocol.MsgAccessPrincipalRevokeReq,
		protocol.MsgAccessInvitesListReq,
		protocol.MsgAccessLogListReq,
		protocol.MsgAccessInviteCreateReq,
		protocol.MsgAccessMCPClientCreateReq,
		protocol.MsgAccessInviteRevokeReq,
	)
	add(func(d *Daemon, _ context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleGitHubTokenRPC(c, sm)
	}, protocol.MsgGitHubTokenListReq, protocol.MsgGitHubTokenAddReq, protocol.MsgGitHubTokenRemoveReq)
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleProviderAuthRPC(ctx, c, sm)
	},
		protocol.MsgProviderAuthListReq,
		protocol.MsgProviderAuthStartReq,
		protocol.MsgProviderAuthCompleteReq,
		protocol.MsgProviderAuthCancelReq,
		protocol.MsgProviderAuthSaveTokenReq,
		protocol.MsgProviderAuthDisconnectReq,
		protocol.MsgProviderAuthProxyReq,
		protocol.MsgProviderAuthCloudflareOverviewReq,
	)
	add(func(d *Daemon, _ context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleToolHooksRPC(c, sm)
	},
		protocol.MsgToolHooksListReq,
		protocol.MsgToolHooksSaveReq,
		protocol.MsgToolHooksDeleteReq,
	)

	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleTimelineSyncRPC(ctx, c, sm)
	},
		protocol.MsgTimelineSetSubscriptionReq,
		protocol.MsgSessionEventsSetSubscriptionReq,
		protocol.MsgUnsubscribeReq,
		protocol.MsgTimelineListPromptsReq,
	)

	add(func(d *Daemon, _ context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleAttentionSessionRPC(c, sm)
	},
		protocol.MsgClientHeartbeat,
		protocol.MsgClearSessionAttentionReq,
		protocol.MsgWorkspaceClearAttentionReq,
		protocol.MsgWorkspaceSnoozeReq,
		protocol.MsgWorkspaceDoneSetReq,
		protocol.MsgWorkspaceMarkUnreadReq,
	)

	add(func(d *Daemon, _ context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleWorkspaceStatusRPC(c, sm)
	},
		protocol.MsgWorkspaceStatusSetReq,
		protocol.MsgWorkspaceBoardStatusReq,
	)

	add(func(d *Daemon, _ context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleWorkspaceFoldersRPC(c, sm)
	},
		protocol.MsgWorkspaceFoldersSetReq,
	)

	add(func(d *Daemon, _ context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleMuteLabelsRPC(c, sm)
	},
		protocol.MsgWorkspaceMuteSetReq,
		protocol.MsgSessionMuteSetReq,
		protocol.MsgWorkspaceColorSetReq,
		protocol.MsgWorkspaceLabelsEditReq,
	)

	add(func(d *Daemon, _ context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleScheduleWebhookRPC(c, sm)
	},
		protocol.MsgScheduleHooksReq,
		protocol.MsgScheduleHookSecretReq,
		protocol.MsgScheduleHookLogReq,
		protocol.MsgScheduleHookTestReq,
	)

	add(func(d *Daemon, _ context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleArenaCheckRPC(c, sm)
	},
		protocol.MsgArenaCheckReq,
		protocol.MsgArenaStandingsReq,
	)

	// Lifecycle / Update gate / Version / Keep-awake
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleLifecycleSessionRPC(ctx, c, sm)
	},
		protocol.MsgRestartServerReq,
		protocol.MsgShutdownServerReq,
		protocol.MsgDiagnosticsReq,
		protocol.MsgDaemonLogsReq,
		protocol.MsgProxyTestReq,
	)
	add(func(d *Daemon, _ context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleUpdateGateRPC(c, sm)
	},
		protocol.MsgDaemonBusyReq,
		protocol.MsgDaemonPrepareRestartReq,
		protocol.MsgDaemonPrepareRestartCancelReq,
	)
	add(func(d *Daemon, _ context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleVersionRPC(c, sm)
	},
		protocol.MsgDaemonVersionStatusReq,
		protocol.MsgDaemonVersionActionReq,
	)
	add(func(d *Daemon, _ context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleKeepAwakeRPC(c, sm)
	},
		protocol.MsgKeepAwakeGetReq,
		protocol.MsgKeepAwakeSetReq,
	)
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleStorageRPC(ctx, c, sm)
	},
		protocol.MsgStorageUsageReq,
		protocol.MsgStorageTidyReq,
	)

	// Worktree lifecycle & Workspace cleanup
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleWorktreeLifecycleRPC(ctx, c, sm)
	},
		protocol.MsgWorkspaceSetupRunReq,
		protocol.MsgWorkspaceSetupStatusReq,
		protocol.MsgWorkspaceRecoveryInspectReq,
		protocol.MsgWorkspaceArchiveInspectReq,
		protocol.MsgWorkspaceRecoveryRestoreReq,
		protocol.MsgWorktreeListReq,
		protocol.MsgWorktreeCreateReq,
		protocol.MsgWorktreeRemoveReq,
	)
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleWorkspaceCleanupRPC(ctx, c, sm)
	},
		protocol.MsgWorkspaceCleanupPreviewReq,
		protocol.MsgWorkspaceCleanupRunReq,
		protocol.MsgWorkspaceCleanupReportReq,
		protocol.MsgWorkspaceCleanupDeleteBranchesReq,
		protocol.MsgWorkspaceSpaceScanReq,
	)
	add(func(d *Daemon, _ context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleGCRPC(c, sm)
	},
		protocol.MsgGCRunReq,
	)

	// Session search & queue, Profiles, Usage, Workflows, Directory sync, Push, Speech
	add(func(d *Daemon, _ context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleSessionSearchRPC(c, sm)
	},
		protocol.MsgSessionSearchReq,
		protocol.MsgSessionFindByFileReq,
		protocol.MsgSessionFilesReq,
	)
	add(func(d *Daemon, _ context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleSessionQueueRPC(c, sm)
	},
		protocol.MsgSessionQueueRemoveReq,
		protocol.MsgSessionQueueReorderReq,
		protocol.MsgSessionQueueSendNowReq,
		protocol.MsgSessionQuestionAnswerReq,
		protocol.MsgSessionSteerReq,
	)
	add(func(d *Daemon, _ context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleProfilesRPC(c, sm)
	},
		protocol.MsgProfileListReq,
		protocol.MsgProfileSaveReq,
		protocol.MsgProfileDeleteReq,
	)
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleUsageRPC(ctx, c, sm)
	},
		protocol.MsgUsageSnapshotReq,
		protocol.MsgUsageHistoryReq,
	)
	add(func(d *Daemon, _ context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleWorkflowsRPC(c, sm)
	},
		protocol.MsgWorkflowListReq,
		protocol.MsgWorkflowSaveReq,
		protocol.MsgWorkflowDeleteReq,
		protocol.MsgWorkflowRunReq,
		protocol.MsgWorkflowRunsReq,
		protocol.MsgWorkflowCancelReq,
		protocol.MsgWorkflowGateResolveReq,
	)
	add(func(d *Daemon, _ context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleAutomationAttentionRPC(c, sm)
	},
		protocol.MsgAutomationSeenReq,
		protocol.MsgAutomationAlertsReq,
	)
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleDirectorySyncRPC(ctx, c, sm)
	},
		protocol.MsgDirSyncReq,
		protocol.MsgDirSyncManifestReq,
		protocol.MsgDirSyncReadReq,
		protocol.MsgDirSyncApplyReq,
	)
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handlePushRPC(ctx, c, sm)
	},
		protocol.MsgPushRegisterReq,
		protocol.MsgPushUnregisterReq,
		protocol.MsgPushListReq,
		protocol.MsgPushTestReq,
	)
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleSpeechRPC(ctx, c, sm)
	},
		protocol.MsgSpeechStatusReq,
		protocol.MsgSpeechKeySetReq,
		protocol.MsgSpeechVoicesReq,
		protocol.MsgSpeechTranscribeReq,
		protocol.MsgSpeechSynthesizeReq,
	)

	// Speech / Dictation
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleSpeechStreamRPC(ctx, c, sm)
	},
		protocol.MsgDictationStartReq,
		protocol.MsgDictationChunk,
		protocol.MsgDictationFinishReq,
		protocol.MsgDictationCancel,
		protocol.MsgSpeechLocalModelsListReq,
		protocol.MsgSpeechLocalModelsDownloadReq,
		protocol.MsgSpeechLocalModelsDeleteReq,
		protocol.MsgVoiceSessionEnsureReq,
	)

	// Checkout ops
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleCheckoutOpsRPC(ctx, c, sm)
	},
		protocol.MsgCheckoutMergeToBaseReq,
		protocol.MsgCheckoutMergeFromBaseReq,
		protocol.MsgCheckoutLastCommitReq,
		protocol.MsgCheckoutAmendReq,
		protocol.MsgCheckoutRenameBranchReq,
		protocol.MsgCheckoutFetchUpstreamReq,
		protocol.MsgCheckoutInitReq,
		protocol.MsgCheckoutOperationReq,
		protocol.MsgValidateBranchReq,
		protocol.MsgCheckoutCommitDiffReq,
		protocol.MsgCheckoutCommitFileDiffReq,
		protocol.MsgCheckoutDiffSubscribeReq,
		protocol.MsgCheckoutDiffUnsubscribeReq,
		protocol.MsgCheckoutSetAutoMergeReq,
		protocol.MsgCheckoutCheckDetailsReq,
		protocol.MsgPullRequestTimelineReq,
		protocol.MsgWorkspaceSetBaseBranchReq,
	)

	// Review notes
	add(func(d *Daemon, _ context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleReviewNotesRPC(c, sm)
	},
		protocol.MsgReviewNoteListReq,
		protocol.MsgReviewNoteUpsertReq,
		protocol.MsgReviewNoteDeleteReq,
		protocol.MsgReviewNoteResolveReq,
		protocol.MsgReviewNoteMarkSentReq,
	)

	// Boards
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleBoardsRPC(ctx, c, sm)
	},
		protocol.MsgBoardListReq,
		protocol.MsgBoardUpsertReq,
		protocol.MsgBoardDeleteReq,
		protocol.MsgBoardCardListReq,
		protocol.MsgBoardCardUpsertReq,
		protocol.MsgBoardCardDeleteReq,
		protocol.MsgBoardCardMoveReq,
		protocol.MsgBoardCardStartReq,
		protocol.MsgBoardCardSendBackReq,
		protocol.MsgBoardCardAcceptReq,
		protocol.MsgBoardAutoRunSetReq,
		protocol.MsgBoardProjectListReq,
		protocol.MsgBoardProjectSetReq,
		protocol.MsgBoardProjectSyncReq,
		protocol.MsgBoardProjectAddReq,
		protocol.MsgBoardIssuesSetReq,
		protocol.MsgBoardIssuesSyncReq,
		protocol.MsgBoardIssueOpenReq,
	)

	// Bots
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleBotsRPC(ctx, c, sm)
	},
		protocol.MsgBotListReq,
		protocol.MsgBotGetReq,
		protocol.MsgBotCreateReq,
		protocol.MsgBotUpdateReq,
		protocol.MsgBotDeleteReq,
		protocol.MsgBotSetPrimaryReq,
		protocol.MsgBotOrderReq,
		protocol.MsgBotTemplatesReq,
		protocol.MsgBotChatReq,
		protocol.MsgBotCallReq,
		protocol.MsgStudioPackageReq,
		protocol.MsgStudioOperationsReq,
		protocol.MsgStudioLimitsReq,
		protocol.MsgStudioProfileReq,
		protocol.MsgStudioReportsReq,
		protocol.MsgStudioStaffReq,
		protocol.MsgStudioEmployReq,
		protocol.MsgStudioControlReq,
		protocol.MsgStudioOrderReq,
		protocol.MsgBotWorkerSpawnReq,
		protocol.MsgBotMemoryGetReq,
		protocol.MsgBotSoulSetReq,
		protocol.MsgBotMemorySetReq,
		protocol.MsgBotMemoryTopicSetReq,
		protocol.MsgBotSkillSetReq,
		protocol.MsgBotMemoryUpkeepReq,
		protocol.MsgBotMemoryUndoReq,
		protocol.MsgBotItemListReq,
		protocol.MsgBotItemUpsertReq,
		protocol.MsgBotItemReplyReq,
		protocol.MsgBotItemReassignReq,
		protocol.MsgBotItemDeleteReq,
		protocol.MsgBotLookAroundReq,
		protocol.MsgBotSuggestionListReq,
		protocol.MsgBotSuggestionAcceptReq,
		protocol.MsgBotSuggestionDismissReq,
		protocol.MsgBotGroupListReq,
		protocol.MsgBotGroupUpsertReq,
		protocol.MsgBotGroupDeleteReq,
		protocol.MsgBotGroupMessagesReq,
		protocol.MsgBotGroupSendReq,
		protocol.MsgBotGroupStopReq,
		protocol.MsgBotGroupClearReq,
		protocol.MsgBotGroupContinueReq,
		protocol.MsgBotGroupMemoryGetReq,
		protocol.MsgBotGroupMemorySetReq,
		protocol.MsgBotGroupFileWriteReq,
		protocol.MsgBotGroupFileDeleteReq,
		protocol.MsgBotAccessListReq,
		protocol.MsgBotAccessAddReq,
		protocol.MsgBotAccessRemoveReq,
		protocol.MsgBotAccessOwnerOnlyReq,
		protocol.MsgBotConnectorListReq,
		protocol.MsgBotConnectorUpsertReq,
		protocol.MsgBotAppScanStartReq,
		protocol.MsgBotAppScanFinishReq,
		protocol.MsgBotConnectorRotateKeyReq,
		protocol.MsgBotConnectorDeleteReq,
		protocol.MsgBotChatListReq,
		protocol.MsgBotChatSendReq,
		protocol.MsgBotChatSetReq,
		protocol.MsgBotImportScanReq,
		protocol.MsgBotImportApplyReq,
	)

	// Prompts, Review, Ship, Files, Skills, Secrets
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handlePromptsRPC(ctx, c, sm)
	},
		protocol.MsgPromptListReq,
		protocol.MsgPromptUpsertReq,
		protocol.MsgPromptDeleteReq,
		protocol.MsgPromptOrderReq,
		protocol.MsgPromptRenderReq,
		protocol.MsgPromptRunReq,
		protocol.MsgPromptExportReq,
		protocol.MsgPromptImportReq,
		protocol.MsgPromptUsesReq,
		protocol.MsgPromptUsesForgetReq,
	)
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleReviewRPC(ctx, c, sm)
	},
		protocol.MsgReviewRunReq,
		protocol.MsgReviewListReq,
		protocol.MsgReviewChecksReq,
		protocol.MsgReviewSendReq,
		protocol.MsgReviewAckReq,
	)
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleShipRPC(ctx, c, sm)
	},
		protocol.MsgWorkspaceShipReq,
		protocol.MsgWorkspaceRestackReq,
		protocol.MsgWorkspaceRestackResolveReq,
	)
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleFileObservationRPC(ctx, c, sm)
	},
		protocol.MsgFileVersionReq,
		protocol.MsgFileSaveReq,
		protocol.MsgFileSubscribeReq,
		protocol.MsgFileUnsubscribeReq,
		protocol.MsgFileEntryCreateReq,
		protocol.MsgFileEntryDuplicateReq,
		protocol.MsgFileSearchReq,
		protocol.MsgFileContentSearchReq,
		protocol.MsgDirectoryChangesReq,
	)
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleSkillsSessionRPC(ctx, c, sm)
	},
		protocol.MsgAgentSkillsStatusReq,
		protocol.MsgAgentSkillsSaveReq,
		protocol.MsgAgentSkillsReconcileReq,
		protocol.MsgAgentSkillsUninstallReq,
		protocol.MsgRepositorySkillListReq,
		protocol.MsgRepositorySkillReviewReq,
		protocol.MsgRepositorySkillAddReq,
		protocol.MsgRepositorySkillRemoveReq,
		protocol.MsgSkillListReq,
	)
	add(func(d *Daemon, _ context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleSecretsRPC(c, sm)
	},
		protocol.MsgSecretListReq,
		protocol.MsgSecretSetReq,
		protocol.MsgSecretDeleteReq,
	)
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleSharedPagesRPC(ctx, c, sm)
	},
		protocol.MsgSharedPageListReq,
		protocol.MsgSharedPageServerReq,
		protocol.MsgSharedPagePrepareReq,
		protocol.MsgSharedPageShareReq,
		protocol.MsgSharedPageChangeReq,
		protocol.MsgSharedPageStopReq,
	)
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleMcpServersRPC(ctx, c, sm)
	},
		protocol.MsgMcpServerListReq,
		protocol.MsgMcpServerSetReq,
		protocol.MsgMcpServerDeleteReq,
		protocol.MsgMcpServerTestReq,
		protocol.MsgMcpSignInStartReq,
		protocol.MsgMcpSignInFinishReq,
		protocol.MsgMcpSignOutReq,
		protocol.MsgMcpDirectorySearchReq,
	)

	// Workspace variables, Listening ports, Arena, Issues
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleWorkspaceEnvRPC(ctx, c, sm)
	},
		protocol.MsgWorkspaceEnvGetReq,
		protocol.MsgWorkspaceEnvSetReq,
	)
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleListeningPortsRPC(ctx, c, sm)
	},
		protocol.MsgPortsListReq,
	)
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleArenaRPC(ctx, c, sm)
	},
		protocol.MsgArenaLaunchReq,
		protocol.MsgArenaAdoptReq,
	)
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleIssuesRPC(ctx, c, sm)
	},
		protocol.MsgForgeIssueListReq,
		protocol.MsgLinearIssueListReq,
		protocol.MsgJiraIssueListReq,
	)
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleProviderCatalogRPC(ctx, c, sm)
	},
		protocol.MsgSessionPreferencesGetReq,
		protocol.MsgSessionPreferencesUpdateReq,
		protocol.MsgProviderVerifyReq,
		protocol.MsgProviderRefreshReq,
		protocol.MsgProviderDiagnosticReq,
		protocol.MsgProviderUpdateCheckReq,
		protocol.MsgProviderUpdateReq,
		protocol.MsgProviderCommandsReq,
		protocol.MsgSubagentDefinitionsReq,
		protocol.MsgACPCatalogListReq,
		protocol.MsgACPCatalogAddReq,
		protocol.MsgProviderAccountAddReq,
		protocol.MsgProviderPoolStatusReq,
		protocol.MsgProviderCheckUpdatesReq,
		protocol.MsgProviderInstallReq,
	)
	add(func(d *Daemon, _ context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleAgentWorkerRPC(c, sm)
	},
		protocol.MsgAgentWorkerReq,
	)
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleBackgroundWorkRPC(ctx, c, sm)
	},
		protocol.MsgBackgroundWorkListReq,
		protocol.MsgBackgroundWorkOutputReq,
		protocol.MsgBackgroundWorkStopReq,
		protocol.MsgProviderSubagentsListReq,
		protocol.MsgProviderSubagentTimelineReq,
		protocol.MsgProviderSubagentsDismissReq,
		protocol.MsgSessionDetachReq,
		protocol.MsgArchiveFinishedSubagentsReq,
	)
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleChangeRequestSessionRPC(ctx, c, sm)
	},
		protocol.MsgWorkspaceTrustReq,
		protocol.MsgForgePRTimelineReq,
		protocol.MsgChangeRequestSubscribeReq,
		protocol.MsgChangeRequestUnsubReq,
		protocol.MsgChangeRequestWatchListReq,
		protocol.MsgWorktreeArchiveReq,
	)
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleLockSessionRPC(ctx, c, sm)
	},
		protocol.MsgSessionLockListReq,
		protocol.MsgSessionLockAcquireReq,
		protocol.MsgSessionLockReleaseReq,
		protocol.MsgSessionLockRenewReq,
		protocol.MsgSessionLockNotifyReq,
		protocol.MsgSessionLockDropReq,
	)
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleForgeSessionRPC(ctx, c, sm)
	},
		protocol.MsgForgeInfoReq,
		protocol.MsgForgeAccountsReq,
		protocol.MsgForgeSearchReq,
		protocol.MsgForgeItemReq,
		protocol.MsgForgeAutoMergeReq,
		protocol.MsgForgePRThreadReplyReq,
		protocol.MsgForgePRThreadResolveReq,
		protocol.MsgForgePRReviewSubmitReq,
		protocol.MsgSessionPRRefListReq,
		protocol.MsgForgePRListReq,
		protocol.MsgForgePRChecksReq,
		protocol.MsgForgeRepoSearchReq,
		protocol.MsgGitCloneReq,
	)
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleConnectedHostsRPC(ctx, c, sm)
	},
		protocol.MsgDaemonClientsListReq,
		protocol.MsgDaemonClientKickReq,
		protocol.MsgHubUpdateHostReq,
		protocol.MsgHubRouteOpenReq,
		protocol.MsgHubRouteFrame,
		protocol.MsgHubRouteCloseReq,
		protocol.MsgHubRouteCallReq,
		protocol.MsgHubFleetSyncReq,
		protocol.MsgNetTunnelTicketReq,
		protocol.MsgHubHostsReq,
		protocol.MsgHubAddHostReq,
		protocol.MsgHubRemoveReq,
		protocol.MsgHubProbeReq,
	)
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleTunnelExposureRPC(ctx, c, sm)
	},
		protocol.MsgTunnelProvidersReq,
		protocol.MsgTunnelExposuresReq,
		protocol.MsgTunnelExposureOpenReq,
		protocol.MsgTunnelExposureCloseReq,
		protocol.MsgScriptTunnelOpenReq,
		protocol.MsgScriptTunnelCloseReq,
		protocol.MsgTunnelStatusReq,
		protocol.MsgTunnelStartReq,
		protocol.MsgTunnelStopReq,
	)
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleTerminalSessionRPC(ctx, c, sm)
	},
		protocol.MsgTerminalRenameReq,
		protocol.MsgTerminalInputReq,
		protocol.MsgTerminalFocusReq,
		protocol.MsgTerminalRunningReq,
	)
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handlePluginRuntimeRPC(ctx, c, sm)
	},
		protocol.MsgPluginLogsReq,
		protocol.MsgPluginReloadReq,
		protocol.MsgPluginCatalogReq,
		protocol.MsgPluginSourceInstallReq,
		protocol.MsgPluginUpdatePreviewReq,
		protocol.MsgPluginUpdateApplyReq,
		protocol.MsgPluginRPCSubscribeReq,
		protocol.MsgPluginRPCUnsubscribeReq,
		protocol.MsgPluginGlobalSetReq,
		protocol.MsgSessionTimelineAppendReq,
		protocol.MsgPluginSettingsGetReq,
		protocol.MsgPluginSettingsSetReq,
		protocol.MsgPluginInvokeReq,
		protocol.MsgPluginExecCommandReq,
	)
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleWorkspaceShellRPC(ctx, c, sm)
	},
		protocol.MsgProjectSuggestReq,
		protocol.MsgProjectCreateDirReq,
		protocol.MsgProjectIconReq,
		protocol.MsgProjectSetupSuggestReq,
	)

	// Remaining server.go fallback chain
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleMetadataSessionRPC(ctx, c, sm)
	},
		protocol.MsgMetadataCommitMessageReq,
		protocol.MsgMetadataPullRequestReq,
		protocol.MsgMetadataPlanBoardReq,
		protocol.MsgMetadataImprovePromptReq,
		protocol.MsgMetadataTranslateReq,
		protocol.MsgMetadataSuggestRepliesReq,
		protocol.MsgCheckoutDiffRankReq,
	)
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleTitleRPC(ctx, c, sm)
	},
		protocol.MsgSessionTitleRegenerateReq,
		protocol.MsgWorkspaceTitleRegenerateReq,
	)
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleTopicRPC(ctx, c, sm)
	},
		protocol.MsgWorkspaceTopicSetReq,
		protocol.MsgWorkspaceTopicRenameReq,
		protocol.MsgWorkspaceTopicSortReq,
	)
	add(func(d *Daemon, _ context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleRuleProposalRPC(c, sm)
	},
		protocol.MsgSessionRuleProposalResolveReq,
	)
	add(func(d *Daemon, _ context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleSkillProposalRPC(c, sm)
	},
		protocol.MsgSessionSkillProposalResolveReq,
	)
	add(func(d *Daemon, _ context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleStoredRulesRPC(c, sm)
	},
		protocol.MsgRuleListReq,
		protocol.MsgRuleSaveReq,
		protocol.MsgRuleDeleteReq,
	)
	add(func(d *Daemon, _ context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleKnowledgeRPC(c, sm)
	},
		protocol.MsgKnowledgeListReq,
		protocol.MsgKnowledgeGetReq,
		protocol.MsgKnowledgeSetReq,
		protocol.MsgKnowledgeDeleteReq,
	)
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleSessionOpsRPC(ctx, c, sm)
	},
		protocol.MsgSessionReloadReq,
		protocol.MsgSessionUsageLimitSetReq,
		protocol.MsgSessionLimitsSetReq,
		protocol.MsgSessionCompactReq,
		protocol.MsgSessionAutoCompactSetReq,
		protocol.MsgSessionPermissionRuleRemoveReq,
		protocol.MsgSessionLaterAddReq,
		protocol.MsgSessionLaterChangeReq,
		protocol.MsgSessionSideChatCreateReq,
		protocol.MsgSessionGoalSetReq,
		protocol.MsgSessionGoalUpdateReq,
		protocol.MsgSessionGoalClearReq,
		protocol.MsgSessionProgressReportReq,
		protocol.MsgSessionAutoAnswerReq,
	)
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleBrowserHostRPC(ctx, c, sm)
	},
		protocol.MsgBrowserHostRegisterReq,
		protocol.MsgBrowserAutomationResultReq,
		protocol.MsgBrowserResultReq,
	)
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleResourcesSessionRPC(ctx, c, sm)
	},
		protocol.MsgMachineStatusReq,
		protocol.MsgResourcesSnapshotReq,
		protocol.MsgResourcesEndReq,
	)
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handlePlacementRPC(ctx, c, sm)
	},
		protocol.MsgHostLoadReq,
		protocol.MsgPlacementStatusReq,
		protocol.MsgFleetStatusReq,
		protocol.MsgPlacementPlaceReq,
		protocol.MsgPlacementGiveUpReq,
		protocol.MsgPlacementRelieveReq,
		protocol.MsgHostReserveReq,
		protocol.MsgPlacementSetReq,
	)
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleSwarmRPC(ctx, c, sm)
	},
		protocol.MsgSwarmStatusReq,
		protocol.MsgSwarmEventsReq,
		protocol.MsgSwarmEndReq,
		protocol.MsgSwarmMessageReq,
	)
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleSandboxRPC(ctx, c, sm)
	},
		protocol.MsgSandboxPrepareReq,
		protocol.MsgSandboxStartReq,
		protocol.MsgSandboxReadReq,
		protocol.MsgSandboxStopReq,
		protocol.MsgSandboxListReq,
	)
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleCloudRPC(ctx, c, sm)
	},
		protocol.MsgCloudStatusReq,
		protocol.MsgCloudLoginReq,
		protocol.MsgCloudLogoutReq,
		protocol.MsgCloudQuoteReq,
		protocol.MsgCloudApproveReq,
		protocol.MsgCloudDestroyReq,
		protocol.MsgCloudImagesReq,
		protocol.MsgCloudActivityReq,
		protocol.MsgCloudSalvageReq,
		protocol.MsgCloudSalvageStateReq,
	)
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleNodeCredentialsRPC(ctx, c, sm)
	},
		protocol.MsgNodeCredentialsListReq,
		protocol.MsgNodeCredentialsPrepareReq,
		protocol.MsgNodeCredentialsInstallReq,
		protocol.MsgNodeCredentialsQuotaReq,
		protocol.MsgNodeCredentialsClearReq,
	)
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleControlRPC(ctx, c, sm)
	},
		protocol.MsgControlWatchReq,
		protocol.MsgControlStatusReq,
		protocol.MsgControlSessionsReq,
		protocol.MsgControlHostReq,
		protocol.MsgControlTaskRegisterReq,
		protocol.MsgControlDigestReq,
		protocol.MsgControlPromoteReq,
		protocol.MsgControlSeenReq,
		protocol.MsgControlTestReq,
		protocol.MsgControlEventsReq,
		protocol.MsgControlBrainReq,
		protocol.MsgControlPagesReq,
		protocol.MsgControlLinkCreateReq,
	)
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleTaskRPC(ctx, c, sm)
	},
		protocol.MsgTaskListReq,
		protocol.MsgTaskGetReq,
		protocol.MsgTaskAcceptReq,
		protocol.MsgTaskArchiveReq,
		protocol.MsgTaskSyncReq,
		protocol.MsgTaskBoardReq,
		protocol.MsgTaskExportReq,
		protocol.MsgTaskCreateReq,
		protocol.MsgTaskUpdateReq,
		protocol.MsgTaskLinkReq,
		protocol.MsgTaskAgainReq,
	)
	add(func(d *Daemon, _ context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleRemoteDesktopSessionRPC(c, sm)
	},
		protocol.MsgRemoteDesktopStatusReq,
		protocol.MsgRemoteDesktopPermissionsReq,
		protocol.MsgRemoteDesktopForgetAppReq,
		protocol.MsgRemoteDesktopStartReq,
		protocol.MsgRemoteDesktopVideoReq,
		protocol.MsgRemoteDesktopUnlockAnswered,
		protocol.MsgRemoteDesktopStopReq,
	)
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleRemoteSimulatorRPC(ctx, c, sm)
	},
		protocol.MsgRemoteSimulatorsReq,
		protocol.MsgRemoteSimulatorSetReq,
	)
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleRemoteWindowRPC(c, sm)
	},
		protocol.MsgRemoteWindowsReq,
		protocol.MsgRemoteWindowFrontReq,
	)
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleRemoteDeviceRPC(ctx, c, sm)
	},
		protocol.MsgRemoteDevicePressReq,
		protocol.MsgRemoteDeviceShotReq,
		protocol.MsgRemoteDeviceInstallReq,
		protocol.MsgRemoteDeviceLogcatReq,
	)
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleSessionMoveRPC(ctx, c, sm)
	},
		protocol.MsgSessionMoveEstimateReq,
		protocol.MsgSessionMoveStartReq,
		protocol.MsgSessionMoveCancelReq,
		protocol.MsgSessionMoveListReq,
		protocol.MsgSessionImportPreflightReq,
		protocol.MsgSessionImportReq,
	)
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleSessionReadRPC(ctx, c, sm)
	},
		protocol.MsgSessionReadReq,
		protocol.MsgSessionActivityReq,
		protocol.MsgSessionBriefReq,
	)
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleMirrorRPC(ctx, c, sm)
	},
		protocol.MsgWorkspaceMirrorPackageReq,
		protocol.MsgWorkspaceMirrorUnsubscribeReq,
		protocol.MsgMirrorStartReq,
		protocol.MsgMirrorPauseReq,
		protocol.MsgMirrorStopReq,
		protocol.MsgMirrorListReq,
	)
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handlePhoneUIRPC(ctx, c, sm)
	},
		protocol.MsgPhoneUIReq,
		protocol.MsgPhoneUIReadReq,
	)
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleKilnRPC(ctx, c, sm)
	},
		protocol.MsgKilnStatusReq,
		protocol.MsgKilnBuildReq,
		protocol.MsgKilnCancelReq,
		protocol.MsgKilnExportMovieReq,
		protocol.MsgKilnReadModelReq,
	)
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleGoogleWorkRPC(ctx, c, sm)
	},
		protocol.MsgGoogleWorkStatusReq,
		protocol.MsgGoogleWorkImportClientReq,
		protocol.MsgGoogleWorkConnectStartReq,
		protocol.MsgGoogleWorkConnectCancelReq,
		protocol.MsgGoogleWorkDisconnectReq,
		protocol.MsgGoogleWorkRecentReq,
		protocol.MsgGoogleWorkCreateReq,
		protocol.MsgGoogleWorkMailDraftReq,
		protocol.MsgGoogleWorkMailReviewReq,
		protocol.MsgGoogleWorkMailSendReq,
	)
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleProjectImportRPC(ctx, c, sm)
	},
		protocol.MsgGitHubStatusReq,
		protocol.MsgGitHubConnectStartReq,
		protocol.MsgGitHubConnectCancelReq,
		protocol.MsgGitHubDisconnectReq,
		protocol.MsgGitHubRepoListReq,
		protocol.MsgProjectImportReq,
		protocol.MsgProjectSyncReq,
	)
	add(func(d *Daemon, _ context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleOwnBrowserRPC(c, sm)
	},
		protocol.MsgHostBrowserStatusReq,
	)
	add(func(d *Daemon, _ context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleCanvasRPC(c, sm)
	},
		protocol.MsgCanvasWatchReq,
		protocol.MsgCanvasUnwatchReq,
	)
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleGitHostRPC(ctx, c, sm)
	},
		protocol.MsgGitHostRunReq,
		protocol.MsgGitHostReadReq,
		protocol.MsgGitHostCancelReq,
		protocol.MsgGitHostFileReq,
	)
	add(func(d *Daemon, ctx context.Context, c *wsClient, sm protocol.SessionMessage) bool {
		return d.handleDeployRPC(ctx, c, sm)
	},
		protocol.MsgDeployProjectReq,
		protocol.MsgDeployStatusReq,
		protocol.MsgDeployReleasesReq,
		protocol.MsgDeployPlanReq,
		protocol.MsgDeployApplyReq,
		protocol.MsgDeployLogsReq,
		protocol.MsgDeployReadReq,
		protocol.MsgDeployCancelReq,
		protocol.MsgDeployAppliesReq,
		protocol.MsgDeployFollowReq,
	)

	return m
}

// handleSubjectRPC asks the handlers of the single subjects in turn. Only a type that sessionSubRoutes does not name comes this way.
func (d *Daemon) handleSubjectRPC(ctx context.Context, client *wsClient, sm protocol.SessionMessage) bool {
	return d.handleSessionSearchRPC(client, sm) ||
		d.handleSessionQueueRPC(client, sm) ||
		d.handleProfilesRPC(client, sm) ||
		d.handleUsageRPC(ctx, client, sm) ||
		d.handleWorkflowsRPC(client, sm) ||
		d.handleAutomationAttentionRPC(client, sm) ||
		d.handleDirectorySyncRPC(ctx, client, sm) ||
		d.handlePushRPC(ctx, client, sm) ||
		d.handleSpeechRPC(ctx, client, sm) ||
		d.handleSpeechStreamRPC(ctx, client, sm) ||
		d.handleCheckoutOpsRPC(ctx, client, sm) ||
		d.handleReviewNotesRPC(client, sm) ||
		d.handleBoardsRPC(ctx, client, sm) ||
		d.handleBotsRPC(ctx, client, sm) ||
		d.handlePromptsRPC(ctx, client, sm) ||
		d.handleReviewRPC(ctx, client, sm) ||
		d.handleShipRPC(ctx, client, sm) ||
		d.handleFileObservationRPC(ctx, client, sm) ||
		d.handleSkillsSessionRPC(ctx, client, sm) ||
		d.handleSharedPagesRPC(ctx, client, sm) ||
		d.handleSecretsRPC(client, sm) ||
		d.handleWorkspaceEnvRPC(ctx, client, sm) ||
		d.handleListeningPortsRPC(ctx, client, sm) ||
		d.handleArenaRPC(ctx, client, sm) ||
		d.handleIssuesRPC(ctx, client, sm) ||
		d.handleProviderCatalogRPC(ctx, client, sm) ||
		d.handleBackgroundWorkRPC(ctx, client, sm) ||
		d.handleChangeRequestSessionRPC(ctx, client, sm) ||
		d.handleLockSessionRPC(ctx, client, sm) ||
		d.handleForgeSessionRPC(ctx, client, sm) ||
		d.handleConnectedHostsRPC(ctx, client, sm) ||
		d.handleTerminalSessionRPC(ctx, client, sm) ||
		d.handlePluginRuntimeRPC(ctx, client, sm) ||
		d.handleWorkspaceShellRPC(ctx, client, sm)
}

type inboundPayloadField struct {
	parent *inboundEnvelopeWire
}

func (f *inboundPayloadField) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	w := f.parent
	if w != nil && w.Type == protocol.EnvelopeSession {
		w.session.reset()
		if err := jsonv2.UnmarshalDecode(dec, &w.session); err != nil {
			return err
		}
		w.hasSession = true
		return nil
	}
	val, err := dec.ReadValue()
	if err != nil {
		return err
	}
	if w != nil {
		w.rawPayload = bytes.Clone(val)
		w.hasSession = false
	}
	return nil
}

type inboundDataField struct {
	parent *inboundSessionPayload
}

func (f *inboundDataField) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	p := f.parent
	if p != nil && p.wire != nil {
		if p.wire.allowHB && p.Type == protocol.MsgClientHeartbeat {
			p.hb = protocol.ClientHeartbeat{}
			if err := jsonv2.UnmarshalDecode(dec, &p.hb); err != nil {
				return err
			}
			p.hasHB = true
			p.hasRD = false
			p.rawData = nil
			return nil
		}
		if p.wire.allowRD && p.Type == protocol.MsgRemoteDesktopInput {
			p.rdInput = protocol.RemoteDesktopInput{}
			if err := jsonv2.UnmarshalDecode(dec, &p.rdInput); err != nil {
				return err
			}
			p.hasRD = true
			p.hasHB = false
			p.rawData = nil
			return nil
		}
	}
	val, err := dec.ReadValue()
	if err != nil {
		return err
	}
	if p != nil {
		p.rawData = bytes.Clone(val)
		p.hasHB = false
		p.hasRD = false
	}
	return nil
}

type inboundSessionPayload struct {
	Type           string           `json:"type"`
	RequestID      string           `json:"requestId,omitempty"`
	SubscriptionID string           `json:"subscriptionId,omitempty"`
	Subscribe      bool             `json:"subscribe,omitempty"`
	Error          string           `json:"error,omitempty"`
	Code           string           `json:"code,omitempty"`
	Data           inboundDataField `json:"data,omitempty"`

	wire    *inboundEnvelopeWire
	rawData json.RawMessage
	hb      protocol.ClientHeartbeat
	rdInput protocol.RemoteDesktopInput
	hasHB   bool
	hasRD   bool
}

func (p *inboundSessionPayload) reset() {
	p.Type = ""
	p.RequestID = ""
	p.SubscriptionID = ""
	p.Subscribe = false
	p.Error = ""
	p.Code = ""
	p.rawData = nil
	p.hasHB = false
	p.hasRD = false
}

func (p *inboundSessionPayload) message() protocol.SessionMessage {
	return protocol.SessionMessage{
		Type:           p.Type,
		RequestID:      p.RequestID,
		SubscriptionID: p.SubscriptionID,
		Subscribe:      p.Subscribe,
		Error:          p.Error,
		Code:           p.Code,
		Data:           p.rawData,
	}
}

type inboundEnvelopeWire struct {
	Type               protocol.EnvelopeType        `json:"type"`
	ClientID           string                       `json:"clientId,omitempty"`
	ClientType         protocol.ClientType          `json:"clientType,omitempty"`
	ProtocolVersion    int                          `json:"protocolVersion,omitempty"`
	MinProtocolVersion int                          `json:"minProtocolVersion,omitempty"`
	AppVersion         string                       `json:"appVersion,omitempty"`
	Capabilities       *protocol.ClientCapabilities `json:"capabilities,omitempty"`
	AuthToken          string                       `json:"authToken,omitempty"`
	Timestamp          int64                        `json:"timestamp,omitempty"`
	Payload            inboundPayloadField          `json:"payload,omitempty"`
	Recording          bool                         `json:"recording,omitempty"`
	ClientInfo         *protocol.HelloClientInfo    `json:"clientInfo,omitempty"`
	Permissions        []protocol.DaemonPermission  `json:"permissions,omitempty"`

	session    inboundSessionPayload
	rawPayload json.RawMessage
	hasSession bool
	allowHB    bool
	allowRD    bool
}

var inboundEnvelopeWirePool = sync.Pool{
	New: func() any {
		return newInboundEnvelopeWire()
	},
}

func getInboundEnvelopeWire() *inboundEnvelopeWire {
	return inboundEnvelopeWirePool.Get().(*inboundEnvelopeWire)
}

func putInboundEnvelopeWire(w *inboundEnvelopeWire) {
	if w == nil {
		return
	}
	w.reset(false, false)
	w.session.hb = protocol.ClientHeartbeat{}
	w.session.rdInput = protocol.RemoteDesktopInput{}
	inboundEnvelopeWirePool.Put(w)
}

func newInboundEnvelopeWire() *inboundEnvelopeWire {
	w := &inboundEnvelopeWire{}
	w.Payload.parent = w
	w.session.wire = w
	w.session.Data.parent = &w.session
	return w
}

func (w *inboundEnvelopeWire) reset(allowHB, allowRD bool) {
	w.Type = ""
	w.ClientID = ""
	w.ClientType = ""
	w.ProtocolVersion = 0
	w.MinProtocolVersion = 0
	w.AppVersion = ""
	w.Capabilities = nil
	w.AuthToken = ""
	w.Timestamp = 0
	w.Recording = false
	w.ClientInfo = nil
	w.Permissions = nil
	w.rawPayload = nil
	w.hasSession = false
	w.allowHB = allowHB
	w.allowRD = allowRD
	w.session.reset()
}

func (w *inboundEnvelopeWire) envelope() protocol.Envelope {
	return protocol.Envelope{
		Type:               w.Type,
		ClientID:           w.ClientID,
		ClientType:         w.ClientType,
		ProtocolVersion:    w.ProtocolVersion,
		MinProtocolVersion: w.MinProtocolVersion,
		AppVersion:         w.AppVersion,
		Capabilities:       w.Capabilities,
		AuthToken:          w.AuthToken,
		Timestamp:          w.Timestamp,
		Payload:            w.rawPayload,
		Recording:          w.Recording,
		ClientInfo:         w.ClientInfo,
		Permissions:        w.Permissions,
	}
}

// decode decodes one inbound WebSocket JSON frame in a single go-json-experiment/json pass,
// reusing the connection's scratch struct and decoding high-frequency heartbeat / remote-desktop
// payloads directly into typed structs without intermediate json.RawMessage copies.
func (w *inboundEnvelopeWire) decode(data []byte, allowHB, allowRD bool) error {
	w.reset(allowHB, allowRD)
	if err := unmarshalWireJSON(data, w); err != nil {
		return err
	}
	if w.Type == protocol.EnvelopeSession {
		if !w.hasSession && len(w.rawPayload) > 0 {
			w.session.reset()
			if err := unmarshalWireJSON(w.rawPayload, &w.session); err != nil {
				return err
			}
			w.hasSession = true
		}
		// Guard against pathological duplicate "type" keys after "data" inside payload.
		if (w.session.hasHB && w.session.Type != protocol.MsgClientHeartbeat) ||
			(w.session.hasRD && w.session.Type != protocol.MsgRemoteDesktopInput) {
			return w.decode(data, false, false)
		}
	}
	return nil
}

// decodeInboundEnvelope decodes one inbound WebSocket envelope and its nested SessionMessage
// in a single go-json-experiment/json pass.
func decodeInboundEnvelope(data []byte) (env protocol.Envelope, sm protocol.SessionMessage, hasSession bool, err error) {
	w := newInboundEnvelopeWire()
	if err := w.decode(data, false, false); err != nil {
		return protocol.Envelope{}, protocol.SessionMessage{}, false, err
	}
	return w.envelope(), w.session.message(), w.hasSession, nil
}
