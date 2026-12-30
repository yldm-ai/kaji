//go:build !js

package fixture

import (
	"context"
	"maps"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/desktop"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Client is the app of one client: Boot opens it with options, Of over a state that the test made.
type Client struct {
	Boot func(*core.Scope, state.BootOptions) core.Node
	Of   func(*core.Scope, *state.AppState) core.Node
}

// Phone and Studio are the app for phones and tablets, and Kaji Studio. Nothing shared may import a client, so each is set by TestMain of its own tests, which run every scenario that shows it.
var (
	Phone  = notLinked("the phone's app", "apps/companion")
	Studio = notLinked("Kaji Studio", "apps/studio")
)

func notLinked(name, dir string) Client {
	fail := func() core.Node {
		panic("fixture: this scenario shows " + name + ", which these tests do not link: it belongs to a test in " + dir)
	}
	return Client{
		Boot: func(*core.Scope, state.BootOptions) core.Node { return fail() },
		Of:   func(*core.Scope, *state.AppState) core.Node { return fail() },
	}
}

// studio is whether Root and RootOf open Kaji Studio (InStudio).
var studio bool

// InStudio makes Root and RootOf open Kaji Studio in place of Kaji Desktop for the rest of the test, which is about its world.
func InStudio(t *testing.T) {
	studio = true
	t.Cleanup(func() { studio = false })
}

// InShells runs scenario in Kaji Desktop and in Kaji Studio, for what both of them show in a layout of their own.
func InShells(t *testing.T, scenario func(t *testing.T, studio bool)) {
	t.Run("desktop", func(t *testing.T) { scenario(t, false) })
	t.Run("studio", func(t *testing.T) {
		InStudio(t)
		scenario(t, true)
	})
}

// ShotName is the name of a picture that a scenario takes in both shells (InShells), which must not share one.
func ShotName(name string) string {
	if studio {
		return name + "-studio"
	}
	return name
}

// Root is the app of the device a test runs as: the phone's on a phone or a tablet, which a headless test chooses with nsgotest.Idiom, and otherwise Kaji Desktop, however narrow its window, or Kaji Studio (InStudio).
func Root(cx *core.Scope, opts state.BootOptions) core.Node {
	return RootFor(cx, opts, cx.Env().Idiom())
}

// RootFor is Root for a test that says which device it is about. The window of a real computer keeps its own idiom over nsgotest.Idiom, so a scenario of the phone that also runs in one needs this.
func RootFor(cx *core.Scope, opts state.BootOptions, idiom core.Idiom) core.Node {
	if handheld(idiom) {
		return Phone.Boot(cx, opts)
	}
	if studio {
		return Studio.Boot(cx, opts)
	}
	return desktop.RootWithOptions(cx, desktop.ADE, opts)
}

// RootOf is Root over app, for a test that needs its state.
func RootOf(cx *core.Scope, app *state.AppState) core.Node {
	if handheld(cx.Env().Idiom()) {
		return Phone.Of(cx, app)
	}
	if studio {
		return Studio.Of(cx, app)
	}
	return desktop.Root{Client: desktop.ADE, App: app}
}

func handheld(idiom core.Idiom) bool {
	return idiom == core.IdiomPhone || idiom == core.IdiomTablet
}

// DemoStart is how long a test waits for the demo workspace to open. The daemon runs several git commands before it answers and the app gives it a minute, which only a loaded machine comes close to.
const DemoStart = 65 * time.Second

func StartTestApp(t *testing.T, w, h core.Points, opts ...nsgotest.Option) (*nsgotest.App, *server.Daemon) {
	t.Helper()
	d, err := server.Start(server.Options{
		HomeDir:    t.TempDir(),
		ListenAddr: "127.0.0.1:0",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return Root(cx, state.BootOptions{
			DaemonURL:      d.WSURL(),
			AutoStartLocal: false,
			SkipFirstRun:   true,
		})
	}, append([]nsgotest.Option{nsgotest.Size(w, h), nsgotest.Idiom(core.IdiomDesktop), EnglishStorage(nil)}, opts...)...)
	return app, d
}

// ReadState returns what read returns when run on the app's graph goroutine, the only goroutine that may read the app's signals and the state built on them: headless that is the test goroutine, so read runs in place; under -target it is the engine's, where a read from the test goroutine panics with "the reactive graph belongs to another goroutine", so read is posted there and the step settles until it ran.
func ReadState[T any](app *nsgotest.App, read func() T) T {
	if Headless() {
		return read()
	}
	got := make(chan T, 1)
	app.Post(func() { got <- read() })
	app.Settle()
	select {
	case v := <-got:
		return v
	case <-time.After(10 * time.Second):
		panic("fixture: the app's graph goroutine did not run a state read within 10s")
	}
}

// WaitState waits up to timeout until cond, read on the app's graph goroutine as ReadState reads, holds, failing t otherwise, the test that started app.
func WaitState(t testing.TB, app *nsgotest.App, timeout time.Duration, cond func() bool) {
	t.Helper()
	app.WaitUntil(timeout, func() bool { return ReadState(app, cond) })
}

// ExpireToasts moves the app clock past a toast's lifetime, so toasts stop covering the bottom-right corner where buttons such as a dialog's Save sit. Under -target the clock moves only as the test moves it, so a toast never times out by itself there and a press under it lands on the toast.
func ExpireToasts(app *nsgotest.App) {
	app.Advance(6 * time.Second)
}

// WaitOfficeOpen waits until the opening picture of the office has faded out. The models load in real time and the fade runs on the game's clock, which a wait on a target does not move, so the clock has to go on until the loading is done.
func WaitOfficeOpen(app *nsgotest.App) {
	const opening = "id:studio-loading"
	if Headless() {
		app.WaitForGone(opening, 8*time.Second)
		return
	}
	var next time.Time
	app.WaitUntil(60*time.Second, func() bool {
		if !app.Exists(opening) {
			return true
		}
		// The first picture needs real frames of the window, which get no turn while the clock moves without a pause.
		if now := time.Now(); now.After(next) {
			app.Advance(time.Second / 3)
			next = time.Now().Add(250 * time.Millisecond)
		}
		return false
	})
}

// EnglishStorage explicitly selects English for tests. A missing preference and an empty value follow the system. Storage replaces the whole store, so a test that seeds other entries passes them here.
func EnglishStorage(entries map[string]string) nsgotest.Option {
	// Tool scenarios pin the task list explicitly. Campus uses fresh storage and JournalReturn checks an unpinned tool launch.
	seed := map[string]string{"kaji.activeNav": `{"version":0,"value":"home"}`, "kaji.language": `{"version":0,"value":"en"}`, "kaji.campus.startInTools": `{"version":0,"value":true}`, "kaji.home.pinTasks": `{"version":0,"value":true}`, "kaji.desktop.sidebarTasks": `{"version":0,"value":true}`}
	maps.Copy(seed, entries)
	return nsgotest.Storage(seed)
}

// DialTestDaemon connects an SDK client to the test daemon, standing in for another device.
func DialTestDaemon(t *testing.T, d *server.Daemon) *client.Client {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL(), ClientID: "attention-test"}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cl.Close() })
	return cl
}

