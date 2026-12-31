//go:build !js && !ios

package main

import (
	"testing"

	"github.com/yldm-ai/kaji/apps/internal/uitest/acceptance"
	"github.com/yldm-ai/kaji/apps/internal/uitest/automation"
	"github.com/yldm-ai/kaji/apps/internal/uitest/chat"
	"github.com/yldm-ai/kaji/apps/internal/uitest/gitops"
	"github.com/yldm-ai/kaji/apps/internal/uitest/hosts"
	"github.com/yldm-ai/kaji/apps/internal/uitest/navigation"
	"github.com/yldm-ai/kaji/apps/internal/uitest/phone"
	"github.com/yldm-ai/kaji/apps/internal/uitest/sessions"
	"github.com/yldm-ai/kaji/apps/internal/uitest/settings"
	"github.com/yldm-ai/kaji/apps/internal/uitest/workspaces"
)

// NSGo discovers native tests in the app package. Each entry runs the same scenario on the native and headless hosts.

func TestKajiAcceptMobileI18nPhone(t *testing.T) { acceptance.AcceptMobileI18nPhone(t) }
func TestKajiAcceptPhoneThread(t *testing.T)     { acceptance.AcceptPhoneThread(t) }
func TestKajiAcceptPhoneTools(t *testing.T)      { acceptance.AcceptPhoneTools(t) }
func TestKajiAcceptDeployPhone(t *testing.T)     { acceptance.AcceptDeployPhone(t) }

func TestKajiSessionReasons(t *testing.T)   { sessions.SessionReasons(t) }
func TestKajiSessionBrief(t *testing.T)     { sessions.SessionBrief(t) }
func TestKajiImprovePrompt(t *testing.T)    { sessions.ImprovePrompt(t) }
func TestKajiReplyTranslation(t *testing.T) { sessions.ReplyTranslation(t) }
func TestKajiSuggestedReplies(t *testing.T) { sessions.SuggestedReplies(t) }
func TestKajiTopics(t *testing.T)           { sessions.Topics(t) }
func TestKajiOrcaBotsJapaneseAndMobileVisual(t *testing.T) {
	sessions.OrcaBotsJapaneseAndMobileVisual(t)
}
func TestKajiSessionFiles(t *testing.T) { sessions.SessionFiles(t) }

func TestKajiConnectorProject(t *testing.T)      { acceptance.ConnectorProject(t) }
func TestKajiAutomationAlerts(t *testing.T)      { automation.AlertsWhereThePersonLooks(t) }
func TestKajiResultsOfSchedules(t *testing.T)    { automation.ResultsOfSchedules(t) }
func TestKajiAlertsOfEveryComputer(t *testing.T) { automation.AlertsOfEveryComputer(t) }
func TestKajiHandOrder(t *testing.T)             { automation.HandOrder(t) }

func TestKajiPictureViewer(t *testing.T)             { chat.PictureViewer(t) }
func TestKajiCodeInReplies(t *testing.T)             { chat.CodeInReplies(t) }
func TestKajiReadAloud(t *testing.T)                 { chat.ReadAloud(t) }
func TestKajiToolPictures(t *testing.T)              { chat.ToolPictures(t) }
func TestKajiRewindShowsFiles(t *testing.T)          { chat.RewindShowsFiles(t) }
func TestKajiStepsOnAPhoneShowTheirEnd(t *testing.T) { chat.StepsOnAPhoneShowTheirEnd(t) }
func TestKajiCalmTranscript(t *testing.T)            { chat.CalmTranscript(t) }
func TestKajiClaudeLiveFile(t *testing.T)            { chat.ClaudeLiveFile(t) }

func TestKajiPhoneBotCall(t *testing.T) { chat.PhoneBotCall(t) }

