//go:build !js

package shell

import (
	"encoding/json"
	"maps"
	"net"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/state"
)

const brokenKey = "kaji.brokenStarts"

// starter starts the phone's app again and again with what the start before left in its storage.
type starter struct {
	t       *testing.T
	storage map[string]string
	opts    state.BootOptions
	env     core.Environment
}

func newStarter(t *testing.T) *starter {
	return &starter{t: t, storage: map[string]string{"kaji.language": kept(t, "en")}, opts: state.BootOptions{SkipFirstRun: true}, env: core.Environment{OS: core.OSIOS, Idiom: core.IdiomPhone, Locale: "en"}}
}

func kept(t *testing.T, v any) string {
	t.Helper()
	data, err := json.Marshal(map[string]any{"version": 0, "value": v})
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func (s *starter) start() *nsgotest.App {
	s.t.Helper()
	app := nsgotest.Start(s.t, func(cx *core.Scope) core.Node { return RootWithOptions(cx, every, s.opts) }, nsgotest.Size(390, 844), nsgotest.Environment(s.env), nsgotest.Secrets(map[string]string{}), nsgotest.Storage(maps.Clone(s.storage)))
	app.Settle()
	return app
}

// end has the next start find the count as it is now, as if the app crashed here.
func (s *starter) end(app *nsgotest.App) {
	s.t.Helper()
	if v, ok := app.Storage().GetItem(brokenKey); ok {
		s.storage[brokenKey] = v
	}
}

func (s *starter) offered(app *nsgotest.App, want bool, when string) {
	s.t.Helper()
	if got := app.Exists("id:safe-start"); got != want {
		s.t.Fatalf("%s: a safe start is offered %v, want %v", when, got, want)
	}
	if app.Exists("id:campus-pair") == want {
		s.t.Fatalf("%s: the app itself shows %v", when, want)
	}
}

func (s *starter) leave(app *nsgotest.App, to core.Lifecycle) {
	env := s.env
	env.Lifecycle = to
	app.SetEnvironment(env)
	app.Settle()
}

func TestTwoBrokenStartsOfferASafeOne(t *testing.T) {
	s := newStarter(t)
	for _, when := range []string{"the first start", "after one broken start"} {
		app := s.start()
		s.offered(app, false, when)
		s.end(app)
	}
	app := s.start()
	s.offered(app, true, "after two broken starts")
	app.Screenshot("safe-start/offer")
	// Waiting on the page says nothing about the app.
	app.Advance(time.Minute)
	s.end(app)
	app = s.start()
	s.offered(app, true, "after the app was ended on the page")

	app.Press("id:start-normally")
	app.WaitFor("id:campus-pair", 3*time.Second)
	s.end(app)
	app = s.start()
	s.offered(app, true, "after a normal start broke again")

	app.Press("id:start-safely")
	app.WaitFor("id:campus-pair", 3*time.Second)
	app.Advance(6 * time.Second)
	s.end(app)
	app = s.start()
	s.offered(app, false, "after a good safe start")
	s.end(app)
	app = s.start()
	s.offered(app, true, "after a good safe start and a broken one")
	app.Press("id:start-normally")
	app.WaitFor("id:campus-pair", 3*time.Second)
	app.Advance(6 * time.Second)
	s.end(app)
	for _, when := range []string{"after a good start", "after a good start and a broken one"} {
		app = s.start()
		s.offered(app, false, when)
		s.end(app)
	}
}

// What the user or the system ends is no broken start, and another version starts anew.
func TestOnlyBrokenStartsCount(t *testing.T) {
	ends := map[string]func(*starter, *nsgotest.App){
		"usable": func(s *starter, app *nsgotest.App) { app.Advance(6 * time.Second) },
		"left":   func(s *starter, app *nsgotest.App) { s.leave(app, core.LifecycleBackground) },
		"closed from the list of apps": func(s *starter, app *nsgotest.App) {
			s.leave(app, core.LifecycleInactive)
		},
	}
	for name, end := range ends {
		s := newStarter(t)
		for range 3 {
			app := s.start()
			s.offered(app, false, name)
			end(s, app)
			s.end(app)
		}
	}

	behind := newStarter(t)
	behind.env.Lifecycle = core.LifecycleBackground
	for range 3 {
		app := behind.start()
		behind.offered(app, false, "started behind other apps")
		app.Advance(2 * time.Second)
		behind.end(app)
	}
	// The app comes to the front a moment after it began.
	early := newStarter(t)
	early.env.Lifecycle = core.LifecycleInactive
	for range 2 {
		app := early.start()
		early.leave(app, core.LifecycleActive)
		early.end(app)
	}
	early.offered(early.start(), true, "after two starts that broke as they came to the front")

	other := newStarter(t)
	other.storage[brokenKey] = kept(t, map[string]any{"count": 5, "version": "0.0.1"})
	other.offered(other.start(), false, "a new version")
	desk := newStarter(t)
	desk.env = core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, Locale: "en"}
	app := desk.start()
	if _, ok := app.Storage().GetItem(brokenKey); ok {
		t.Fatal("a desktop counts its starts")
	}
}