// UseDemoProvider keeps a new team's first conversation on the fixture's in-process provider.
func UseDemoProvider(t *testing.T, cl *client.Client) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cfg, err := cl.GetDaemonConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cfg.DefaultProvider = "demo"
	if _, err := cl.SetDaemonConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
}

func SessionAttention(t *testing.T, cl *client.Client, sessionID string) protocol.SessionSnapshot {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	a, err := cl.GetSession(ctx, sessionID)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func RunGitT(t *testing.T, dir string, args ...string) {
	t.Helper()
	if ok, err := tryFastGit(dir, args); err != nil {
		t.Fatalf("git %v: %v", args, err)
	} else if ok {
		return
	}
	cmd := FastGitCommand(dir, true, args...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %s (%v)", args, out, err)
	}
}

func StartShellTestApp(t *testing.T, opts state.BootOptions, extra ...nsgotest.Option) *nsgotest.App {
	t.Helper()
	return StartShellTestAppOn(t, StartTestDaemon(t), opts, extra...)
}

// StartTestDaemon starts an empty daemon that the test closes when it ends.
func StartTestDaemon(t *testing.T) *server.Daemon {
	t.Helper()
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	return d
}

// StartShellTestAppOn starts Root on d, a daemon the test prepared.
func StartShellTestAppOn(t *testing.T, d *server.Daemon, opts state.BootOptions, extra ...nsgotest.Option) *nsgotest.App {
	t.Helper()
	opts.DaemonURL = d.WSURL()
	return nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return Root(cx, opts)
	}, append([]nsgotest.Option{nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop), EnglishStorage(nil)}, extra...)...)
}

