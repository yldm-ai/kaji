//go:build !js && !ios && !android

package workspace

import (
	"testing"

	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fieldcheck"
)

// The repository view reads Git again when one of the other fields changes. It does not show these.
func TestSameCheckoutLooksAtWhatTheRepositoryShows(t *testing.T) {
	fieldcheck.EveryField(t, sameCheckout, "Cwd", "Dir", "IsGitRepo", "GitMissing", "HasOrigin", "Dirty", "BaseBranch", "Unmerged", "ChangedFiles", "PullRequest", "Forge", "UpdatedAt")
}
