//go:build !js && !ios && !android

package hosts

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"sync"
	"testing"
	"time"

	remote "github.com/nsgo-dev/nsgo-remote/server"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/shirou/gopsutil/v4/process"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/daemon/remotevideo"
)

const videoWorkerEnv = "KAJI_TEST_VIDEO_WORKER"

type videoWorkerStream struct{ in, out *os.File }

func (s videoWorkerStream) Read(p []byte) (int, error)  { return s.in.Read(p) }
func (s videoWorkerStream) Write(p []byte) (int, error) { return s.out.Write(p) }
func (s videoWorkerStream) Close() error                { return errors.Join(s.in.Close(), s.out.Close()) }

// twoDisplays are the displays of the fake screen, which has the same picture on both.
type twoDisplays struct {
	mu    sync.Mutex
	shown string
}

func (*twoDisplays) Displays() ([]remote.DisplayInfo, error) {
	return []remote.DisplayInfo{
		{ID: "main", Name: "Main", Width: 800, Height: 500, Scale: 1, Primary: true},
		{ID: "side", Name: "Side", X: 800, Width: 800, Height: 500, Scale: 1},
	}, nil
}

func (d *twoDisplays) Show(id string) error {
	if id != "" && id != "main" && id != "side" {
		return fmt.Errorf("no display %q", id)
	}
	d.mu.Lock()
	d.shown = cmp.Or(id, "main")
	d.mu.Unlock()
	return nil
}

// VideoWorker serves video sessions of a fake screen with a real encoder, as `kaji _remote-video` does of the computer's own, if a scenario started this process for it.
func VideoWorker() bool {
	if os.Getenv(videoWorkerEnv) == "" {
		return false
	}
	stream := videoWorkerStream{os.Stdin, os.Stdout}
	os.Stdout = os.Stderr
	if err := remotevideo.Serve(stream, func(ctx context.Context, st io.ReadWriteCloser) error {
		host := videoHost{&fakeHostScreen{}}
		return remote.New(remote.Config{Capturer: host, Encoders: host, Injector: host, Display: host, Displays: &twoDisplays{shown: "main"}}).Serve(ctx, st)
	}); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	return true
}

// videoWorkers starts VideoWorker processes for a remotevideo.Host and keeps them.
type videoWorkers struct {
	mu   sync.Mutex
	cmds []*exec.Cmd
}

func (w *videoWorkers) command(ctx context.Context) *exec.Cmd {
	cmd := exec.CommandContext(ctx, os.Args[0])
	cmd.Env = append(os.Environ(), videoWorkerEnv+"=1")
	w.mu.Lock()
	w.cmds = append(w.cmds, cmd)
	w.mu.Unlock()
	return cmd
}

func (w *videoWorkers) all() []*exec.Cmd {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]*exec.Cmd(nil), w.cmds...)
}

// cost is what the processes hold in memory now, and the processor time they use in a second.
func (w *videoWorkers) cost(t *testing.T) (memory uint64, cpu float64) {
	t.Helper()
	var ps []*process.Process
	for _, cmd := range w.all() {
		p, err := process.NewProcess(int32(cmd.Process.Pid))
		if err != nil {
			t.Fatal(err)
		}
		ps = append(ps, p)
	}
	used := func() (s float64) {
		for _, p := range ps {
			times, err := p.Times()
			if err != nil {
				t.Fatal(err)
			}
			s += times.User + times.System
		}
		return s
	}
	const window = 5 * time.Second
	before := used()
	time.Sleep(window)
	cpu = (used() - before) / window.Seconds()
	for _, p := range ps {
		m, err := p.MemoryInfo()
		if err != nil {
			t.Fatal(err)
		}
		memory += m.RSS
	}
	return memory, cpu
}

type videoViewer struct {
	ui  *nsgotest.App
	app *state.AppState
}

// watchVideo opens the remote desktop of the computer at url in an app of its own and waits for its picture.
func watchVideo(t *testing.T, url string) *videoViewer {
	t.Helper()
	v := &videoViewer{}
	env := core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}
	v.ui = nsgotest.Start(t, func(cx *core.Scope) core.Node {
		v.app = state.NewAppState(cx, state.BootOptions{DaemonURL: url, SkipFirstRun: true})
		return shell.Root{App: v.app}
	}, nsgotest.Size(1100, 760), nsgotest.Idiom(env.Idiom), nsgotest.Environment(env), fixture.EnglishStorage(nil),
		nsgotest.DisplayRate(2)) // every frame of the video is drawn in software here, which takes long
	v.ui.WaitUntil(10*time.Second, v.app.RemoteDesktop.Supported)
	v.ui.Post(v.app.RemoteDesktop.Show)
	v.live(t)
	return v
}

