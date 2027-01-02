//go:build !js && !ios && !android

package rollout

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/release/backendrelease"
	"github.com/yldm-ai/kaji/packages/daemon/release/phoneui"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// desktopWorld stands in for GitHub and the scripts. calls has what ran, such as "build-client.sh ade 0.2.0.8".
type desktopWorld struct {
	t       *testing.T
	r       *DesktopRunner
	rel     DesktopRelease
	due     []string // standalone clients without a version from the commit
	calls   []string
	events  []string
	fail    map[string]int // how often a call fails
	keySeen map[string]bool
	onCall  func(call string)
	mu      sync.Mutex // for a test that runs several scripts at once
}

func newDesktopWorld(t *testing.T) *desktopWorld {
	t.Helper()
	origin, run := newOrigin(t)
	src := Source{URL: origin, Branch: "main", Dir: t.TempDir()}
	head, err := src.Head(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	run("tag", "studio-v0.1.0.103")
	_, key := testKey(t)
	w := &desktopWorld{t: t, rel: DesktopRelease{Version: "0.2.0.8", Commit: head}, due: []string{"muse others", "ops others", "studio studio"}, fail: map[string]int{}, keySeen: map[string]bool{}}
	w.r = &DesktopRunner{
		Dir: filepath.Join(t.TempDir(), "rollouts"), URL: origin, Branch: "main", Release: &Release{key: &key},
		Poll: time.Millisecond, Log: t.Logf,
		Tell:   func(event string, r protocol.HookRollout) { w.events = append(w.events, event+" "+r.Client) },
		latest: func(context.Context) (DesktopRelease, error) { return w.rel, nil },
		run:    w.run,
	}
	return w
}

func (w *desktopWorld) run(ctx context.Context, tree, script string, env []string, args ...string) (string, error) {
	if _, err := git(ctx, tree, "rev-parse", "--verify", "refs/tags/studio-v0.1.0.103"); err != nil {
		w.t.Errorf("the clone has no tags of the other clients: %v", err)
	}
	switch script {
	case "standalone-clients.sh":
		return strings.Join(w.due, "\n"), nil
	case "next-version.sh":
		return "0.1.0.104", nil
	}
	call := strings.Join(append([]string{script}, args...), " ")
	if slices.ContainsFunc(env, func(v string) bool { return strings.HasPrefix(v, backendrelease.KeyVariable+"=") }) {
		w.keySeen[script] = true
	}
	w.calls = append(w.calls, call)
	if w.onCall != nil {
		w.onCall(call)
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if w.fail[call] > 0 {
		w.fail[call]--
		return "", errors.New("broken")
	}
	if script == "build-client.sh" && len(args) == 2 {
		if err := os.MkdirAll(distPath(tree, args[0]), 0o755); err != nil {
			return "", err
		}
	}
	if script == "publish-client.sh" {
		if args[0] == desktopApp {
			w.rel.HasApp = true
		}
		w.due = slices.DeleteFunc(w.due, func(line string) bool { return strings.HasPrefix(line, args[0]+" ") })
	}
	return "", nil
}

func (w *desktopWorld) step() {
	w.t.Helper()
	if err := w.r.step(w.t.Context(), false); err != nil {
		w.t.Fatal(err)
	}
}

func (w *desktopWorld) ran(prefix string) (out []string) {
	for _, call := range w.calls {
		if rest, ok := strings.CutPrefix(call, prefix+" "); ok {
			out = append(out, rest)
		}
	}
	return out
}

func (w *desktopWorld) expect(what string, got []string, want ...string) {
	w.t.Helper()
	if !slices.Equal(got, want) {
		w.t.Fatalf("%s: got %q, want %q\nall: %q", what, got, want, w.calls)
	}
}

// notOnGitHub says that no part has passed there.
func (w *desktopWorld) notOnGitHub() {
	for _, part := range []string{"ade", "shared", "studio", "others"} {
		w.fail["clients-passed.sh HEAD "+part] = 100
	}
}

func TestEachReleaseGetsAllClientsForComputers(t *testing.T) {
	w := newDesktopWorld(t)
	w.notOnGitHub()
	w.step()
	w.expect("tested, each part once", w.ran("test-clients.sh --own-home"), "ade", "shared", "others", "studio")
	w.expect("published, the desktop app first", w.ran("publish-client.sh"), "ade 0.2.0.8", "muse 0.1.0.104", "ops 0.1.0.104", "studio 0.1.0.104")
	if !w.keySeen["build-client.sh"] || len(w.keySeen) != 1 {
		t.Errorf("only the build may see the key that signs updates, but these did: %v", w.keySeen)
	}
	if !slices.Contains(w.events, protocol.HookRolloutDone+" desktop") || !slices.Contains(w.events, protocol.HookRolloutDone+" ops") {
		t.Errorf("events %q", w.events)
	}
	if left, _ := filepath.Glob(filepath.Join(w.r.Dir, ".desktop-*")); len(left) > 0 {
		t.Errorf("left behind: %q", left)
	}

	w.calls = nil
	w.step()
	w.expect("nothing for a release that has all", w.calls)

	// A release that has the same commit's tests on GitHub is not tested here.
	w.fail = map[string]int{}
	w.rel.Version, w.rel.HasApp, w.due = "0.2.0.9", false, nil
	w.step()
	w.expect("tested", w.ran("test-clients.sh --own-home"))
	w.expect("published", w.ran("publish-client.sh"), "ade 0.2.0.9")
}

func TestNoClientIsBuiltWithoutItsTests(t *testing.T) {
	w := newDesktopWorld(t)
	w.notOnGitHub()
	w.fail["test-clients.sh --own-home others"] = 1
	w.step()
	w.expect("built", w.ran("build-client.sh"), "--check", "ade 0.2.0.8", "studio 0.1.0.104")
	st, err := LoadDesktopState(w.r.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if !st.Settled || !strings.Contains(st.Failed(), "muse: the tests of others did not pass") {
		t.Errorf("state %+v", st)
	}
	w.calls = nil
	w.step()
	w.expect("failed tests are not repeated for the same release", w.calls)
	if _, err := w.r.Now(t.Context()); err != nil {
		t.Fatal(err)
	}
	w.expect("published when somebody asks again", w.ran("publish-client.sh"), "muse 0.1.0.104", "ops 0.1.0.104")
}

// The page that a failed test prints is longer than what the log keeps of the output.
func TestAFailedClientTestIsNamed(t *testing.T) {
	tree := t.TempDir()
	dir := filepath.Join(tree, ".github", "scripts")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	script := "echo '=== FAIL: example.com/apps/ade TestShip (21.74s)'\necho '=== FAIL: example.com/apps/ade TestShip (re-run 1) (20.10s)'\nfor i in $(seq 400); do echo 'view 904,16 360x0 id=toasts'; done\nexit 1\n"
	if err := os.WriteFile(filepath.Join(dir, "test-clients.sh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	r := &DesktopRunner{Release: &Release{gitHub: &gitHub{owner: "example", repo: "kaji"}}}
	_, err := r.script(t.Context(), tree, "test-clients.sh", nil)
	if err == nil || !strings.Contains(err.Error(), "exit status 1: failed tests: example.com/apps/ade TestShip\n") || !strings.HasSuffix(err.Error(), "id=toasts") {
		t.Errorf("a failed script says %.200v", err)
	}
}

func TestAClientThatFailsIsTriedAgainAndKeepsBackNoOther(t *testing.T) {
	w := newDesktopWorld(t)
	w.fail["build-client.sh ade 0.2.0.8"] = 1
	w.fail["publish-client.sh muse 0.1.0.104"] = 100
	w.step()
	w.expect("published", w.ran("publish-client.sh"), "muse 0.1.0.104", "ops 0.1.0.104", "studio 0.1.0.104")
	w.calls = nil
	w.step()
	w.expect("published in the second try", w.ran("publish-client.sh"), "ade 0.2.0.8", "muse 0.1.0.104")
	w.step()
	w.calls = nil
	w.step()
	w.expect("given up after the third", w.calls)
	if got := w.r.state.Failed(); got != "muse: broken" {
		t.Errorf("failed %q", got)
	}

	w.r.Retry, w.fail["publish-client.sh muse 0.1.0.104"] = time.Hour, 1
	w.rel.Version, w.rel.HasApp = "0.2.0.9", true
	w.step()
	w.calls = nil
	w.step()
	w.expect("it waits before it tries again", w.calls)
}

func TestClientsGoOnAfterARestart(t *testing.T) {
	w := newDesktopWorld(t)
	ctx, stop := context.WithCancel(t.Context())
	w.onCall = func(call string) {
		if strings.HasPrefix(call, "build-client.sh muse") {
			stop()
		}
	}
	if err := w.r.step(ctx, false); !errors.Is(err, context.Canceled) {
		t.Fatalf("error %v", err)
	}
	if len(w.events) > 0 && strings.Contains(w.events[len(w.events)-1], "failed") {
		t.Errorf("a runner that was ended reports a failure: %q", w.events)
	}
	w.onCall, w.calls = nil, nil
	if err := os.Mkdir(filepath.Join(w.r.Dir, ".desktop-killed"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := w.r.load(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(w.r.Dir, ".desktop-killed")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("what a killed runner left is still there: %v", err)
	}
	w.step()
	w.expect("published", w.ran("publish-client.sh"), "muse 0.1.0.104", "ops 0.1.0.104", "studio 0.1.0.104")
}

func TestAMacThatCannotSignTestsNothing(t *testing.T) {
	w := newDesktopWorld(t)
	w.fail["build-client.sh --check"] = 1
	w.step()
	w.expect("ran", w.calls, "build-client.sh --check")
	w.expect("events", w.events, protocol.HookRolloutBuildFailed+" desktop")
	w.step()
	w.expect("it is said once for a release", w.events, protocol.HookRolloutBuildFailed+" desktop")
}

func TestTheScriptsOfTheCommitRun(t *testing.T) {
	origin, _ := newOrigin(t)
	tree := t.TempDir()
	scripts := filepath.Join(tree, ".github", "scripts")
	if err := errors.Join(os.MkdirAll(scripts, 0o755), os.WriteFile(filepath.Join(scripts, "say.sh"), []byte("echo \"$GITHUB_REPOSITORY $EXTRA $1\"\n[[ $1 != bad ]] || { echo why >&2; exit 3; }\n"), 0o600)); err != nil {
		t.Fatal(err)
	}
	r := &DesktopRunner{Dir: t.TempDir(), URL: origin, Release: &Release{gitHub: &gitHub{owner: "o", repo: "r"}}}
	if out, err := r.script(t.Context(), tree, "say.sh", []string{"EXTRA=x"}, "good"); err != nil || out != "o/r x good" {
		t.Errorf("got %q, %v", out, err)
	}
	if _, err := r.script(t.Context(), tree, "say.sh", nil, "bad"); err == nil || !strings.Contains(err.Error(), "why") {
		t.Errorf("error %v", err)
	}
}

func TestPhonesGetTheInterfaceOfEachRelease(t *testing.T) {
	w := newDesktopWorld(t)
	w.r.PhoneUI = phoneui.New(t.TempDir())
	files, builds := "one", 0
	run := w.r.run
	w.r.run = func(ctx context.Context, tree, script string, env []string, args ...string) (string, error) {
		switch script {
		case "phone-ui-files.sh":
			return files, nil
		case "build-phone-ui.sh":
			builds++
			if w.fail[script] > 0 {
				w.fail[script]--
				return "", errors.New("broken")
			}
			dir := t.TempDir()
			for name, text := range map[string]string{"index.html": "<head></head>", "nsgo.json": `{"version":"` + args[0] + `","wasm":"app.wasm"}`, "app.wasm.gzip": files} {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
					return "", err
				}
			}
			return dir, nil
		}
		return run(ctx, tree, script, env, args...)
	}
	release := func(version string, wantBuilds int, wantVersion string) {
		t.Helper()
		w.rel.Version, w.rel.HasApp = version, true
		w.step()
		if ui, err := w.r.PhoneUI.Current(); err != nil || builds != wantBuilds || ui.Version != wantVersion {
			t.Errorf("after %s: %d builds, phones get %q (%v), want %d and %q", version, builds, ui.Version, err, wantBuilds, wantVersion)
		}
	}
	release("0.2.0.8", 0, "")
	if err := w.r.PhoneUI.SetPhones(protocol.PhoneUIOn); err != nil {
		t.Fatal(err)
	}
	release("0.2.0.9", 1, "0.2.0.9")
	release("0.2.0.10", 1, "0.2.0.9") // nothing changed for phones
	files = "two"
	w.fail["build-phone-ui.sh"] = 1
	release("0.2.0.11", 2, "0.2.0.9")
	release("0.2.0.12", 3, "0.2.0.12")
}
