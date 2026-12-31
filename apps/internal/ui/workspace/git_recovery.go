package workspace

import (
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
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

// GitRecoveryDetails is what is known about a recoverable git failure: what git printed, the files in conflict, or how an operation that only waits is finished by hand.
func GitRecoveryDetails(cx *core.Scope, f *state.GitFailure) string {
	switch {
	case f.Output != "":
		return strings.TrimSpace(f.Output)
	case len(f.ConflictFiles) > 0:
		return strings.Join(f.ConflictFiles, "\n")
	case f.Paused && f.Operation != "":
		return locales.GitRecoveryWaitsDetails(cx, "git "+string(f.Operation)+" --continue", "git "+string(f.Operation)+" --abort")
	}
	return ""
}