func TestKajiDiffFileOrdering(t *testing.T)    { gitops.DiffFileOrdering(t) }
func TestKajiIssueCards(t *testing.T)          { gitops.IssueCards(t) }
func TestKajiIssueWork(t *testing.T)           { gitops.IssueWork(t) }
func TestKajiBoardProject(t *testing.T)        { gitops.BoardProject(t) }
func TestKajiBoardIssues(t *testing.T)         { gitops.BoardIssues(t) }
func TestKajiBoardSettings(t *testing.T)       { gitops.BoardSettings(t) }
func TestKajiFailedChecks(t *testing.T)        { gitops.FailedChecks(t) }
func TestKajiDiffImages(t *testing.T)          { gitops.DiffImages(t) }
func TestKajiChangesWithoutLines(t *testing.T) { gitops.ChangesWithoutLines(t) }
func TestKajiVeryLargeDiff(t *testing.T)       { gitops.VeryLargeDiff(t) }
func TestKajiFolderRepositories(t *testing.T)  { gitops.FolderRepositories(t) }
func TestKajiStartRepository(t *testing.T)     { gitops.StartRepository(t) }
func TestKajiSwitchRepository(t *testing.T)    { gitops.SwitchRepository(t) }

func TestRemoteDesktopTransfers(t *testing.T)            { hosts.RemoteDesktopTransfers(t) }
func TestRemoteDesktopUnlock(t *testing.T)               { hosts.RemoteDesktopUnlock(t) }
func TestRemoteDesktopNoScreenSharing(t *testing.T)      { hosts.RemoteDesktopNoScreenSharing(t) }
func TestKajiDevelopmentLaunch(t *testing.T)             { navigation.DevelopmentLaunch(t) }
func TestKajiNodesPhone(t *testing.T)                    { hosts.NodesPhone(t) }
func TestKajiNodesClusterPhone(t *testing.T)             { hosts.NodesClusterPhone(t) }
func TestKajiPhoneWorksInAProjectElsewhere(t *testing.T) { hosts.PhoneWorksInAProjectElsewhere(t) }
func TestKajiPhoneSendsToAChosenComputer(t *testing.T)   { hosts.PhoneSendsToAChosenComputer(t) }
func TestKajiPhoneUsageOfEveryComputer(t *testing.T)     { hosts.PhoneUsageOfEveryComputer(t) }
func TestAnyTLSHost(t *testing.T)                        { hosts.AnyTLSHost(t) }
func TestRemoteDesktopShowsWindows(t *testing.T)         { hosts.RemoteDesktopShowsWindows(t) }
func TestRemoteDesktopPicksComputer(t *testing.T)        { hosts.RemoteDesktopPicksComputer(t) }
func TestRemoteDesktopTellsComputersApart(t *testing.T)  { hosts.RemoteDesktopTellsComputersApart(t) }
func TestRemoteDesktopRefusesDevice(t *testing.T)        { hosts.RemoteDesktopRefusesDevice(t) }
func TestRemoteDesktopVideoFromPhone(t *testing.T)       { hosts.RemoteDesktopVideoFromPhone(t) }
func TestRemoteDesktopKeepsThePhoneOn(t *testing.T)      { hosts.RemoteDesktopKeepsThePhoneOn(t) }
func TestRemoteDesktopPhoneClipboard(t *testing.T)       { hosts.RemoteDesktopPhoneClipboard(t) }
func TestRemoteDesktopFromPhone(t *testing.T)            { hosts.RemoteDesktopFromPhone(t) }
func TestPhoneReachesTinydroidOnLinux(t *testing.T)      { hosts.PhoneReachesTinydroidOnLinux(t) }
func TestPhoneOpensSimulatorsFromSettings(t *testing.T)  { hosts.PhoneOpensSimulatorsFromSettings(t) }
func TestPhoneRemoteDesktopPermissionNoticeAndDedup(t *testing.T) {
	hosts.PhoneRemoteDesktopPermissionNoticeAndDedup(t)
}
func TestRemoteDesktopFitsAWindow(t *testing.T)      { hosts.RemoteDesktopFitsAWindow(t) }
func TestKajiPhoneSaveFile(t *testing.T)             { hosts.PhoneSaveFile(t) }
func TestKajiHostGroupsPhone(t *testing.T)           { hosts.HostGroupsPhone(t) }
func TestKajiLinkedHostsPhone(t *testing.T)          { hosts.LinkedHostsPhone(t) }
func TestKajiLinkedHostNewSessionPhone(t *testing.T) { hosts.LinkedHostNewSessionPhone(t) }

