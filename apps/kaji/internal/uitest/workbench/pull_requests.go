//go:build !js

package workbench

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// fakeGH answers the gh calls of the daemon out of the files beside it: one list for each repository, by the name of the folder it runs in. It logs what would change something on GitHub, and takes a merged pull request off the list.
const fakeGH = `#!/bin/sh
data=$(dirname "$0")
repo=$(basename "$PWD")
case "$1 $2" in
  "pr list") cat "$data/$repo.json" ;;
  "pr view") cat "$data/pr-$3.json" ;;
  "repo view") echo '{"owner":{"login":"acme"},"name":"'"$repo"'"}' ;;
  "pr merge") echo "$*" >> "$data/log"; cp "$data/$repo-merged.json" "$data/$repo.json" ;;
  "api graphql")
    case "$*" in
      *"--input"*)
        body=$(cat)
        case "$body" in
          *mutation*) echo "review $body" >> "$data/log"; echo '{"data":{}}' ;;
          *) echo '{"data":{"repository":{"pullRequest":{"id":"PR_1"}}}}' ;;
        esac ;;
      *number=8625*) cat "$data/timeline.json" ;;
      *) echo '{"data":{"repository":{"pullRequest":{"number":1}}}}' ;;
    esac ;;
  *) echo "unexpected gh call: $*" >&2; exit 1 ;;
esac
`

const readyHead = "a3f1c2d4e5b6978812345678901234567890abcd"

