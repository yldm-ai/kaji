//go:build !js

package gitcmd

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestNotARepoSaysWhenGitIsMissing(t *testing.T) {
	for want, st := range map[string]protocol.CheckoutStatus{
		"/work/shop is not a git repository":            {},
		"git is not installed on the daemon's computer": {GitMissing: true},
	} {
		if got := notARepo(st, "/work/shop").Error(); got != want {
			t.Errorf("%+v: %q, want %q", st, got, want)
		}
	}
}
