package pages

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// phoneTaskBoard has a task of each kind that needs somebody, and one that is only planned.
func phoneTaskBoard() protocol.TaskBoard {
	session := protocol.TaskRecord{SessionID: "se-1", HostName: "studio-mac", Provider: "codex"}
	failed, asks, blocked := session, session, session
	failed.ID, failed.Title, failed.Status, failed.Failure = "failed", "Upgrade the payment provider to its new interface", protocol.TaskFailed, "the tests do not compile"
	asks.ID, asks.Title, asks.Status, asks.Needs = "asks", "Fix the login redirect", protocol.TaskNeedsInput, []protocol.TaskNeed{{Text: "May I change the session cookie?"}}
	blocked.ID, blocked.Title, blocked.Status, blocked.Blocked = "blocked", "Publish the release notes", protocol.TaskRunning, "waiting for the signing key"
	asks.PullRequests = []protocol.TaskPullRequest{{URL: "https://github.com/acme/app/pull/12", Number: 12}}
	records := []protocol.TaskRecord{failed, asks, blocked, {ID: "planned", Title: "Write the docs", Status: protocol.TaskPlanned}}
	for i := range records {
		records[i].PutOnBoard(time.Unix(int64(i), 0))
	}
	return protocol.NewTaskBoard(records)
}

// The board and its sheet fit the narrowest phone in every language, with very large text too.
func TestTasksFit(t *testing.T) {
	for _, locale := range []string{"en", "ja", "zh-Hans"} {
		for _, scale := range []float32{1, 1.6} {
			app, s := startPhone(t, func(cx *core.Scope, s *state.AppState) core.Node {
				cx.SetLocale(locale)
				return PhoneTasks(cx, s)
			}, nsgotest.Size(320, 640), nsgotest.Environment(core.Environment{Locale: locale, FontScale: scale}))
			app.Post(func() { s.TaskBoard.Board.Set(phoneTaskBoard()); s.TaskBoard.Loaded.Set(true) })
			app.Settle()
			fits := func(ids ...string) {
				t.Helper()
				for _, id := range ids {
					if id != "task-new" {
						app.ScrollIntoView("id:" + id)
					}
					app.Settle()
					if f := app.Find("id:" + id).WindowFrame(); f.Size.Width < phone.Target || f.Size.Height < phone.Target || f.Origin.X < 0 || f.Origin.X+f.Size.Width > 320.5 {
						t.Errorf("%s at %v: %s is clipped or too small: %v", locale, scale, id, f)
					}
				}
			}
			says := func(ids ...string) {
				t.Helper()
				for _, id := range ids {
					fits("task-row-" + id)
					if !app.Exists("id:task-waits-" + id) {
						t.Errorf("%s: %s does not say why it needs somebody", locale, id)
					}
				}
			}
			fits("task-new")
			says("asks", "blocked")
			// What failed waits for a review.
			app.Press("id:task-columns-review")
			app.Settle()
			says("failed")
			app.Press("id:task-columns-doing")
			app.Settle()
			app.Press("id:task-row-asks")
			app.Settle()
			fits("task-column", "task-open-session", "task-pr-0", "task-title", "task-evidence-text", "task-save", "task-accept")
			// A session decides where the task runs.
			if app.Exists("id:task-host") || app.Exists("id:task-session") {
				t.Errorf("%s: a task with a session can be given to another host", locale)
			}
		}
	}
}