// useGitHub puts fakeGH on PATH with the pull requests of two repositories, and returns its folder and theirs.
func useGitHub(t *testing.T) (data string, repos []string) {
	t.Helper()
	data = t.TempDir()
	write := func(name string, v any) {
		t.Helper()
		b, ok := v.(string)
		if !ok {
			out, err := json.Marshal(v)
			if err != nil {
				t.Fatal(err)
			}
			b = string(out)
		}
		if err := os.WriteFile(filepath.Join(data, name), []byte(b), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	type fields map[string]any
	pr := func(repo string, number int, title, branch, head string, age time.Duration, more fields) fields {
		out := fields{"number": number, "title": title, "state": "OPEN", "url": "https://github.com/acme/" + repo + "/pull/" + strconv.Itoa(number), "headRefName": branch, "headRefOid": head, "baseRefName": "main",
			"author": fields{"login": "ada"}, "updatedAt": time.Now().Add(-age).UTC().Format(time.RFC3339), "mergeable": "MERGEABLE", "mergeStateStatus": "CLEAN", "additions": 64, "deletions": 18, "changedFiles": 3, "body": "Keeps the headless line height tight."}
		for k, v := range more {
			out[k] = v
		}
		write("pr-"+strconv.Itoa(number)+".json", out)
		return out
	}
	checks := []fields{{"__typename": "StatusContext", "context": "preview", "state": "PENDING", "targetUrl": ""}}
	for _, name := range []string{"build", "test (linux)", "test (macos)", "lint"} {
		checks = append(checks, fields{"__typename": "CheckRun", "name": name, "status": "COMPLETED", "conclusion": "SUCCESS", "detailsUrl": "https://github.com/acme/nsh/actions/runs/1"})
	}
	ready := pr("nsh", 8625, "android: Skip predictive-back preview for side and top modal panels", "fix/android-back-preview", readyHead, 25*time.Minute, fields{"reviewDecision": "APPROVED", "statusCheckRollup": checks,
		"body": "Skips the predictive-back vertical preview of Android 14+ for side and top modal panels, and keeps bottom sheets as they are.\n\n" + strings.Repeat("- The preview moved a panel along an axis it does not close on, so the panel jumped back when the gesture ended.\n", 8)})
	clash := pr("nsh", 8631, "android: Let the Android development host take test --attach steps", "android-attach", "b"+readyHead[1:], 40*time.Minute, fields{"reviewDecision": "APPROVED", "mergeable": "CONFLICTING", "mergeStateStatus": "DIRTY"})
	changes := pr("nsh", 8559, "text: Keep headless line height tight when lineHeight < 1.2em", "tight-lines", "c"+readyHead[1:], 55*time.Minute, fields{"reviewDecision": "CHANGES_REQUESTED", "mergeStateStatus": "BLOCKED"})
	old := pr("gpui-kit", 5259, "carousel: Add spring configuration option to CarouselContent", "carousel-spring", "d"+readyHead[1:], 11*24*time.Hour, fields{"reviewDecision": "REVIEW_REQUIRED", "mergeStateStatus": "BLOCKED"})
	// The list of open ones does not have this one.
	pr("nsh", 8100, "terminal: Keep the cursor in place while a pane resizes", "cursor-in-place", "e"+readyHead[1:], 3*24*time.Hour, fields{"state": "MERGED", "mergedAt": time.Now().Add(-3 * 24 * time.Hour).UTC().Format(time.RFC3339), "reviewDecision": "APPROVED"})
	write("nsh.json", []fields{ready, clash, changes})
	write("nsh-merged.json", []fields{clash, changes})
	write("gpui-kit.json", []fields{old})
	review := func(id, state, body string, age time.Duration) fields {
		return fields{"id": id, "state": state, "body": body, "submittedAt": time.Now().Add(-age).UTC().Format(time.RFC3339), "author": fields{"login": "lin"}}
	}
	write("timeline.json", fields{"data": fields{"repository": fields{"pullRequest": fields{"number": 8625, "reviewDecision": "APPROVED", "reviews": fields{"nodes": []fields{
		review("r1", "CHANGES_REQUESTED", "Bottom sheets lose their preview.", 3*time.Hour), review("r2", "CHANGES_REQUESTED", "The test covers one side only.", 2*time.Hour), review("r3", "APPROVED", "Verified on Android 14 and 16, no API change.", 30*time.Minute),
	}}}}}})
	write("gh", fakeGH)
	t.Setenv("PATH", data+string(os.PathListSeparator)+os.Getenv("PATH"))
	root := t.TempDir()
	for _, name := range []string{"nsh", "gpui-kit"} {
		dir := filepath.Join(root, name)
		for _, args := range [][]string{{"init", "-q", dir}, {"-C", dir, "remote", "add", "origin", "https://github.com/acme/" + name + ".git"}} {
			if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
				t.Fatalf("git %v: %v %s", args, err, out)
			}
		}
		repos = append(repos, dir)
	}
	return data, repos
}

// openPulls opens Kaji Desktop on the two repositories of useGitHub, with the overview in its sidebar.
func openPulls(t *testing.T, w, h core.Points, appearance string) (app *nsgotest.App, st *state.AppState, data string) {
	t.Helper()
	data, repos := useGitHub(t)
	app, d, st := start(t, w, h, fixture.EnglishStorage(map[string]string{"kaji.desktop.sidebarTasks": `{"version":0,"value":false}`, "kaji.appearance": `{"version":0,"value":"` + appearance + `"}`}), nsgotest.Clock(core.NewManualClock(time.Now())))
	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	for _, dir := range repos {
		if _, err := cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: dir}); err != nil {
			t.Fatal(err)
		}
	}
	app.WaitUntil(20*time.Second, func() bool { return app.Exists("id:nav-pulls-count") && app.Find("id:nav-pulls-count").Text == "1" })
	return app, st, data
}

