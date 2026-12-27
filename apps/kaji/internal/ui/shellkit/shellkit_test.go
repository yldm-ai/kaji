//go:build !js && !windows

package shellkit

import (
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	_ "github.com/nsgo-dev/nsgo" // Link the native test host.
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/packages/daemon/server"
)

func TestMain(m *testing.M) { nsgotest.Main(m) }

// A narrow window keeps desktop swatches unless its shell supplies a page layout.
func TestDesktopThemePickerKeepsItsSwatches(t *testing.T) {
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s := &state.AppState{
			AppearancePref: core.NewPersisted(cx, "kaji.appearance", "dark", core.PersistOptions{}),
			Shell:          &state.ShellUIState{ThemeVariant: core.NewPersisted(cx, "kaji.themeVariant", "", core.PersistOptions{})},
		}
		return ThemePicker(cx, s)
	}, nsgotest.Size(390, 844), nsgotest.Idiom(core.IdiomDesktop))
	app.Settle()
	for _, id := range []string{"theme-choice-light", "theme-choice-dark", "theme-choice-system"} {
		if w := app.Find("id:" + id).WindowFrame().Size.Width; w < 87 || w > 89 {
			t.Errorf("%s spans %v points in the desktop picker, want 88", id, w)
		}
	}
}

// goroutine names the goroutine it runs on.
func goroutine() string {
	b := make([]byte, 64)
	return strings.Fields(string(b[:runtime.Stack(b, false)]))[1]
}

// TestTheRepositorySearchReadsTheStateOnTheAppsGoroutine covers a search that asked whether it is on from its timer, which development builds answer with a panic.
func TestTheRepositorySearchReadsTheStateOnTheAppsGoroutine(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	// The daemon asks the agents it finds for their version and models, and one that still answers when the test ends writes into the home that is being deleted.
	t.Setenv("PATH", "/usr/bin:/bin")
	t.Setenv("GH_CONFIG_DIR", t.TempDir())
	t.Setenv("GH_TOKEN", "")
	t.Setenv("GITHUB_TOKEN", "")
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	var (
		mu     sync.Mutex
		readBy = map[string]bool{}
		st     *state.AppState
		query  *core.Signal[string]
		repos  func() GitHubRepos
		owner  string
	)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		owner = goroutine()
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: d.WSURL(), SkipFirstRun: true})
		query = core.NewSignal(cx, "")
		repos, _ = SearchGitHubRepos(cx, st, query.Get, func() bool {
			mu.Lock()
			defer mu.Unlock()
			readBy[goroutine()] = true
			return true
		})
		return core.Text{ContentFunc: func() string {
			if repos().Loaded {
				return "answered"
			}
			return "asking"
		}}
	})
	app.WaitUntil(10*time.Second, func() bool { return st.Client() != nil })
	app.Post(func() { query.Set("moon") })
	app.WaitFor("text:answered", 30*time.Second)
	mu.Lock()
	defer mu.Unlock()
	if len(readBy) != 1 || !readBy[owner] {
		t.Fatalf("goroutines %v read the state, want only %s", readBy, owner)
	}
}
