//go:build !js && !ios && !android

package main

import (
	"os"
	"testing"

	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/gitops"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/hosts"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/navigation"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/settings"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/workbench"
)

// A scenario starts this program again for the video sessions of a remote desktop.
func init() {
	if hosts.VideoWorker() {
		os.Exit(0)
	}
}

func TestDesktopPet(t *testing.T)      { settings.DesktopPet(t) }
func TestDesktopPetMoves(t *testing.T) { settings.DesktopPetMoves(t) }
func TestDesktopPetRests(t *testing.T) { settings.DesktopPetRests(t) }
func TestDesktopPetLooks(t *testing.T) { settings.DesktopPetLooks(t) }
func TestDesktopPetOpensRemoteSession(t *testing.T) {
	navigation.DesktopPetOpensRemoteSession(t)
}

func TestKajiServiceDaemonFound(t *testing.T) { hosts.ServiceDaemonFound(t) }

func TestKajiLogsWithoutADaemon(t *testing.T) { hosts.LogsWithoutADaemon(t) }

func TestKajiDaemonHomeSwitch(t *testing.T) { hosts.DaemonHomeSwitch(t) }

func TestKajiDaemonComesUpLater(t *testing.T) { hosts.DaemonComesUpLater(t) }

func TestSSHHostUpgradeVisualAcceptance(t *testing.T) { hosts.SSHHostUpgradeVisualAcceptance(t) }

func TestKajiRepositoryViewVisualAcceptance(t *testing.T) { gitops.RepositoryViewVisualAcceptance(t) }

func TestKajiRepositoryViewHoldsBackBesideSession(t *testing.T) {
	gitops.RepositoryViewHoldsBackBesideSession(t)
}

func TestKajiRepositoryViewKeepsUpWithEdits(t *testing.T) { gitops.RepositoryViewKeepsUpWithEdits(t) }

func TestKajiRepositoryViewAsksBeforeWritingBesideSession(t *testing.T) {
	gitops.RepositoryViewAsksBeforeWritingBesideSession(t)
}

func TestKajiRepositoryViewFinishesWriteAfterItsTabCloses(t *testing.T) {
	gitops.RepositoryViewFinishesWriteAfterItsTabCloses(t)
}

func TestKajiRepositoryViewFinishesWriteAfterReconnect(t *testing.T) {
	gitops.RepositoryViewFinishesWriteAfterReconnect(t)
}

func TestKajiDesktopSplitComposer(t *testing.T)  { workbench.SplitComposer(t) }
func TestKajiDesktopWorkbench(t *testing.T)      { workbench.Workbench(t) }
func TestKajiDesktopHasNoWorld(t *testing.T)     { workbench.HasNoWorld(t) }
func TestKajiDesktopNarrowWindow(t *testing.T)   { workbench.NarrowWindow(t) }
func TestKajiDesktopLeavesTerminal(t *testing.T) { workbench.LeavesTerminal(t) }
func TestKajiDesktopTerminalsStay(t *testing.T)  { workbench.TerminalsStay(t) }
func TestKajiDesktopReviewKeys(t *testing.T)     { workbench.ReviewKeepsItsKeys(t) }
func TestKajiDesktopLight(t *testing.T)          { workbench.Light(t) }
func TestKajiDesktopPullRequests(t *testing.T)   { workbench.PullRequests(t) }
func TestKajiDesktopOverview(t *testing.T)       { workbench.Overview(t) }
func TestKajiDesktopPullsNarrow(t *testing.T)    { workbench.PullRequestsNarrow(t) }
func TestKajiChatBesideTools(t *testing.T)       { workbench.ChatBesideTools(t) }

func TestKajiDesktopStartProfile(t *testing.T) { workbench.StartProfile(t) }

func TestRemoteDesktopSharedProcess(t *testing.T) { hosts.RemoteDesktopSharedProcess(t) }
