package state

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// draggedKept is how long a copy stays on the device after another app asked for it. That app has its own by then.
	draggedKept = 10 * time.Minute
	// draggedWait is how long a dropped file waits for a connection that is being renewed.
	draggedWait = 5 * time.Second
)

var (
	draggedViews atomic.Int64
	draggedTidy  sync.Once
)

// draggedDir holds the copies other apps asked for. The system may empty it at any time.
func draggedDir() string { return filepath.Join(os.TempDir(), "kaji-dragged") }

// CanDragCopies reports whether a view can hand another app a copy that is made only once that app asks for it (tracked): on an iPad, where two apps share the screen.
func (s *AppState) CanDragCopies() bool {
	env := s.Scope.Env()
	return env.OS() == core.OSIOS && env.Idiom() == core.IdiomTablet
}

// DragCopy lets a view hand other apps a copy of a file that is not on this device: name names it while there is one (tracked), and read reads it once another app took the drop.
func (s *AppState) DragCopy(name func() string, read func(context.Context) ([]byte, error)) (core.DesktopViewProps, core.IOSViewProps) {
	dir := filepath.Join(draggedDir(), strconv.FormatInt(draggedViews.Add(1), 10))
	return core.DesktopViewProps{DragFiles: func() []string {
		if !s.CanDragCopies() {
			return nil
		}
		// A name is one part of a path here, whatever system it comes from.
		n := strings.Map(func(r rune) rune {
			if r == '/' || r == '\\' || r == 0 {
				return '_'
			}
			return r
		}, name())
		if n == "" || n == "." || n == ".." {
			return nil
		}
		return []string{filepath.Join(dir, n)}
	}}, core.IOSViewProps{LoadDragFile: func(ctx context.Context, path string) error {
		err := writeDragged(ctx, path, read)
		if err != nil && ctx.Err() == nil {
			s.Scope.Post(func() { s.NotifyError(locales.ExplorerShareFailed(s.Scope, filepath.Base(path), s.UserError(err))) })
		}
		return err
	}}
}

func writeDragged(ctx context.Context, path string, read func(context.Context) ([]byte, error)) error {
	// What an earlier run left behind, which ended before its copies did.
	draggedTidy.Do(func() { _ = os.RemoveAll(draggedDir()) })
	data, err := read(ctx)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	// The other app may ask twice at once, and reads the first copy while the second is written.
	part, err := os.CreateTemp(filepath.Dir(path), ".part-*")
	if err != nil {
		return err
	}
	_, err = part.Write(data)
	if err = errors.Join(err, part.Close()); err == nil {
		err = os.Rename(part.Name(), path)
	}
	if err != nil {
		_ = os.Remove(part.Name())
		return err
	}
	time.AfterFunc(draggedKept, func() {
		// One asked for again meanwhile is newer, and has its own end.
		if f, err := os.Stat(path); err == nil && time.Since(f.ModTime()) >= draggedKept {
			_ = os.RemoveAll(filepath.Dir(path))
		}
	})
	return nil
}

// DragFileCopy is DragCopy for a file of the workspace on screen, which its computer sends. A folder and a file too large to send are not offered, and none is without a connection.
func (s *AppState) DragFileCopy(e func() protocol.FileEntry) (core.DesktopViewProps, core.IOSViewProps) {
	var at struct {
		sync.Mutex
		host, cwd, path string
	}
	return s.DragCopy(func() string {
		f, ws := e(), s.SelectedWorkspace()
		if ws == nil || f.IsDir || f.Size > protocol.MaxFileDownloadBytes || s.ConnStatus.Get() != "connected" {
			return ""
		}
		at.Lock()
		defer at.Unlock()
		at.host, at.cwd, at.path = s.ActiveHostID.Get(), ws.Cwd, f.Path
		return f.Name
	}, func(ctx context.Context) ([]byte, error) {
		at.Lock()
		host, cwd, path := at.host, at.cwd, at.path
		at.Unlock()
		// The computer the file was lifted from, also when the user turned to another one meanwhile.
		for deadline := time.Now().Add(draggedWait); ; time.Sleep(50 * time.Millisecond) {
			if cl := s.hostClient(host); cl != nil {
				return cl.DownloadFile(ctx, cwd, path)
			}
			if ctx.Err() != nil || time.Now().After(deadline) {
				return nil, errNotConnected
			}
		}
	})
}
