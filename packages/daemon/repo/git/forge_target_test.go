//go:build !js && !windows

package git

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// fakeGHScript puts a gh in front of the path that runs script.
func fakeGHScript(t *testing.T, script string) {
	t.Helper()
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte("#!/bin/sh\n"+script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// kaji git pr-merge without a number merges the request of the current branch, on every forge.
func TestMergeWithoutANumberTakesTheCurrentBranch(t *testing.T) {
	repo, head := newForgeRepo(t, "https://gitlab.com/acme/rocket.git", "feature/boost")
	mr := strings.Replace(gitlabMRJSON, "%s", head, 1)
	fake := installFakeForgeCLI(t, map[string]string{
		"glab mr list --all --source-branch feature/boost": "[" + mr + "]",
		"glab mr view 7 -F json":                           mr,
		"glab api":                                         "[]",
		"glab mr merge":                                    "",
	}, nil)
	if err := NewService().MergeChangeRequest(t.Context(), repo, 0, "", ""); err != nil {
		t.Fatal(err)
	}
	if !fake.called("glab mr merge 7 ") {
		t.Errorf("merge request 7 was not merged: %q", fake.calls)
	}
}

func TestSearchFindsAnOldItemByItsNumber(t *testing.T) {
	repo, _ := newForgeRepo(t, "https://gitlab.com/acme/rocket.git", "main2")
	fake := installFakeForgeCLI(t, map[string]string{
		"glab issue list":             `[{"iid":900,"title":"Paint job","web_url":"https://gitlab.com/acme/rocket/-/issues/900","state":"opened","updated_at":"2026-11-03T00:00:00Z"}]`,
		"glab mr list":                `[]`,
		"glab api":                    `[]`,
		"glab issue view 412 -F json": `{"iid":412,"title":"Engine overheats","web_url":"https://gitlab.com/acme/rocket/-/issues/412","state":"opened"}`,
		"glab mr view 412 -F json":    `{"iid":412,"title":"Merged long ago","web_url":"https://gitlab.com/acme/rocket/-/merge_requests/412","state":"merged"}`,
	}, nil)
	items, err := NewService().SearchForgeItems(t.Context(), protocol.ForgeSearchRequest{Cwd: repo, Query: "#412"})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].Kind != protocol.ForgeItemIssue || items[0].Number != 412 {
		t.Errorf("#412 finds %+v", items)
	}
	if items, err = NewService().SearchForgeItems(t.Context(), protocol.ForgeSearchRequest{Cwd: repo, Query: "900", Kinds: []string{protocol.ForgeItemIssue}}); err != nil || len(items) != 1 || items[0].Number != 900 {
		t.Errorf("900 finds %+v, %v", items, err)
	}
	if fake.called("glab issue view 900") {
		t.Error("an issue of the list was read once more")
	}
}

func TestIssuesAreReadBesideAWarning(t *testing.T) {
	fakeGHScript(t, `echo 'warning: the token expires soon' >&2
echo '[{"number":3,"title":"Leak","state":"OPEN"}]'
`)
	issues, err := NewService().ListGitHubIssues(t.Context(), t.TempDir(), "", 5)
	if err != nil || len(issues) != 1 || issues[0].Number != 3 {
		t.Errorf("issues are %+v, %v", issues, err)
	}
	fakeGHScript(t, "echo 'no such repository' >&2\nexit 1\n")
	if _, err := NewService().ListGitHubIssues(t.Context(), t.TempDir(), "", 5); err == nil || !strings.Contains(err.Error(), "no such repository") {
		t.Errorf("the refusal reads %v", err)
	}
}

// gh takes an argument with a space in it for one phrase.
func TestRepositorySearchPassesEveryWord(t *testing.T) {
	said := filepath.Join(t.TempDir(), "args")
	fakeGHScript(t, `for a in "$@"; do echo "$a"; done > '`+said+`'
echo '[]'
`)
	for query, want := range map[string]string{
		"terminal  emulator": "--\nterminal\nemulator\n",
		"cli -topic:linux":   "--\ncli\n-topic:linux\n",
		"-topic:linux":       "--\n-topic:linux\n",
		`"vim plugin"`:       "--\n\"vim plugin\"\n",
	} {
		if _, err := NewService().SearchGitHubRepos(t.Context(), query, 5); err != nil {
			t.Fatal(err)
		}
		if got, err := os.ReadFile(said); err != nil || !strings.HasSuffix(string(got), want) {
			t.Errorf("%s is searched with %q, %v", query, got, err)
		}
	}
}

func TestLongAnswerOfAForge(t *testing.T) {
	fakeGHScript(t, `echo "a notice" >&2; i=0; while [ $i -lt 300 ]; do echo '[{"number":1}]'; i=$((i+1)); done`)
	setLimit(t, &maxForgeAnswer, 2000)
	r := newRemoteRepo(t)
	_, prs := r.svc.ListGitHubPRs(r.ctx, r.dir, "open", 0)
	_, issues := r.svc.ListGitHubIssues(r.ctx, r.dir, "open", 10)
	_, cli := runForgeCLI(r.ctx, r.dir, "gh", "api", "x")
	_, gh := runGH(r.ctx, r.dir, "api", "x")
	_, timed := runGHTimeout(r.ctx, r.dir, 10*time.Second, "api", "x")
	for name, err := range map[string]error{"pull requests": prs, "issues": issues, "a forge's command": cli, "gh": gh, "gh with a time limit": timed} {
		if err == nil || !strings.Contains(err.Error(), "the answer is too long: more than 2.0 KB") {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// A search on GitHub looks through as many pull requests as it looks through elsewhere, and a list has 30 of them.
func TestASearchLooksThroughMorePullRequestsThanAListHas(t *testing.T) {
	repo, _ := newForgeRepo(t, "https://github.com/acme/rocket.git", "feature/boost")
	fakeGHScript(t, `case "$*" in
"pr list"*"--limit 50 "*) echo '[{"number":2,"title":"New engine","state":"OPEN"},{"number":1,"title":"Old engine","state":"OPEN"}]' ;;
"pr list"*"--limit 30 "*) echo '[{"number":2,"title":"New engine","state":"OPEN"}]' ;;
*) exit 1 ;;
esac
`)
	items, err := NewService().SearchForgeItems(t.Context(), protocol.ForgeSearchRequest{Cwd: repo, Query: "engine", Kinds: []string{protocol.ForgeItemChangeRequest}})
	if err != nil || len(items) != 2 {
		t.Errorf("the search finds %+v, %v", items, err)
	}
	if prs, err := NewService().ListPRs(t.Context(), repo, "open", 0); err != nil || len(prs) != 1 {
		t.Errorf("the list has %+v, %v", prs, err)
	}
}