// PullRequests goes from the sidebar's overview to the pull requests of two repositories, narrows the list, reads one, and merges it, sends another back and has a third reviewed, each only after what the page asks.
func PullRequests(t *testing.T) {
	app, st, data := openPulls(t, 1440, 900, "light")
	text := func(id string) string { t.Helper(); return app.Find("id:" + id).Text }
	expect := func(id, want string) {
		t.Helper()
		if got := text(id); got != want {
			t.Errorf("%s reads %q, want %q", id, got, want)
		}
	}
	log := func() string { b, _ := os.ReadFile(filepath.Join(data, "log")); return string(b) }
	if app.Exists("id:left-sidebar") || app.Exists("id:workbench-navigation") {
		t.Fatal("the task list or the rail shows beside the overview")
	}
	app.Find("id:overview-machines")
	app.Press("id:nav-pulls")
	app.WaitFor("id:pull-detail-review", 10*time.Second)
	app.WaitFor("text:"+"/3 files/", 5*time.Second)
	app.Settle()
	app.Screenshot("pull-requests/01-list")
	expect("pulls-title", "1 ready to merge")
	expect("pulls-summary", "1 conflict · 1 stale · 4 in total")
	expect("pull-detail-title", "android: Skip predictive-back preview for side and top modal panels")
	expect("pull-detail-verdict", "Approved")
	expect("pull-detail-rounds", "GitHub review · round 3")
	if app.Exists("id:pull-block") {
		t.Errorf("the ready one is held back: %s", text("pull-block"))
	}

	rows := map[string]string{"nsh-8625": "", "nsh-8631": "", "nsh-8559": "", "gpui-kit-5259": ""}
	only := func(what string, ids ...string) {
		t.Helper()
		app.Settle()
		for id := range rows {
			want := false
			for _, i := range ids {
				want = want || i == id
			}
			if app.Exists("id:pull-"+id) != want {
				t.Errorf("%s: %s shows: %t", what, id, !want)
			}
		}
	}
	app.Press("id:pulls-filter-mergeable")
	only("mergeable", "nsh-8625")
	app.Press("id:pulls-filter-conflict")
	only("conflict", "nsh-8631")
	app.Press("id:pulls-filter-stale")
	only("stale", "gpui-kit-5259")
	app.Press("id:pulls-filter-all")
	app.Press("id:pulls-repository-acme/gpui-kit")
	only("one repository", "gpui-kit-5259")
	app.Press("id:pulls-repository-all")
	app.Press("id:pulls-search-toggle")
	app.Type("id:pulls-search", "tight")
	only("a search", "nsh-8559")
	app.Press("id:pulls-search-toggle")
	only("all", "nsh-8625", "nsh-8631", "nsh-8559", "gpui-kit-5259")

	// The search opens one that the list does not have by its number, and knows an address.
	search := func(query string) {
		t.Helper()
		app.Press("id:pulls-search-toggle")
		app.Type("id:pulls-search", query)
		app.Settle()
	}
	search("#8100")
	app.Find("id:pulls-open-gpui-kit-8100")
	app.Screenshot("pull-requests/08-number")
	app.Press("id:pulls-open-nsh-8100")
	app.WaitFor("id:pull-merged-nsh-8100", 10*time.Second)
	if app.Exists("id:pulls-open-nsh-8100") {
		t.Error("still offers to open the one that is open")
	}
	app.WaitUntil(5*time.Second, func() bool { return strings.HasPrefix(text("pull-detail-title"), "terminal: Keep") })
	expect("pull-block", "This pull request is no longer open")
	expect("pulls-summary", "1 conflict · 1 stale · 4 in total")
	app.Settle()
	app.Screenshot("pull-requests/09-opened")
	app.Press("id:pulls-search-toggle")
	search("https://github.com/acme/gpui-kit/pull/5259")
	only("an address", "gpui-kit-5259")
	app.Press("id:pulls-search-toggle")
	search("https://github.com/acme/elsewhere/pull/3")
	app.Find("id:pulls-elsewhere")
	app.Press("id:pulls-search-toggle")
	app.Press("id:pull-nsh-8625")
	app.WaitForGone("id:pull-block", 5*time.Second)
	app.WaitFor("text:"+"/3 files/", 5*time.Second)
	app.WaitForGone("id:pull-detail-loading", 5*time.Second)

	// The description and the checks open on demand.
	before := app.Find("id:pull-detail-body").WindowFrame().Size.Height
	app.Press("id:pull-detail-more")
	app.Settle()
	if after := app.Find("id:pull-detail-body").WindowFrame().Size.Height; after <= before {
		t.Errorf("the whole description is %v tall, the cut one %v", after, before)
	}
	app.Press("id:pull-detail-more")
	app.ScrollIntoView("id:pull-row-checks")
	app.Press("id:pull-row-checks")
	app.WaitFor("id:pull-check-4", 3*time.Second)
	app.Settle()
	app.Screenshot("pull-requests/02-checks")

	// A conflict cannot be merged, not by its key either, and the page says why.
	app.Press("id:pull-nsh-8631")
	app.WaitFor("id:pull-block", 5*time.Second)
	expect("pull-block", "Conflicts with main")
	app.WaitForGone("id:pull-detail-loading", 5*time.Second)
	if app.Exists("id:pull-detail-rounds") {
		t.Errorf("beside Approved stands %q", text("pull-detail-rounds"))
	}
	app.Key("1")
	app.Settle()
	if app.Exists("id:pull-merge-confirm") {
		t.Fatal("the key asks to merge a conflict")
	}
	app.Screenshot("pull-requests/03-conflict")

	// A merge asks first, and is of the commit that was on show.
	app.Press("id:pull-nsh-8625")
	app.WaitForGone("id:pull-block", 5*time.Second)
	app.Key("1")
	app.WaitFor("id:pull-merge-confirm", 3*time.Second)
	app.Settle()
	app.Screenshot("pull-requests/04-merge")
	app.Find("text:/1 CI check has not finished/")
	app.Press("id:pull-question-cancel")
	app.WaitForGone("id:pull-merge-confirm", 3*time.Second)
	if l := log(); l != "" {
		t.Fatalf("a canceled merge reached GitHub: %s", l)
	}
	app.Press("id:pull-merge")
	app.WaitFor("id:pull-merge-confirm", 3*time.Second)
	app.Settle()
	app.Press("id:pull-merge-run")
	app.WaitForGone("id:pull-nsh-8625", 10*time.Second)
	if l := log(); l != "pr merge 8625 --squash --match-head-commit "+readyHead+"\n" {
		t.Fatalf("GitHub was asked: %s", l)
	}
	fixture.ExpireToasts(app)
	app.Settle()
	if app.Exists("id:nav-pulls-count") {
		t.Error("the sidebar still counts the merged one")
	}

	// Sending one back needs a text.
	app.Press("id:pull-gpui-kit-5259")
	app.WaitUntil(5*time.Second, func() bool { return strings.HasPrefix(text("pull-detail-title"), "carousel") })
	app.WaitFor("id:pull-detail-rounds", 5*time.Second)
	expect("pull-detail-rounds", "Not reviewed yet")
	app.Settle()
	app.Key("2")
	app.WaitFor("id:pull-changes", 3*time.Second)
	app.Settle()
	if !app.Find("id:pull-changes-send").Props.Disabled {
		t.Fatal("an empty review can be sent")
	}
	app.Type("id:pull-changes-text", "Please name the option springConfig")
	app.Settle()
	app.Screenshot("pull-requests/05-request-changes")
	app.Press("id:pull-changes-send")
	app.WaitForGone("id:pull-changes", 10*time.Second)
	if l := log(); !strings.Contains(l, "REQUEST_CHANGES") || !strings.Contains(l, "Please name the option springConfig") {
		t.Fatalf("GitHub was asked: %s", l)
	}
	fixture.ExpireToasts(app)

	// No session here opened it, so its review is a task to read over first.
	app.Press("id:pull-review-again")
	fixture.WaitState(t, app, 5*time.Second, st.HomeShown)
	if draft := fixture.ReadState(app, st.Home.Draft); !strings.Contains(draft, "https://github.com/acme/gpui-kit/pull/5259") {
		t.Errorf("the task reads %q", draft)
	}

	// The list of all tasks is one press away, and so is the way back.
	app.Press("id:nav-tasks")
	app.WaitFor("id:left-sidebar", 5*time.Second)
	app.Find("id:workbench-navigation >> id:nav-pulls")
	app.Press("id:sidebar-overview-open")
	app.WaitFor("id:sidebar-overview", 5*time.Second)
}