func TestKajiMobileAllScreensVisualAcceptance(t *testing.T) {
	phone.MobileAllScreensVisualAcceptance(t)
}
func TestKajiMobileContactOrganize(t *testing.T)          { phone.MobileContactOrganizeAcceptance(t) }
func TestKajiMobileContactFinds(t *testing.T)             { phone.MobileContactFinds(t) }
func TestKajiShareInVisualAcceptance(t *testing.T)        { phone.ShareInVisualAcceptance(t) }
func TestKajiOutboxSendsInOrderOnReconnect(t *testing.T)  { phone.OutboxSendsInOrderOnReconnect(t) }
func TestKajiShareSheetWaitsForSwitchedHost(t *testing.T) { phone.ShareSheetWaitsForSwitchedHost(t) }
func TestKajiCompactMobileLayout(t *testing.T)            { phone.CompactMobileLayout(t) }
func TestKajiMobileShell(t *testing.T)                    { phone.MobileShell(t) }
func TestKajiMobileNewTask(t *testing.T)                  { phone.MobileNewTask(t) }
func TestKajiMobileSpaces(t *testing.T)                   { phone.MobileSpaces(t) }
func TestKajiMobileSpacesViews(t *testing.T)              { phone.MobileSpacesViews(t) }
func TestKajiMobileSettingsPages(t *testing.T)            { phone.MobileSettingsPages(t) }
func TestKajiMobileLiveActivitySettings(t *testing.T)     { phone.MobileLiveActivitySettings(t) }
func TestKajiMobilePairingAnswers(t *testing.T)           { phone.MobilePairingAnswers(t) }
func TestKajiMobileHostsTab(t *testing.T)                 { phone.MobileHostsTab(t) }
func TestKajiMobileAppIconMenu(t *testing.T)              { phone.MobileAppIconMenu(t) }
func TestKajiMobileSpokenTask(t *testing.T)               { phone.MobileSpokenTask(t) }
func TestKajiMobileTwoColumns(t *testing.T)               { phone.MobileTwoColumns(t) }
func TestKajiMobileGoalCheck(t *testing.T)                { phone.MobileGoalCheck(t) }
func TestKajiMobileChangesMessages(t *testing.T)          { phone.MobileChangesMessages(t) }
func TestKajiMobileHostSwitch(t *testing.T)               { phone.MobileHostSwitch(t) }
func TestKajiMobileFleetFromHeader(t *testing.T)          { phone.MobileFleetFromHeader(t) }
func TestKajiMobileOfflineConversation(t *testing.T)      { phone.MobileOfflineConversation(t) }

func TestKajiHomeRecovery(t *testing.T) { navigation.HomeRecovery(t) }
func TestKajiHomeCompact(t *testing.T)  { navigation.HomeCompact(t) }
func TestKajiBackGestureKeepsSessionRunningOnPhone(t *testing.T) {
	navigation.BackGestureKeepsSessionRunningOnPhone(t)
}
func TestKajiMobileWaitingSessions(t *testing.T) { phone.MobileWaitingSessions(t) }
func TestKajiMobileSessionActivity(t *testing.T) { phone.MobileSessionActivity(t) }

