//go:build !js && !windows

package git

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestPullRequestsSayWhatTheReviewsDecided reads the merge state, the reviews and the size of pull requests, in the list and one by one.
func TestPullRequestsSayWhatTheReviewsDecided(t *testing.T) {
	const head = `"title":"T","state":"OPEN","url":"https://github.com/acme/w/pull/7","headRefName":"feat","headRefOid":"abc123","baseRefName":"main","updatedAt":"2026-11-02T10:00:00Z","additions":64,"deletions":18,"changedFiles":3,`
	member := func(state string) string { return `{"state":"` + state + `","authorAssociation":"MEMBER"}` }
	for name, c := range map[string]struct {
		json, decision, status string
		mergeable              bool
	}{
		"GitHub decided":             {`"mergeable":"MERGEABLE","mergeStateStatus":"CLEAN","reviewDecision":"APPROVED","latestReviews":[]`, "approved", "CLEAN", true},
		"a review is missing":        {`"mergeable":"MERGEABLE","mergeStateStatus":"BLOCKED","reviewDecision":"REVIEW_REQUIRED","latestReviews":[]`, "review_required", "BLOCKED", true},
		"no review is required":      {`"mergeable":"CONFLICTING","mergeStateStatus":"DIRTY","reviewDecision":"","latestReviews":[]`, "", "DIRTY", false},
		"a member approved":          {`"mergeable":"MERGEABLE","mergeStateStatus":"CLEAN","reviewDecision":"","latestReviews":[` + member("COMMENTED") + `,` + member("APPROVED") + `]`, "approved", "CLEAN", true},
		"one of two asks for change": {`"mergeable":"MERGEABLE","mergeStateStatus":"CLEAN","reviewDecision":"","latestReviews":[` + member("CHANGES_REQUESTED") + `,` + member("APPROVED") + `]`, "changes_requested", "CLEAN", true},
		"a stranger approved":        {`"mergeable":"MERGEABLE","mergeStateStatus":"CLEAN","reviewDecision":"","latestReviews":[{"state":"APPROVED","authorAssociation":"NONE"}]`, "", "CLEAN", true},
	} {
		t.Run(name, func(t *testing.T) {
			r := newTestRepo(t)
			bin, pr := t.TempDir(), `{"number":7,`+head+c.json+`}`
			script := "#!/bin/sh\ncase \"$1 $2\" in\n\"pr list\") echo '[" + pr + "]' ;;\n*) echo '" + pr + "' ;;\nesac\n"
			if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(script), 0o755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			list, err := r.svc.ListGitHubPRs(r.ctx, r.dir, "open", 0)
			if err != nil || len(list) != 1 {
				t.Fatalf("list = %+v, %v", list, err)
			}
			one, err := r.svc.PRChecks(r.ctx, r.dir, 7)
			if err != nil {
				t.Fatal(err)
			}
			for what, got := range map[string]protocol.PullRequestInfo{"list": list[0], "one": *one} {
				if got.ReviewDecision != c.decision || got.MergeStateStatus != c.status || got.Mergeable == nil || *got.Mergeable != c.mergeable {
					t.Errorf("%s: decision %q, status %q, mergeable %v", what, got.ReviewDecision, got.MergeStateStatus, got.Mergeable)
				}
				if got.Additions != 64 || got.Deletions != 18 || got.ChangedFiles != 3 || got.HeadSHA != "abc123" || !got.UpdatedAt.Equal(time.Date(2026, 11, 2, 10, 0, 0, 0, time.UTC)) {
					t.Errorf("%s: %+v", what, got)
				}
			}
		})
	}
}
