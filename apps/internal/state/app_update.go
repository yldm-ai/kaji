package state

import (
	"log/slog"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/updater"
	"github.com/yldm-ai/kaji/apps/internal/locales"
)

// The app updates itself as a computer of the fleet does: NSGo finds, downloads and checks a new version, and the app restarts into it once nobody is at the computer and nothing runs in its windows. Sessions and terminals run in the daemon, which goes on meanwhile. An AppUpdater brings the old version back when the new one does not work.

// AppUpdater keeps the running version of the app until the next one works (package appupdate).
type AppUpdater interface {
	// Prepare keeps the running version, before to takes its place. It reads and writes the disk.
	Prepare(to string) error
	// Watch has the old version put back unless the new one confirms, once this process ended.
	Watch() error
	// Confirm says that the running version works.
	Confirm() error
	// Failed reports whether a version was installed before and did not work.
	Failed(version string) bool
	// Tell returns, once, how the last update ended. failed is empty for one that worked.
	Tell() (from, to, failed string, ok bool)
}

const (
	// appUpdateAway is how long nobody may have touched the computer before the app restarts by itself.
	appUpdateAway = 5 * time.Minute
	// appUpdateLook is how often it looks whether it can.
	appUpdateLook = 30 * time.Second
	// appUpdateCheck is how often it asks NSGo to check, which does so once updates.interval of the client's nsgo.yaml has passed.
	appUpdateCheck = 5 * time.Minute
	// appUpdateRetry is how long it waits after an update that could not be installed.
	appUpdateRetry = time.Hour
	// appUpdateWorks is how long a new version runs before it counts as one that works.
	appUpdateWorks = 20 * time.Second
	// appUpdateQuit is how long a restart may take before it counts as one that somebody took back.
	appUpdateQuit = 2 * time.Minute
)

// AppUpdatePhase is how far an update of the app is.
type AppUpdatePhase string

const (
	AppUpdateNone       AppUpdatePhase = ""
	AppUpdateReady      AppUpdatePhase = "ready"
	AppUpdateInstalling AppUpdatePhase = "installing"
	// AppUpdateFailed is a version that was put back or could not be installed.
	AppUpdateFailed AppUpdatePhase = "failed"
)

// AppUpdate is the version the app goes to, or could not go to.
type AppUpdate struct {
	Phase AppUpdatePhase
	To    string
}

// AppUpdateState is the update of the app itself.
type AppUpdateState struct {
	app     *AppState
	updates AppUpdater
	// Current is what the sidebar and the settings show.
	Current *core.Signal[AppUpdate]
	// preparing is the version whose predecessor is being kept.
	preparing string
	notBefore time.Time
	// Idle returns how long nobody touched the computer. Tests replace it.
	Idle func() time.Duration
	// windows are the further windows of the app, which a restart ends as well.
	windows []*AppState
	// typed says for each field with text that nothing but its form keeps whether there is some.
	typed map[*byte]func() bool
}

func newAppUpdateState(s *AppState) *AppUpdateState {
	return &AppUpdateState{app: s, updates: s.opts.AppUpdates, Current: core.NewSignal(s.Scope, AppUpdate{}), Idle: func() time.Duration {
		if s.presence == nil {
			return 0
		}
		return time.Since(s.presence.heartbeat().LastActivityAt)
	}}
}

// Watch follows the updates of the app under cx, the scope of its main window. Without an AppUpdater NSGo installs them when the app quits.
func (u *AppUpdateState) Watch(cx *core.Scope) {
	// By itself NSGo checks only as the app starts and as the user comes back to it, and a window can stay open for days.
	var check func()
	check = func() {
		updater.CheckDaily(cx)
		cx.AfterFunc(appUpdateCheck, check)
	}
	cx.AfterFunc(appUpdateCheck, check)
	if u.updates == nil {
		return
	}
	// Before confirming, which records an end of its own.
	u.tell()
	confirm := func() {
		if err := u.updates.Confirm(); err != nil {
			slog.Warn("the update of the app could not be confirmed", "error", err)
		}
	}
	cx.AfterFunc(appUpdateWorks, func() {
		confirm()
		u.tell()
	})
	cx.OnQuitRequest(func(*core.QuitRequest) {
		// Whoever quits the app has seen that it works.
		confirm()
		// NSGo installs what it downloaded as the app quits, also a version that was put back.
		if up, _, ok := core.StagedUpdate(cx); ok && u.updates.Failed(up.Version) {
			core.InstallStagedUpdateOnQuit(cx, nil)
		}
	})
	cx.Effect(func() {
		if updater.Status(cx).Phase != updater.PhaseReady {
			return
		}
		cx.Untrack(u.ready)
	})
	var look func()
	look = func() {
		u.consider()
		cx.AfterFunc(appUpdateLook, look)
	}
	cx.AfterFunc(appUpdateLook, look)
}

// tell says how the last update ended.
func (u *AppUpdateState) tell() {
	_, to, failed, ok := u.updates.Tell()
	switch {
	case !ok:
	case failed != "":
		slog.Warn("the app went back to its last version", "update", to, "reason", failed)
		u.Current.Set(AppUpdate{Phase: AppUpdateFailed, To: to})
	default:
		u.app.NotifyInfo(locales.AppUpdateDone(u.app.Scope, core.App().Name, to))
	}
}

