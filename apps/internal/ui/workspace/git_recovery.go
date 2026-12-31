package workspace

import (
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/motion"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// GitRecoveryTitle names a recoverable git failure.
func GitRecoveryTitle(cx *core.Scope, f *state.GitFailure) string {
	switch {
	case f.Kind == state.GitRecoveryCommit:
		return locales.GitRecoveryCommitHook(cx)
	case f.Kind == state.GitRecoveryPush:
		return locales.GitRecoveryPushRejected(cx)
	case !f.Paused:
		return locales.GitRecoveryMergeAborted(cx, f.BaseBranch)
	}
	if len(f.ConflictFiles) == 0 {
		switch f.Operation {
		case protocol.GitOperationMerge:
			return locales.GitRecoveryMergeWaits(cx)
		case protocol.GitOperationRebase:
			return locales.GitRecoveryRebaseWaits(cx)
		case protocol.GitOperationCherryPick:
			return locales.GitRecoveryCherryPickWaits(cx)
		}
	}
	switch f.Operation {
	case protocol.GitOperationMerge:
		return locales.GitRecoveryMergeStopped(cx)
	case protocol.GitOperationRebase:
		return locales.GitRecoveryRebaseStopped(cx)
	case protocol.GitOperationCherryPick:
		return locales.GitRecoveryCherryPickStopped(cx)
	}
	return locales.GitRecoveryConflicts(cx)
}

// GitRecoveryDetails is what is known about a recoverable git failure: what git printed, the files in conflict, or how an operation that only waits is finished by hand where there are no buttons for it.
func GitRecoveryDetails(cx *core.Scope, f *state.GitFailure) string {
	switch {
	case f.Output != "":
		return strings.TrimSpace(f.Output)
	case len(f.ConflictFiles) > 0:
		return strings.Join(f.ConflictFiles, "\n")
	case f.Paused && f.Operation != "" && !f.Operable:
		return locales.GitRecoveryWaitsDetails(cx, "git "+string(f.Operation)+" --continue", "git "+string(f.Operation)+" --abort")
	}
	return ""
}

// GitAbortDialog asks before the operation in asking is given up, and closes with asking set to nil.
func GitAbortDialog(cx *core.Scope, app *state.AppState, asking *core.Signal[*state.GitFailure]) core.Node {
	return motion.AlertDialog{
		TestID: "git-recovery-abort-confirm",
		Open:   func() bool { return asking.Get() != nil },
		TitleFunc: func() string {
			if f := asking.Get(); f != nil {
				switch f.Operation {
				case protocol.GitOperationRebase:
					return locales.GitAbortRebaseAsk(cx)
				case protocol.GitOperationCherryPick:
					return locales.GitAbortCherryPickAsk(cx)
				}
			}
			return locales.GitAbortMergeAsk(cx)
		},
		DescriptionFunc: func() string { return locales.GitAbortLoses(cx) },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				asking.Set(nil)
			}
		},
		Actions: []ui.AlertAction{
			{TextFunc: func() string { return locales.ActionCancel(cx) }, Role: core.AlertCancel, Variant: ui.ButtonGhost, OnPress: func() { asking.Set(nil) }},
			{TestID: "git-recovery-abort-run", TextFunc: func() string { return locales.GitOperationAbort(cx) }, Role: core.AlertDestructive, Variant: ui.ButtonDanger, OnPress: func() {
				f := asking.GetUntracked()
				asking.Set(nil)
				if f != nil {
					app.GitRecovery.Operate(*f, protocol.CheckoutOperationAbort)
				}
			}},
		},
	}
}
