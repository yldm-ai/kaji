package remotedesktop

import (
	"errors"
	"fmt"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// AppNotAllowedError stops a session's step in an app that the user has not allowed it to use yet. Nothing of the step was done.
type AppNotAllowedError struct{ App App }

func (e *AppNotAllowedError) Error() string {
	return e.App.Name + " is not allowed for this session on this computer"
}

var (
	errAppsUnknown = errors.New("Kaji cannot tell the apps of this computer apart, and its settings let sessions use only the apps the user allowed; the user can change that there")
	errNoAppThere  = errors.New("Kaji cannot tell which app this would go to, and the user has to allow each app; take a computer_screenshot and try another place")
)

func (a App) offLimits() error {
	return fmt.Errorf("%s is off limits for sessions; ask the user to do this step", a.Name)
}

// ID is what the user's list of allowed apps knows a by: the bundle ID, or the name of a program without one.
func (a App) ID() string {
	if a.BundleID != "" {
		return a.BundleID
	}
	return a.Name
}

// asksForApps reports whether the user has to allow each app for a.
func (s *Service) asksForApps() bool { return s.opts.AppAllowed != nil && s.opts.AsksForApps() }

// allowApp refuses app while the user has to allow each one and has not allowed this one for a.
func (s *Service) allowApp(a Controller, app App) error {
	switch {
	case !s.asksForApps():
		return nil
	case app.private():
		return app.offLimits()
	case !s.opts.AppAllowed(a, app):
		return &AppNotAllowedError{App: app}
	}
	return nil
}

// allowInput is allowApp for the apps that ins would go to on display d: the one under the pointer, or the one in front for keys.
func (s *Service) allowInput(a Controller, d protocol.RemoteDisplay, ins []protocol.RemoteDesktopInput) error {
	if d.IsDevice() || !s.asksForApps() {
		return nil
	}
	b, ok := s.opts.Backend.(ControlsBackend)
	if !ok {
		return errAppsUnknown
	}
	if err := s.inputGranted(); err != nil {
		return err
	}
	for _, in := range ins {
		app, found := App{}, false
		if in.Kind == protocol.RemoteInputKey || in.Kind == protocol.RemoteInputText {
			app, found = b.FrontApp()
		} else {
			app, found = b.AppAt(pointOn(d, in))
		}
		if !found {
			return errNoAppThere
		}
		if err := s.allowApp(a, app); err != nil {
			return err
		}
	}
	return nil
}

// BringForward puts app in front again when another one is there now, such as Kaji, where the user just allowed app.
func (s *Service) BringForward(app App) {
	b, ok := s.opts.Backend.(ControlsBackend)
	if !ok {
		return
	}
	s.sessionMu.Lock()
	defer s.sessionMu.Unlock()
	if front, ok := b.FrontApp(); !ok || front.PID != app.PID {
		b.Activate(app)
	}
}
