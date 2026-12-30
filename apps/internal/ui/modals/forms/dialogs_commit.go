package forms

import (
	"strconv"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// CommitForm is what the commit dialog and its phone sheet share.
type CommitForm struct {
	Files               *core.Signal[[]protocol.CheckoutDiffFile]
	Message             *core.Signal[string]
	Loading, Generating *core.Signal[bool]
	// included reports whether a file goes into the commit, include decides it, and chosen counts the ones that do.
	Included         func(path string) bool
	Include          func(path string, on bool)
	Chosen           func() int
	Generate, Commit func()
	// Pushes reports that Commit pushes the commit too.
	Pushes func() bool
}

// CommitLabel is what the button that commits says.
func CommitLabel(cx *core.Scope, pushes bool) string {
	if pushes {
		return locales.ShipCommitPush(cx)
	}
	return locales.DiffCommit(cx)
}

// CommitFileStat is a file's line counts, "+12 −3".
func CommitFileStat(f protocol.CheckoutDiffFile) string {
	if f.Binary {
		return "bin"
	}
	return "+" + strconv.Itoa(f.Additions) + " −" + strconv.Itoa(f.Deletions)
}
