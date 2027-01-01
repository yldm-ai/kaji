//go:build !js

package git

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

const acceptanceRule = "acceptance:\n  evidence: true\n  reviewLimit: 20\n"

func prJSON(body, head string) string {
	return fmt.Sprintf(`{"number":7,"title":"Boost","body":%s,"state":"OPEN","url":"https://github.com/acme/rocket/pull/7","headRefName":"feature/boost","baseRefName":"main","headRefOid":%q}`, strconv.Quote(body), head)
}

func acceptedBody(head string) string {
	return "## Acceptance\n\n- Commit: " + head + "\n- Device: a Linux host\n- Steps: started it\n- Result: PASS\n- Evidence: https://example.com/log\n"
}

// In a project that asks for evidence nothing merges without it, whichever way it is asked for.
func TestMergeNeedsAcceptanceEvidence(t *testing.T) {
	repo, head := newForgeRepo(t, "https://github.com/acme/rocket.git", "feature/boost")
	data := t.TempDir()
	log, pr := filepath.Join(data, "log"), filepath.Join(data, "pr.json")
	fakeGHScript(t, `case "$1 $2" in
"pr view") cat '`+pr+`' ;;
"pr merge") echo "$*" >> '`+log+`' ;;
esac
`)
	merge := func(body, rule, expected string) (bool, string, error) {
		t.Helper()
		for file, text := range map[string]string{filepath.Join(repo, "kaji.yaml"): rule, pr: prJSON(body, head), log: ""} {
			if err := os.WriteFile(file, []byte(text), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		err := NewService().MergeChangeRequest(t.Context(), repo, 7, "", expected)
		calls, rerr := os.ReadFile(log)
		if rerr != nil {
			t.Fatal(rerr)
		}
		return len(calls) > 0, string(calls), err
	}
	for _, expected := range []string{"", head} {
		if merged, _, err := merge("It works.", acceptanceRule, expected); err == nil || merged || !strings.Contains(err.Error(), "acceptance evidence") {
			t.Errorf("without evidence, expecting %q: merged %v, %v", expected, merged, err)
		}
		merged, calls, err := merge(acceptedBody(head), acceptanceRule, expected)
		if err != nil || !merged {
			t.Errorf("with evidence, expecting %q: merged %v, %v", expected, merged, err)
		}
		if !strings.Contains(calls, "--match-head-commit "+head) {
			t.Errorf("another commit than the one that was tried could be merged: %s", calls)
		}
	}
	if merged, _, err := merge(acceptedBody("fedcba9876543210"), acceptanceRule, ""); err == nil || merged {
		t.Errorf("evidence of another commit: merged %v, %v", merged, err)
	}
	if merged, _, err := merge("It works.", "worktree:\n  setup: make\n", ""); err != nil || !merged {
		t.Errorf("a project without the rule: merged %v, %v", merged, err)
	}
}

func TestAutoMergeIsRefusedWhereEvidenceIsNeeded(t *testing.T) {
	repo, _ := newForgeRepo(t, "https://github.com/acme/rocket.git", "feature/boost")
	if err := os.WriteFile(filepath.Join(repo, "kaji.yaml"), []byte(acceptanceRule), 0o644); err != nil {
		t.Fatal(err)
	}
	fake := installFakeForgeCLI(t, map[string]string{"gh pr merge": ""}, nil)
	if err := NewService().SetChangeRequestAutoMerge(t.Context(), repo, 7, "", true); err == nil || fake.called("gh pr merge") {
		t.Errorf("auto-merge was turned on: %v", err)
	}
	if err := NewService().SetPRAutoMerge(t.Context(), repo, 7, true, "squash"); err == nil || !strings.Contains(err.Error(), "acceptance.evidence") {
		t.Errorf("auto-merge of the workspace was turned on: %v", err)
	}
	if err := NewService().SetChangeRequestAutoMerge(t.Context(), repo, 7, "", false); err != nil {
		t.Errorf("it cannot be turned off: %v", err)
	}
}

// The rule of the default branch holds for a branch that has taken it out.
func TestABranchCannotLiftTheAcceptanceRule(t *testing.T) {
	repo, _ := newForgeRepo(t, "https://github.com/acme/rocket.git", "feature/boost")
	git := func(args ...string) {
		t.Helper()
		if _, err := runGit(t.Context(), repo, args...); err != nil {
			t.Fatal(err)
		}
	}
	file := filepath.Join(repo, "kaji.yaml")
	if err := os.WriteFile(file, []byte(acceptanceRule), 0o644); err != nil {
		t.Fatal(err)
	}
	git("add", ".")
	git("commit", "-m", "rule")
	git("update-ref", "refs/remotes/origin/main", "HEAD")
	git("rm", "-q", "kaji.yaml")
	git("commit", "-m", "no rule")
	p, err := NewService().AcceptancePolicy(t.Context(), repo)
	if err != nil || !p.Evidence || p.ReviewLimit != 20 {
		t.Errorf("policy %+v, %v", p, err)
	}
	if p, err := NewService().AcceptancePolicy(t.Context(), t.TempDir()); err != nil || p.Evidence {
		t.Errorf("outside a repository: %+v, %v", p, err)
	}
}