// ready keeps the running version once a downloaded one waits.
func (u *AppUpdateState) ready() {
	cx := u.app.Scope
	up, _, ok := core.StagedUpdate(cx)
	if !ok || u.updates.Failed(up.Version) || u.preparing == up.Version {
		return
	}
	to := up.Version
	u.preparing = to
	// Whatever was ready before is not what an install would take now.
	u.Current.Set(AppUpdate{})
	go func() {
		err := u.updates.Prepare(to)
		cx.Post(func() {
			if err != nil {
				// NSGo still installs it when the app quits.
				slog.Warn("the app does not update by itself", "update", to, "error", err)
				u.preparing = ""
				return
			}
			if up, _, ok := core.StagedUpdate(cx); ok && up.Version == to {
				u.Current.Set(AppUpdate{Phase: AppUpdateReady, To: to})
			}
		})
	}()
}

// consider restarts into an update that is ready while nobody would notice.
func (u *AppUpdateState) consider() {
	cx := u.app.Scope
	cx.Untrack(func() {
		if u.Current.Get().Phase != AppUpdateReady || time.Now().Before(u.notBefore) || u.Idle() < appUpdateAway || u.InUse() {
			return
		}
		if st := updater.Status(cx); st.AutomaticChecks && st.AutomaticDownloads {
			u.Install()
		}
	})
}

// follow makes a restart wait for what w has, another window of the app, until it closes.
func (u *AppUpdateState) follow(w *AppState) {
	u.windows = append(u.windows, w)
	w.Scope.Cleanup(func() {
		u.windows = slices.DeleteFunc(u.windows, func(o *AppState) bool { return o == w })
	})
}

// Typed makes a restart wait while unsaved reports text that was typed into a form and is kept nowhere else, until forget.
func (u *AppUpdateState) Typed(unsaved func() bool) (forget func()) {
	if u.typed == nil {
		u.typed = map[*byte]func() bool{}
	}
	key := new(byte)
	u.typed[key] = unsaved
	return func() { delete(u.typed, key) }
}

// InUse reports whether a restart would end something that only the windows of the app have: a call, dictation, a remote screen, an agent in the browser, an exchange of the daemon, or work that is not saved. What the daemon runs goes on without them.
func (u *AppUpdateState) InUse() bool {
	return u.app.inUse() || slices.ContainsFunc(u.windows, (*AppState).inUse)
}

func (s *AppState) inUse() bool {
	for _, unsaved := range s.AppUpdate.typed {
		if unsaved() {
			return true
		}
	}
	if up := s.Lifecycle.Updates.Current.Get().Phase; up == UpdatePreparing || up == UpdateReplacing {
		// The app gives a daemon up that is just starting, and the old one has ended by then.
		return true
	}
	switch {
	case s.Call.SessionID.Get() != "" || s.Call.Opening.Get() != "":
		return true
	case s.Speech.Phase.Get() != VoicePhaseIdle && s.Speech.Phase.Get() != "":
		return true
	case s.RemoteDesktop.Open.Get() || len(s.RemoteDesktop.ControlledBy()) > 0:
		return true
	case s.Browser.Downloading():
		return true
	case s.Cloudflare.Unsaved() || len(s.Chat.uploads.Get()) > 0 || s.Home.Uploading():
		return true
	}
	for session := range s.Browser.uses.Get() {
		if s.Browser.inTurn(session) {
			return true
		}
	}
	for _, f := range s.OpenFiles.Get() {
		if f.Dirty() {
			return true
		}
	}
	return false
}

// Install restarts into the update that is ready. The daemon keeps running, and the new version connects to it again.
func (u *AppUpdateState) Install() {
	s := u.app
	up := u.Current.GetUntracked()
	if up.Phase != AppUpdateReady {
		return
	}
	// The watcher takes the version it was told about for the one that has to start.
	if staged, _, ok := core.StagedUpdate(s.Scope); !ok || staged.Version != up.To {
		u.Current.Set(AppUpdate{})
		return
	}
	u.Current.Set(AppUpdate{Phase: AppUpdateInstalling, To: up.To})
	updater.Install(s.Scope, func(err error) {
		if err != nil {
			slog.Warn("the update of the app could not be installed", "update", up.To, "error", err)
			u.later(up)
			return
		}
		// NSGo asks for the restart right after this.
		if err := u.updates.Watch(); err != nil {
			slog.Warn("nothing watches the update of the app", "update", up.To, "error", err)
		}
		s.keepDaemonForRestart(true)
		s.Scope.AfterFunc(appUpdateQuit, func() {
			// Still here, so something held the restart back. NSGo has handed the update over and installs it at the next quit; the next check offers it again.
			s.keepDaemonForRestart(false)
			u.preparing = ""
			u.later(AppUpdate{})
		})
	})
}

func (u *AppUpdateState) later(up AppUpdate) {
	u.notBefore = time.Now().Add(appUpdateRetry)
	u.Current.Set(up)
}

// Dismiss takes the note about a failed update away.
func (u *AppUpdateState) Dismiss() {
	if u.Current.GetUntracked().Phase == AppUpdateFailed {
		u.Current.Set(AppUpdate{})
	}
}

// keepDaemonForRestart leaves the local daemon running when the app ends now.
func (s *AppState) keepDaemonForRestart(on bool) {
	s.Lifecycle.setRestarting(on)
	keep, _, _ := s.Lifecycle.prefs()
	s.localHandle().SetKeepRunning(keep)
}
