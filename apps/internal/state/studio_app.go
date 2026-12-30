package state

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/system/studioapp"
)

// StudioAppPhase is how far getting Kaji Studio is.
type StudioAppPhase string

const (
	StudioAppOffered     StudioAppPhase = ""
	StudioAppDownloading StudioAppPhase = "downloading"
	// StudioAppInstalling has the disk image open, and the user finishes there.
	StudioAppInstalling StudioAppPhase = "installing"
	// StudioAppNone is a computer that Kaji Studio has no release for.
	StudioAppNone   StudioAppPhase = "none"
	StudioAppFailed StudioAppPhase = "failed"
)

// StudioAppState opens Kaji Studio, an app of its own, and gets it for a computer that does not have it.
type StudioAppState struct {
	app *AppState
	cx  *core.Scope
	// ctx lasts as long as the app. The scope's own context in a button's handler ends with that button, which goes away as the download starts.
	ctx context.Context

	// Open shows the dialog that offers Kaji Studio.
	Open  *core.Signal[bool]
	Phase *core.Signal[StudioAppPhase]
	// Loaded and Total are the bytes of the download.
	Loaded, Total *core.Signal[int64]
	Err           *core.Signal[string]

	// Download gets the disk image; tests replace it.
	Download func(ctx context.Context, home string, progress func(loaded, total int64)) (path string, err error)
	stop     context.CancelFunc
	// ended is closed when the last download has let go of its files.
	ended chan struct{}
}

func newStudioAppState(cx *core.Scope, app *AppState) *StudioAppState {
	return &StudioAppState{
		app: app, cx: cx, ctx: cx.Context(),
		Open:   core.NewSignal(cx, false),
		Phase:  core.NewSignal(cx, StudioAppOffered),
		Loaded: core.NewSignal(cx, int64(0)),
		Total:  core.NewSignal(cx, int64(0)),
		Err:    core.NewSignal(cx, ""),
		Download: func(ctx context.Context, home string, progress func(loaded, total int64)) (path string, err error) {
			return studioapp.Download(ctx, home, app.opts.StudioKey, progress)
		},
	}
}

// Launch opens Kaji Studio, or offers it when it is not on this computer.
func (s *StudioAppState) Launch() {
	s.cx.OpenURL(studioapp.URL, func(opened bool) {
		if !opened {
			s.Open.Set(true)
			return
		}
		s.Open.Set(false)
		if s.Phase.GetUntracked() == StudioAppInstalling {
			s.Phase.Set(StudioAppOffered)
			go studioapp.Clean(s.app.DaemonHome())
		}
	})
}

// Get downloads Kaji Studio and opens its disk image.
func (s *StudioAppState) Get() {
	if s.Phase.GetUntracked() == StudioAppDownloading {
		return
	}
	home := s.app.DaemonHome()
	ctx, cancel := context.WithCancel(s.ctx)
	s.stop = cancel
	s.Loaded.Set(0)
	s.Total.Set(0)
	s.Err.Set("")
	s.Phase.Set(StudioAppDownloading)
	var told time.Time
	progress := func(loaded, total int64) {
		now := time.Now()
		if loaded < total && now.Sub(told) < 100*time.Millisecond {
			return
		}
		told = now
		s.cx.Post(func() {
			s.Loaded.Set(loaded)
			s.Total.Set(total)
		})
	}
	before, ended := s.ended, make(chan struct{})
	s.ended = ended
	go func() {
		defer close(ended)
		if before != nil {
			<-before
		}
		path, err := s.Download(ctx, home, progress)
		s.cx.Post(func() {
			defer cancel()
			switch {
			case ctx.Err() != nil:
				return
			case errors.Is(err, studioapp.ErrNone):
				s.Phase.Set(StudioAppNone)
			case err != nil:
				s.fail(err)
			default:
				s.install(path)
			}
		})
	}()
}

func (s *StudioAppState) install(path string) {
	s.cx.OpenFile(core.SharedFile{Path: path}, func(opened bool, err error) {
		switch {
		case err != nil:
			s.fail(err)
		case !opened:
			s.fail(errors.New(locales.StudioAppNoInstaller(s.cx)))
		default:
			s.Phase.Set(StudioAppInstalling)
		}
	})
}

func (s *StudioAppState) fail(err error) {
	slog.Warn("Getting Kaji Studio", "error", err)
	s.Err.Set(err.Error())
	s.Phase.Set(StudioAppFailed)
	s.Open.Set(true)
}

// Close puts the dialog away and stops a download, which goes on where it stopped the next time.
func (s *StudioAppState) Close() {
	s.Open.Set(false)
	if s.stop != nil {
		s.stop()
		s.stop = nil
	}
	if s.Phase.GetUntracked() != StudioAppInstalling {
		s.Phase.Set(StudioAppOffered)
	}
}

// OpenPage shows the files of Kaji Studio in the browser.
func (s *StudioAppState) OpenPage() {
	s.cx.OpenURL(studioapp.Page, func(opened bool) {
		if !opened {
			s.app.NotifyError(locales.StudioPageFailed(s.cx, studioapp.Page))
		}
	})
}
