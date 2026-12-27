//go:build !js

package git

import (
	"os"
	"testing"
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
	t.Setenv("PATH", path)
	if st := r.svc.LocalStatus(r.ctx, r.dir, ""); !st.IsGitRepo || !st.Dirty || st.GitMissing {
		t.Fatalf("with git again: %+v", st)
	}
}
