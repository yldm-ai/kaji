package workspace

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// A file without a line to show says why, instead of an empty box or a row of unchanged lines.
func TestFilesWithoutLinesSayWhy(t *testing.T) {
	const mode = "diff --git a/run.sh b/run.sh\nold mode 100644\nnew mode 100755\n"
	for _, c := range []struct {
		name     string
		file     protocol.CheckoutDiffFile
		withheld bool
		mode     string
	}{
		{"empty new file", protocol.CheckoutDiffFile{Status: "untracked"}, true, ""},
		{"empty staged file", protocol.CheckoutDiffFile{Status: "added", Patch: "diff --git a/a b/a\nnew file mode 100644\nindex 0000000..e69de29\n"}, true, ""},
		{"empty file deleted", protocol.CheckoutDiffFile{Status: "deleted"}, true, ""},
		{"mode only", protocol.CheckoutDiffFile{Status: "modified", OldContent: "echo\n", NewContent: "echo\n", Patch: mode}, true, "100644 → 100755"},
		{"mode and text", protocol.CheckoutDiffFile{Status: "modified", Additions: 1, OldContent: "echo\n", NewContent: "echo\nls\n", Patch: mode + "@@ -1 +1,2 @@\n echo\n+ls\n"}, false, ""},
		{"new file", protocol.CheckoutDiffFile{Status: "added", Additions: 1, NewContent: "a\n"}, false, ""},
		{"renamed only", protocol.CheckoutDiffFile{Status: "renamed", OldPath: "a", Path: "b", OldContent: "a\n", NewContent: "a\n"}, false, ""},
	} {
		if got := DiffWithheld(c.file); got != c.withheld {
			t.Errorf("%s: withheld %v, want %v", c.name, got, c.withheld)
		}
		if got := diffModeChange(c.file); got != c.mode {
			t.Errorf("%s: mode change %q, want %q", c.name, got, c.mode)
		}
	}
}
