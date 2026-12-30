package state

import (
	"context"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// RemoteWindowsState is the windows open on the active host, which its remote desktop brings to the front.
type RemoteWindowsState struct {
	rd   *RemoteDesktopState
	List *core.Signal[[]protocol.RemoteWindow]
	// Known says that the active host has told its windows.
	Known *core.Signal[bool]

	client *client.Client
	// asked numbers the questions: only the list that answers the last one is shown.
	asked int
	// shown numbers the windows that were asked for: only the last one moves the picture.
	shown int
}

func newRemoteWindowsState(cx *core.Scope, rd *RemoteDesktopState) *RemoteWindowsState {
	return &RemoteWindowsState{rd: rd, List: core.NewSignalFunc(cx, []protocol.RemoteWindow(nil), nil), Known: core.NewSignal(cx, false)}
}

// Load reads the list from the active host.
func (w *RemoteWindowsState) Load() {
	w.call(func(ctx context.Context, cl *client.Client) ([]protocol.RemoteWindow, error) {
		return cl.RemoteWindows(ctx)
	}, func(list []protocol.RemoteWindow, err error, last bool) {
		if err == nil && last {
			w.apply(list)
		}
	})
}

// Show brings a window to the front of its computer and into the picture. The status of the host reads the list again whenever it comes, which takes nothing from what happened here.
func (w *RemoteWindowsState) Show(win protocol.RemoteWindow) {
	w.shown++
	shown := w.shown
	w.call(func(ctx context.Context, cl *client.Client) ([]protocol.RemoteWindow, error) {
		if err := cl.ShowRemoteWindow(ctx, win.ID); err != nil {
			return nil, err
		}
		return cl.RemoteWindows(ctx)
	}, func(list []protocol.RemoteWindow, err error, last bool) {
		if shown != w.shown {
			return
		}
		if err != nil {
			w.rd.app.NotifyError(w.rd.app.UserError(err))
			w.Load()
			return
		}
		if last {
			w.apply(list)
		} else {
			// The host may have answered the later question before the window came to the front.
			w.Load()
		}
		if !w.rd.Open.GetUntracked() || w.rd.ShowsDevice() {
			return
		}
		for _, now := range list {
			// A video session names its displays in its own way, so there the user goes to another one.
			if now.Front && now.DisplayID != nil && *now.DisplayID != w.rd.DisplayID.GetUntracked() && w.rd.Video.GetUntracked() == 0 {
				w.rd.ShowDisplay(*now.DisplayID)
				return
			}
		}
		w.rd.Refit()
	})
}

func (w *RemoteWindowsState) apply(list []protocol.RemoteWindow) {
	w.List.Set(list)
	w.Known.Set(true)
}

func (w *RemoteWindowsState) call(ask func(context.Context, *client.Client) ([]protocol.RemoteWindow, error), done func(list []protocol.RemoteWindow, err error, last bool)) {
	cl := w.rd.app.Client()
	if cl != w.client {
		w.client = cl
		w.List.Set(nil)
		w.Known.Set(false)
	}
	if cl == nil || !cl.ServerInfo().Features.RemoteWindows {
		return
	}
	w.asked++
	asked := w.asked
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		list, err := ask(ctx, cl)
		w.rd.app.Scope.Post(func() {
			if w.client == cl {
				done(list, err, w.asked == asked)
			}
		})
	}()
}
