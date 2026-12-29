//go:build unix && !js

package workspace

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A disk that takes its time does not stop the interface while a visual goes to the browser. The file is a pipe here, which takes nothing until somebody reads it, and the page is longer than what a pipe holds.
func TestAVisualGoesToTheBrowserWithoutHoldingTheInterfaceUp(t *testing.T) {
	var v visual
	page := "<p>Sales</p>" + strings.Repeat("<p>More</p>", 1<<16)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s := state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		v = visual{cx: cx, app: s, item: protocol.TimelineItem{Title: "Sales"}, Page: core.NewSignal(cx, page), failed: core.NewSignal(cx, false), Link: core.NewSignal(cx, "")}
		return core.View{}
	}, nsgotest.Idiom(core.IdiomDesktop))
	app.Settle()
	const slow = 2 * time.Second
	var took time.Duration
	var file string
	read := make(chan string, 1)
	app.Post(func() {
		dir := filepath.Join(v.cx.CacheDir(), "visuals")
		th := v.cx.Theme()
		doc := browserVisual(v.item.Title, v.Page.GetUntracked(), th.Light, th.Dark)
		var err error
		if file, err = writeBrowserVisual(dir, v.item.Title, doc); err != nil {
			t.Error(err)
			return
		}
		if err := os.Remove(file); err != nil {
			t.Error(err)
			return
		}
		if err := syscall.Mkfifo(file, 0o600); err != nil {
			t.Error(err)
			return
		}
		go func() {
			time.Sleep(slow)
			pipe, err := os.Open(file)
			if err != nil {
				t.Error(err)
			}
			defer pipe.Close()
			// Only a regular file opens, so one takes the place of the pipe before the writing can end.
			if err := errors.Join(os.Remove(file), os.WriteFile(file, nil, 0o600)); err != nil {
				t.Error(err)
			}
			got, _ := io.ReadAll(pipe)
			read <- string(got)
		}()
		start := time.Now()
		v.openInBrowser()
		took = time.Since(start)
	})
	app.Settle()
	if took > slow/2 {
		t.Errorf("the interface stood still for %v", took)
	}
	app.WaitUntil(10*time.Second, func() bool { return len(app.OpenedFiles) == 1 })
	if got := app.OpenedFiles[0].Path; got != file {
		t.Errorf("opened %q, want %q", got, file)
	}
	if got := <-read; !strings.Contains(got, "<iframe") {
		t.Errorf("wrote %q", got)
	}
}