func (v *videoViewer) live(t *testing.T) {
	t.Helper()
	v.ui.WaitFor("id:session", 30*time.Second)
	v.ui.WaitForGone("id:remote-desktop-still", 40*time.Second)
	v.ui.WaitUntil(10*time.Second, func() bool {
		return v.app.RemoteDesktop.Phase.GetUntracked() == state.RemoteDesktopLive
	})
}

// watching checks that new pictures reach the viewers after what just happened. A reading counts the pictures decoded in the last whole second, so the first one may still hold pictures from before, and the second one cannot.
func watching(t *testing.T, after string, viewers ...*videoViewer) {
	t.Helper()
	fps := make([]int, len(viewers))
	for range 2 {
		time.Sleep(1100 * time.Millisecond)
		for i, v := range viewers {
			stats := v.app.RemoteDesktop.VideoStats
			v.ui.Post(func() { stats.Set(state.RemoteVideoStats{FPS: -1}) })
			v.ui.WaitUntil(10*time.Second, func() bool {
				v.ui.Advance(time.Second) // the view reads the count once a second
				fps[i] = fixture.ReadState(v.ui, stats.GetUntracked).FPS
				return fps[i] >= 0
			})
		}
	}
	t.Logf("after %s: %d pictures a second", after, fps)
	if slices.Contains(fps, 0) {
		t.Fatalf("a device got no new pictures after %s", after)
	}
}

// shows picks another display, as the menu of the view does, and waits for the host to say that it shows that one.
func (v *videoViewer) shows(t *testing.T, id string) {
	t.Helper()
	v.ui.WaitUntil(10*time.Second, func() bool {
		return len(fixture.ReadState(v.ui, v.app.RemoteDesktop.VideoDisplays.GetUntracked).IDs) == 2
	})
	v.ui.Post(func() { v.app.RemoteDesktop.SelectVideoDisplay(id) })
	v.ui.WaitUntil(10*time.Second, func() bool {
		return fixture.ReadState(v.ui, v.app.RemoteDesktop.VideoDisplays.GetUntracked).Shown == id
	})
}

// RemoteDesktopSharedProcess has two devices watch a computer at once. New pictures keep reaching each of them while the other joins, picks another display, leaves and comes back, all from one process. Then that process is killed: a new one starts, and both views come back by themselves.
func RemoteDesktopSharedProcess(t *testing.T) {
	needVideo(t)
	host := func(share bool) (*videoWorkers, string) {
		workers := &videoWorkers{}
		h := &remotevideo.Host{Share: share, Command: workers.command}
		d := startVideoHost(t, &fakeHostScreen{}, func(ctx context.Context, stream io.ReadWriteCloser, _ remote.Config) error {
			return h.Serve(ctx, stream)
		})
		t.Cleanup(h.Close)
		return workers, d.WSURL()
	}
	t.Run("one process", func(t *testing.T) {
		workers, url := host(true)
		began := time.Now()
		a := watchVideo(t, url)
		watching(t, "the first device opened the view", a)
		b := watchVideo(t, url)
		watching(t, "the second device joined", a, b)
		// This is where the first device lost its picture on a Mac while each session had a process of its own.
		a.shows(t, "side")
		watching(t, "the first device picked another display", a, b)
		b.ui.Post(b.app.RemoteDesktop.Close)
		b.ui.WaitForGone("id:session", 10*time.Second)
		watching(t, "the second device left", a)
		if shown := fixture.ReadState(a.ui, a.app.RemoteDesktop.VideoDisplays.GetUntracked).Shown; shown != "side" {
			t.Fatalf("the first device shows display %q after the second one left, want the one it picked", shown)
		}
		b.ui.Post(b.app.RemoteDesktop.Show)
		b.live(t)
		watching(t, "the second device came back", a, b)
		if n := len(workers.all()); n != 1 {
			t.Fatalf("two devices are served by %d processes, want 1", n)
		}
		memory, cpu := workers.cost(t)
		t.Logf("two viewers, one process: %.0f MB, %.1f %% of a core", float64(memory)/1e6, cpu*100)
		// The end of a process that has just started counts as a fault that a new one would have too.
		time.Sleep(time.Until(began.Add(11 * time.Second)))
		if err := workers.all()[0].Process.Kill(); err != nil {
			t.Fatal(err)
		}
		for _, v := range []*videoViewer{a, b} {
			v.ui.WaitFor("id:remote-desktop-still", 10*time.Second)
		}
		a.live(t)
		b.live(t)
		watching(t, "the process was killed", a, b)
		if n := len(workers.all()); n != 2 {
			t.Fatalf("%d processes were started, want one before the kill and one after", n)
		}
	})
	t.Run("a process each", func(t *testing.T) {
		workers, url := host(false)
		watchVideo(t, url)
		watchVideo(t, url)
		if n := len(workers.all()); n != 2 {
			t.Fatalf("two devices are served by %d processes, want 2", n)
		}
		memory, cpu := workers.cost(t)
		t.Logf("two viewers, a process each: %.0f MB, %.1f %% of a core", float64(memory)/1e6, cpu*100)
	})
}
