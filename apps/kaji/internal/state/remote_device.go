package state

import (
	"context"
	"slices"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// deviceTimeout is how long a button or a picture of a device may take: a busy simulator is slow.
const deviceTimeout = 30 * time.Second

// HasDeviceButtons reports whether the view shows a device whose buttons the active host can press.
func (r *RemoteDesktopState) HasDeviceButtons() bool {
	cl := r.app.Client()
	return cl != nil && cl.ServerInfo().Features.RemoteDeviceButtons && protocol.RemoteDisplay{ID: r.DisplayID.Get()}.IsDevice()
}

// HasDeviceButton reports whether the device shown has button, such as protocol.RemoteDeviceHome.
func (r *RemoteDesktopState) HasDeviceButton(button string) bool {
	id := r.DisplayID.Get()
	return slices.ContainsFunc(r.Devices(), func(d protocol.RemoteDisplay) bool { return d.ID == id && slices.Contains(d.Buttons, button) })
}

// PressDevice presses a button of the device shown, such as protocol.RemoteDeviceVolumeUp.
func (r *RemoteDesktopState) PressDevice(button string) {
	id := r.DisplayID.GetUntracked()
	r.askDevice(func(ctx context.Context, cl *client.Client) (func(), error) {
		return nil, cl.PressRemoteDevice(ctx, id, button)
	})
}

// SaveDeviceShot saves a picture of the device shown on this device.
func (r *RemoteDesktopState) SaveDeviceShot() {
	id := r.DisplayID.GetUntracked()
	name := "Screenshot"
	if st := r.Status.GetUntracked(); st != nil {
		if i := slices.IndexFunc(st.Displays, func(d protocol.RemoteDisplay) bool { return d.ID == id }); i >= 0 && st.Displays[i].Name != "" {
			name = st.Displays[i].Name
		}
	}
	r.askDevice(func(ctx context.Context, cl *client.Client) (func(), error) {
		shot, err := cl.RemoteDeviceShot(ctx, id)
		return func() { r.app.SaveHere(shot.FileName(name, time.Now()), shot.Data) }, err
	})
}

// askDevice asks the active host in the background and runs what ask returns on the app's goroutine, or says what went wrong.
func (r *RemoteDesktopState) askDevice(ask func(context.Context, *client.Client) (func(), error)) {
	cl := r.app.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), deviceTimeout)
		defer cancel()
		then, err := ask(ctx, cl)
		r.app.Scope.Post(func() {
			switch {
			case err != nil:
				r.app.NotifyError(err.Error())
			case then != nil:
				then()
			}
		})
	}()
}