// Overview has a session run and wait: the sidebar tells what runs and what waits for a decision, and leads there.
func Overview(t *testing.T) {
	app, d, st := start(t, 1280, 820, fixture.EnglishStorage(map[string]string{"kaji.desktop.sidebarTasks": `{"version":0,"value":false}`}))
	openDemo(t, app, d)
	app.Find("id:sidebar-overview")
	app.Type("id:session-composer", "Please publish the package")
	app.Key("enter")
	app.WaitFor("id:permission-card", 20*time.Second)
	ws := fixture.ReadState(app, st.SelectedWorkspaceID.GetUntracked)
	app.WaitFor("id:overview-decision-"+ws, 5*time.Second)
	app.Settle()
	app.Screenshot("pull-requests/06-overview")
	if got := app.Find("id:nav-home-count").Text; got != "1 to decide" {
		t.Errorf("the main chat counts %q", got)
	}
	app.Press("id:nav-home")
	fixture.WaitState(t, app, 5*time.Second, st.HomeShown)
	app.Press("id:overview-decision-" + ws)
	app.WaitFor("id:permission-card", 5*time.Second)
	// Shift+F6 goes from the conversation to the sidebar in either shape.
	f6 := func(shape string) {
		t.Helper()
		app.Focus("id:session-composer-input")
		app.Key("shift+f6")
		app.Settle()
		if !fixture.ReadState(app, st.Shell.Parts.Sidebar.View.HoldsFocus) {
			t.Errorf("Shift+F6 did not reach the %s", shape)
		}
	}
	f6("overview")
	app.Press("id:nav-tasks")
	app.WaitFor("id:sidebar-list", 3*time.Second)
	f6("list of all tasks")
	app.Press("id:sidebar-overview-open")
	app.WaitFor("id:sidebar-overview", 3*time.Second)
	f6("overview after the list")
	// Folded, the places stay as a rail.
	app.Press("id:btn-toggle-sidebar")
	app.WaitForGone("id:sidebar-overview", 3*time.Second)
	app.Find("id:workbench-navigation >> id:nav-home")
}

