package state

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

const (
	// StudioURL opens an installed Kaji Studio. It carries no workspace or credentials.
	StudioURL = "kaji-studio://open"
	// StudioPage has the files of Kaji Studio.
	StudioPage = "https://github.com/yldm-ai/kaji/releases/tag/studio-feed"
)

// StudioAppState opens Kaji Studio, an app of its own.
type StudioAppState struct {
	app *AppState
	cx  *core.Scope

	// Missing shows the dialog that says where to get it, after nothing on this computer opened StudioURL.
	Missing *core.Signal[bool]
}

func newStudioAppState(cx *core.Scope, app *AppState) *StudioAppState {
	return &StudioAppState{app: app, cx: cx, Missing: core.NewSignal(cx, false)}
}

// Launch opens Kaji Studio, or says where to get it.
func (s *StudioAppState) Launch() {
	s.cx.OpenURL(StudioURL, func(opened bool) { s.Missing.Set(!opened) })
}

// Released reports whether Kaji Studio has files for this system (tracked). It has none for Linux yet.
func (s *StudioAppState) Released() bool { return s.cx.Env().OS() != core.OSLinux }

// OpenPage shows the files of Kaji Studio in the browser.
func (s *StudioAppState) OpenPage() {
	s.Missing.Set(false)
	s.cx.OpenURL(StudioPage, func(opened bool) {
		if !opened {
			s.app.NotifyError(locales.StudioPageFailed(s.cx, StudioPage))
		}
	})
}