// StartPhoneTestAppOn is StartShellTestAppOn for a phone.
func StartPhoneTestAppOn(t *testing.T, d *server.Daemon, opts state.BootOptions, extra ...nsgotest.Option) *nsgotest.App {
	t.Helper()
	opts.DaemonURL = d.WSURL()
	return nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return RootFor(cx, opts, core.IdiomPhone)
	}, append([]nsgotest.Option{nsgotest.Size(390, 844), nsgotest.Idiom(core.IdiomPhone), EnglishStorage(nil)}, extra...)...)
}

// OnMac is a Mac, the only computer whose Kaji offers Kaji Studio and the settings of its company.
func OnMac() nsgotest.Option {
	return nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop})
}

// StartDesktopTestAppOn is StartShellTestAppOn for Kaji Desktop, which has no world and no company to set up, and is the one that shows what is new, also after InStudio.
func StartDesktopTestAppOn(t *testing.T, d *server.Daemon, opts state.BootOptions, extra ...nsgotest.Option) *nsgotest.App {
	t.Helper()
	opts.DaemonURL = d.WSURL()
	return nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return desktop.RootWithOptions(cx, desktop.ADE, opts)
	}, append([]nsgotest.Option{nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop), EnglishStorage(nil)}, extra...)...)
}

// StudioCompany reads the company profile and limits of d as another device would.
func StudioCompany(t *testing.T, d *server.Daemon) (protocol.StudioProfile, protocol.StudioLimits) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	op, err := DialTestDaemon(t, d).StudioOperations(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return op.Profile, op.Limits
}

// SetUpCompany saves the default company on d, standing in for a host another client already set up, so the first-run sheets do not ask for one.
func SetUpCompany(t *testing.T, d *server.Daemon) protocol.StudioProfile {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	p, err := DialTestDaemon(t, d).SetStudioProfile(ctx, protocol.DefaultStudioProfile())
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// OpenJournal follows the first-launch path for scenarios with fresh storage. Kaji Desktop starts with the overview in its sidebar, which leads to the list of all tasks.
func OpenJournal(app *nsgotest.App) {
	if !studio {
		app.WaitUntil(8*time.Second, func() bool { return app.Exists("id:left-sidebar") || app.Exists("id:sidebar-overview") })
		if app.Exists("id:sidebar-overview") {
			app.Press("id:nav-tasks")
			app.WaitFor("id:left-sidebar", 3*time.Second)
		}
		return
	}
	app.WaitFor("id:campus-journal", 8*time.Second)
	app.Press("id:campus-journal")
	app.WaitFor("id:campus-desk", 5*time.Second)
	app.Press("id:btn-toggle-sidebar")
	app.WaitFor("id:left-sidebar", 5*time.Second)
}

// ShowTools unfolds a workspace's tools with the desk's details toggle, as a user does from the journal: the document strip with the session tabs and the chat header (find, the context ring and ⋯). A journal opened from the campus starts with them folded away; one that starts in the tools already shows them.
func ShowTools(app *nsgotest.App) {
	if app.Exists("id:workspace-documents") {
		return
	}
	app.Press("id:atelier-details")
	app.WaitFor("id:workspace-documents", 5*time.Second)
}
