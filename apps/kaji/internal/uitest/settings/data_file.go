//go:build !js

package settings

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/daemon/control"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// DataFile writes the data of the app's own daemon to a file, brings in the file of another computer and takes that back, each time around a real kaji-cli process.
func DataFile(t *testing.T) {
	if !fixture.Headless() {
		t.Skip("needs answers to the file dialogs")
	}
	const password = "correct horse"
	dir := t.TempDir()
	home, cli := filepath.Join(dir, "home"), filepath.Join(dir, "kaji-cli")
	if out, err := exec.Command("go", "build", "-o", cli, "github.com/yldm-ai/kaji/apps/cli").CombinedOutput(); err != nil {
		t.Fatalf("build kaji-cli: %v\n%s", err, out)
	}
	t.Setenv("KAJI_CLI_PATH", cli)
	t.Setenv("KAJI_HOST", "")
	theirs := fileOfAnotherComputer(t, cli, filepath.Join(dir, "other"), password)

	t.Cleanup(func() { _, _ = control.Stop(home, control.StopOptions{Timeout: 5 * time.Second, Force: true}) })
	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{AutoStartLocal: true, LocalHomeDir: home, LocalListenAddr: "127.0.0.1:0", SkipFirstRun: true, InitialAppearance: "light"})
		return fixture.RootOf(cx, st)
	}, nsgotest.Size(1280, 820), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}), fixture.EnglishStorage(nil))
	app.WaitFor("id:home-surface", 10*time.Second)
	projects := func(want string) {
		t.Helper()
		fixture.WaitState(t, app, 30*time.Second, func() bool {
			var names []string
			for _, p := range st.Projects.GetUntracked() {
				names = append(names, p.Name)
			}
			return st.Lifecycle.Busy.GetUntracked() == "" && strings.Join(names, " ") == want
		})
	}
	app.Post(func() { st.OpenSetting("daemon.data-file") })
	app.WaitFor("id:settings-item-daemon.data-file", 6*time.Second)
	app.WaitUntil(30*time.Second, func() bool { return app.Enabled("id:settings-data-import") })
	app.Settle()
	app.Screenshot("data-file/row")

	// 1. The export asks twice for a password, then where to write.
	ours := filepath.Join(dir, "ours.age")
	app.SaveFile = func(nsgotest.FileSave) string { return ours }
	app.Press("id:settings-data-export")
	app.WaitFor("id:data-file-password", 3*time.Second)
	app.Type("id:data-file-password", password)
	app.Type("id:data-file-again", "correct")
	if app.Enabled("id:data-file-export") {
		t.Fatal("two different passwords can be used")
	}
	app.Type("id:data-file-again", " horse")
	app.Settle()
	app.Screenshot("data-file/export")
	app.Press("id:data-file-export")
	app.WaitFor("id:data-file-exported", 30*time.Second)
	if raw, err := os.ReadFile(ours); err != nil || !bytes.HasPrefix(raw, []byte("age-encryption.org/")) {
		t.Fatalf("the exported file: %v", err)
	}
	app.Press("id:data-file-close")
	app.WaitForGone("id:data-file-dialog", 3*time.Second)

	// 2. A wrong password says so, and the right one shows what the file is before anything changes.
	app.PickFiles = func(nsgotest.FilePick) []core.File {
		return []core.File{{Name: filepath.Base(theirs), Path: theirs}}
	}
	app.Press("id:settings-data-import")
	app.WaitFor("id:data-file-password", 3*time.Second)
	app.Type("id:data-file-password", "wrong")
	app.Press("id:data-file-check")
	app.WaitFor("text:the password does not open this file", 20*time.Second)
	app.Clear("id:data-file-password")
	app.Type("id:data-file-password", password)
	app.Press("id:data-file-check")
	app.WaitFor("id:data-file-made", 20*time.Second)
	app.WaitFor("id:data-file-moved", 3*time.Second)
	projects("")
	app.Settle()
	app.Screenshot("data-file/confirm")

	// 3. The daemon comes back with the other data, and what would run twice is stopped.
	app.Press("id:data-file-import")
	app.WaitFor("id:data-file-imported", 60*time.Second)
	app.WaitFor("text:So that nothing runs twice, these are paused or left out: 1 schedule", 3*time.Second)
	app.WaitFor("id:data-file-missing", 3*time.Second)
	projects("shop")
	app.Settle()
	app.Screenshot("data-file/imported")

	// 4. Undo brings back what was there.
	app.WaitUntil(30*time.Second, func() bool { return app.Enabled("id:data-file-undo") })
	app.Press("id:data-file-undo")
	app.WaitFor("id:data-file-undone", 60*time.Second)
	projects("")
	app.Press("id:data-file-close")
	app.WaitForGone("id:data-file-dialog", 3*time.Second)
}

// fileOfAnotherComputer exports a daemon with one project, whose folder this computer does not have, and one schedule.
func fileOfAnotherComputer(t *testing.T, cli, home, password string) string {
	t.Helper()
	d, err := server.Start(server.Options{HomeDir: home, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	cl := fixture.DialTestDaemon(t, d)
	folder := filepath.Join(filepath.Dir(home), "shop")
	if err := os.Mkdir(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := cl.CreateProject(t.Context(), protocol.CreateProjectRequest{Path: folder, Name: "shop"}); err != nil {
		t.Fatal(err)
	}
	if _, err := cl.CreateSchedule(t.Context(), protocol.Schedule{Name: "nightly", Cron: "0 3 1 1 *", Cwd: folder, Provider: "demo", Prompt: "check"}); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(filepath.Dir(home), "theirs.age")
	cmd := exec.Command(cli, "daemon", "export", file, "--home", home, "--password-file", "-")
	cmd.Stdin = strings.NewReader(password + "\n")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("export of the other computer: %v\n%s", err, out)
	}
	if err := os.Remove(folder); err != nil {
		t.Fatal(err)
	}
	return file
}