// PullRequestsNarrow reads the page in the smallest window, in dark colors: nothing leaves the window.
func PullRequestsNarrow(t *testing.T) {
	app, _, _ := openPulls(t, 808, 600, "dark")
	app.Press("id:nav-pulls")
	app.WaitFor("id:pull-detail-review", 10*time.Second)
	app.Settle()
	app.Screenshot("pull-requests/07-narrow")
	for _, id := range []string{"pull-merge", "pull-request-changes", "pull-review-again", "pull-method", "pull-more", "pulls-filter-stale", "pull-detail-title"} {
		if f := app.Find("id:" + id).WindowFrame(); f.Origin.X < 0 || f.Origin.X+f.Size.Width > 808 || f.Origin.Y+f.Size.Height > 600 {
			t.Errorf("%s at %+v leaves the window", id, f)
		}
	}
	if w := app.Find("id:pull-detail").WindowFrame().Size.Width; w < 280 {
		t.Errorf("the pull request has %v points", w)
	}
	// The filters keep their whole names, each inside its own part of the bar.
	names := map[string]string{"all": "All", "mergeable": "Mergeable", "conflict": "Conflict", "stale": "Stale"}
	frame := func(id string) core.Bounds {
		return app.Find("id:pulls-filter-" + id + " >> text:" + names[id]).WindowFrame()
	}
	narrow := map[string]core.Points{}
	for id := range names {
		name, button := frame(id), app.Find("id:pulls-filter-"+id).WindowFrame()
		if name.Origin.X < button.Origin.X || name.Origin.X+name.Size.Width > button.Origin.X+button.Size.Width {
			t.Errorf("%s at %+v leaves its button at %+v", id, name, button)
		}
		narrow[id] = name.Size.Width
	}
	app.Resize(1440, 900)
	app.Settle()
	for id := range names {
		if wide := frame(id).Size.Width; narrow[id] < wide-1 {
			t.Errorf("%s has %v of %v points", id, narrow[id], wide)
		}
	}
	if !app.Exists("id:pulls-filter-all >> text:4") {
		t.Error("the wide list does not count beside its filters")
	}
}