func TestKajiReadableColors(t *testing.T)             { settings.ReadableColors(t) }
func TestKajiFirstRunOnPhone(t *testing.T)            { settings.FirstRunOnPhone(t) }
func TestKajiKeymapMigrationNotOnPhones(t *testing.T) { settings.KeymapMigrationNotOnPhones(t) }
func TestKajiWhatsNew(t *testing.T)                   { settings.WhatsNew(t) }
func TestKajiCloudflarePhone(t *testing.T)            { settings.CloudflarePhone(t) }
func TestKajiSettingsPhoneGroups(t *testing.T)        { settings.SettingsPhoneGroups(t) }
func TestKajiInterfaceSizePhone(t *testing.T)         { settings.InterfaceSizePhone(t) }
func TestKajiUsageHistoryPhone(t *testing.T)          { settings.UsageHistoryPhone(t) }
func TestKajiUsageCostNotKnownPhone(t *testing.T)     { settings.UsageCostNotKnownPhone(t) }
func TestKajiUsageKeptAfterFailedReadingPhone(t *testing.T) {
	settings.UsageKeptAfterFailedReadingPhone(t)
}

func TestKajiPhoneOfficeDocument(t *testing.T)     { workspaces.PhoneOfficeDocument(t) }
func TestKajiPhoneTableFile(t *testing.T)          { workspaces.PhoneTableFile(t) }
func TestKajiMediaFilesPhone(t *testing.T)         { workspaces.MediaFilesPhone(t) }
func TestKajiPDFPhone(t *testing.T)                { workspaces.PDFPhone(t) }
func TestKajiPhoneFilesAreReadOnly(t *testing.T)   { workspaces.PhoneFilesAreReadOnly(t) }
func TestKajiPhoneFilesMergedFolders(t *testing.T) { workspaces.PhoneFilesMergedFolders(t) }
func TestKajiDocumentOutlinePhone(t *testing.T)    { workspaces.DocumentOutlinePhone(t) }

func TestKajiPhoneSwarm(t *testing.T) { sessions.PhoneSwarm(t) }

func TestKajiTurnEnds(t *testing.T) { chat.TurnEnds(t) }

func TestKajiComposerSlidesOpen(t *testing.T) { phone.ComposerSlidesOpen(t) }

func TestKajiAgentPriceOnPhone(t *testing.T) { settings.KajiAgentPriceOnPhone(t) }
func TestPhoneTeamShowsEachProjectsOwnIcon(t *testing.T) {
	settings.PhoneTeamShowsEachProjectsOwnIcon(t)
}

func TestKajiDisplaySleepPhone(t *testing.T) { navigation.DisplaySleepPhone(t) }
func TestKajiMobileControlRoom(t *testing.T) { phone.MobileControlRoom(t) }
func TestKajiStudioMobile(t *testing.T)      { phone.StudioMobile(t) }
func TestKajiMobileWork(t *testing.T)        { phone.MobileWork(t) }
func TestKajiApprovedActions(t *testing.T)   { phone.ApprovedActions(t) }
func TestKajiMobileDemo(t *testing.T)        { phone.MobileDemo(t) }
func TestKajiMobileComesBack(t *testing.T)   { phone.MobileComesBack(t) }
func TestKajiMobileNotify(t *testing.T)      { phone.MobileNotificationsPage(t) }
func TestKajiMobileTaskBoard(t *testing.T)   { phone.MobileTaskBoard(t) }
func TestKajiMobileHistory(t *testing.T)     { phone.MobileWorkspaceHistory(t) }
func TestKajiMobileSessions(t *testing.T)    { phone.MobileSessions(t) }
func TestKajiMobileSessionNavigationNoReconnect(t *testing.T) {
	phone.MobileSessionNavigationNoReconnect(t)
}
func TestKajiCampusPairing(t *testing.T)   { phone.CampusPairing(t) }
func TestKajiMobilePairAgain(t *testing.T) { phone.MobilePairAgain(t) }
func TestKajiCampusLandscape(t *testing.T) { navigation.CampusLandscape(t) }
func TestKajiStarterTeam(t *testing.T)     { automation.StarterTeam(t, true) }
