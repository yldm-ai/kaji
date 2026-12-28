//go:build !js

package automation

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// ResultsOfSchedules has one schedule answer, one fail, one ask for a permission and one find nothing to do: the Results page of a window and of a phone shows the first two under today, the third on top and counts the last, a run that ends while it is open joins them, and a press opens the conversation, an archived one and one of a schedule that only names a folder too.
func ResultsOfSchedules(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	dir, gone := t.TempDir(), filepath.Join(t.TempDir(), "gone")
	if err := os.Mkdir(gone, 0o755); err != nil {
		t.Fatal(err)
	}
	place, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: dir, Title: "Notes"})
	if err != nil {
		t.Fatal(err)
	}
	workspace := place.Workspace.ID
	create := func(name, prompt, cwd, preRun string) protocol.Schedule {
		t.Helper()
		sc := protocol.Schedule{Name: name, Prompt: prompt, Provider: "demo", Cwd: cwd, WorkspaceID: workspace, EveryMs: (6 * time.Hour).Milliseconds()}
		if preRun != "" {
			sc.PreRun = &protocol.ScheduleHook{Command: preRun}
		}
		sc, err := cl.CreateSchedule(ctx, sc)
		if err != nil {
			t.Fatal(err)
		}
		return sc
	}
	run := func(sc protocol.Schedule, count int, want string) protocol.ScheduleRun {
		t.Helper()
		// A run that cannot begin is an error here and a record there.
		_, _ = cl.RunScheduleOnce(ctx, sc.ID)
		r := fixture.WaitScheduleRun(t, cl, sc.ID, count)
		if r.Status != want {
			t.Fatalf("%s ended as %+v, want %s", sc.Name, r, want)
		}
		return r
	}
	morning := create("Morning issues", "Read the issues that were opened since yesterday, group them by what they are about, say which of them need an answer today and which can wait until the end of the week", dir, "")
	backup := create("Backup of the notes", "Copy the notes", gone, "")
	watch := create("CI watch", "Fix the failing checks", dir, "exit 2")
	workspace = ""
	release := create("Release check", "Publish the package when the checks have passed", t.TempDir(), "")
	if err := os.Remove(gone); err != nil {
		t.Fatal(err)
	}
	answered := run(morning, 1, protocol.ScheduleRunCompleted)
	failed := run(backup, 1, protocol.ScheduleRunFailed)
	run(watch, 1, protocol.ScheduleRunSkipped)
	asks, err := cl.RunScheduleOnce(ctx, release.ID)
	if err != nil {
		t.Fatal(err)
	}

	const wait = 8 * time.Second
	today := nsgotest.WallTime(time.Now())
	row := func(r protocol.ScheduleRun) string { return "id:schedule-result-" + r.ID }
	check := func(app *nsgotest.App) {
		t.Helper()
		app.WaitFor(row(answered)+" >> text:Morning issues", wait)
		app.WaitFor(row(answered)+" >> text:/Analysis for/", wait)
		app.WaitFor(row(failed)+" >> text:Failed", wait)
		app.WaitFor("id:screen-results >> text:Today >> nth=0", wait)
		app.WaitFor("id:screen-results >> text:Needs you >> nth=0", wait)
		app.WaitFor(row(asks)+" >> text:Waiting", wait)
		app.WaitFor("text:1 more run in the last 7 days had nothing to report", wait)
	}
	desktop := fixture.StartShellTestAppOn(t, d, state.BootOptions{SkipFirstRun: true}, today)
	fixture.OpenAutomationsTab(desktop, "results")
	check(desktop)
	desktop.Settle()
	desktop.Screenshot("schedule-results/desktop")

	phone := fixture.StartPhoneTestAppOn(t, d, state.BootOptions{SkipFirstRun: true}, today)
	fixture.PressMobileTab(phone, "tab-settings")
	phone.WaitFor("id:more-automations", wait)
	phone.Press("id:more-automations")
	phone.WaitFor("id:automations-tab-results", wait)
	phone.Press("id:automations-tab-results")
	check(phone)
	phone.Settle()
	phone.Screenshot("schedule-results/phone")

	later := run(morning, 2, protocol.ScheduleRunCompleted)
	desktop.WaitFor(row(later)+" >> text:/Analysis for/", wait)
	phone.WaitFor(row(later)+" >> text:/Analysis for/", wait)

	desktop.Press(row(later))
	desktop.WaitFor("id:workspace-surface", wait)
	desktop.WaitFor("text:/Read the issues that were opened/ >> nth=0", wait)

	fixture.OpenAutomationsTab(desktop, "results")
	desktop.WaitFor(row(asks), wait)
	desktop.Press(row(asks))
	desktop.WaitForGone("id:automations-surface", wait)
	desktop.WaitFor("text:/Publish the package when/ >> nth=0", wait)

	// The lists have no archived session, the results do.
	if _, err := cl.ArchiveSession(ctx, answered.SessionID, true); err != nil {
		t.Fatal(err)
	}
	fixture.OpenAutomationsTab(desktop, "results")
	desktop.WaitFor(row(answered), wait)
	desktop.Press(row(answered))
	desktop.WaitForGone("id:automations-surface", wait)
	desktop.WaitFor("text:/Read the issues that were opened/ >> nth=0", wait)
}
