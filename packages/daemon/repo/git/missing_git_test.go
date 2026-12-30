//go:build !js

package git

import (
	"os"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/internal/gitbin"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A repository that is known already is not one without changes when git was removed since.
func TestStatusSaysThatGitWasRemoved(t *testing.T) {
	r := newTestRepo(t)
	r.write("app.txt", "changed\n")
	if st := r.svc.LocalStatus(r.ctx, r.dir, ""); !st.IsGitRepo || !st.Dirty || st.GitMissing {
		t.Fatalf("with git: %+v", st)
	}
	path := os.Getenv("PATH")
	t.Setenv("PATH", t.TempDir())
	if st := r.svc.LocalStatus(r.ctx, r.dir, ""); st.IsGitRepo || !st.GitMissing {
		t.Fatalf("without git: %+v", st)
	}
	if res, err := r.svc.FetchUpstream(r.ctx, r.dir); err != nil || res.Skipped != protocol.FetchSkippedNotGitRepo {
		t.Errorf("fetch without git: %+v, %v", res, err)
	}
	if commits, err := r.svc.Commits(r.ctx, protocol.CheckoutCommitsRequest{Cwd: r.dir}); err != nil || len(commits) > 0 {
		t.Errorf("commits without git: %+v, %v", commits, err)
	}
	if res, err := r.svc.DiffWithOptions(r.ctx, r.dir, DiffOptions{}); err != nil || res.Problem != gitbin.ErrMissing.Error() {
		t.Errorf("diff without git: %+v, %v", res, err)
	}
	t.Setenv("PATH", path)
	if st := r.svc.LocalStatus(r.ctx, r.dir, ""); !st.IsGitRepo || !st.Dirty || st.GitMissing {
		t.Fatalf("with git again: %+v", st)
	}
}