// A safe start calls no computer and leaves the computers, the conversation to come back to and the kept lists as they are.
func TestASafeStartTouchesNothing(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	var calls atomic.Int32
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			calls.Add(1)
			c.Close()
		}
	}()
	dir := t.TempDir()
	file := filepath.Join(dir, "a-computer-of-before", "list.json")
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	hosts, err := json.Marshal([]state.HostEntry{{ID: "a", Name: "studio", URL: "ws://" + l.Addr().String() + "/ws"}, {ID: "b", Name: "laptop", URL: "ws://" + l.Addr().String() + "/ws"}})
	if err != nil {
		t.Fatal(err)
	}
	s := newStarter(t)
	s.opts.ConversationsDir = dir
	left := kept(t, map[string]any{"server": "studio", "session": "se-1", "at": time.Now().Unix()})
	maps.Copy(s.storage, map[string]string{
		"kaji.remoteHosts":      kept(t, string(hosts)),
		"kaji.lastHost":         kept(t, "a"),
		"kaji.leftConversation": left,
		brokenKey:               kept(t, map[string]any{"count": 2, "version": state.AppVersion()}),
	})
	app := s.start()
	s.offered(app, true, "after two broken starts")
	app.Press("id:start-safely")
	app.WaitFor("id:connect-a", 3*time.Second)
	app.WaitFor("id:connect-b", 3*time.Second)
	app.Advance(time.Minute)
	time.Sleep(300 * time.Millisecond)
	s.leave(app, core.LifecycleBackground)
	s.leave(app, core.LifecycleActive)
	if n := calls.Load(); n != 0 {
		t.Fatalf("a safe start called a computer %d times", n)
	}
	for key, want := range s.storage {
		if got, _ := app.Storage().GetItem(key); key != brokenKey && got != want {
			t.Errorf("%s was %s and is %s", key, want, got)
		}
	}
	if _, err := os.Stat(file); err != nil {
		t.Fatal(err)
	}
	// The computer the user picks is called.
	app.Press("id:connect-a")
	app.WaitUntil(5*time.Second, func() bool { return calls.Load() > 0 })
}

// An app without a chosen appearance follows the device, and so does the page that comes before it.
func TestTheSafeStartFollowsTheDevice(t *testing.T) {
	for _, dark := range []bool{false, true} {
		s := newStarter(t)
		s.env.Dark = dark
		for range 2 {
			s.end(s.start())
		}
		var scope *core.Scope
		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			scope = cx
			return RootWithOptions(cx, every, s.opts)
		}, nsgotest.Size(390, 844), nsgotest.Environment(s.env), nsgotest.Secrets(map[string]string{}), nsgotest.Storage(maps.Clone(s.storage)))
		app.Settle()
		s.offered(app, true, "after two broken starts")
		app.Post(func() {
			if got := scope.Dark(); got != dark {
				t.Errorf("on a device that is dark %v the page is dark %v", dark, got)
			}
		})
		app.Settle()
	}
}
