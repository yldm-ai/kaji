package state

import (
	"context"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// deviceTimeout is how long a button or a picture of a device may take: a busy simulator is slow.
	deviceTimeout = 30 * time.Second
	// adbInstallTimeout bounds APK installation over adb.
	adbInstallTimeout = 2 * time.Minute
	// maxDeviceUploadAPKBytes caps inline APK bytes uploaded from a remote client over the RPC socket.
	maxDeviceUploadAPKBytes = 10 << 20
)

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

// HasDeviceADB reports whether the device shown supports adb install and logcat.
func (r *RemoteDesktopState) HasDeviceADB() bool {
	cl := r.app.Client()
	if cl == nil || !cl.ServerInfo().Features.RemoteDeviceADB {
		return false
	}
	id := r.DisplayID.Get()
	return slices.ContainsFunc(r.Devices(), func(d protocol.RemoteDisplay) bool { return d.ID == id && d.ADB })
}

// ActiveDeviceWebURL returns the web UI URL of the currently shown device when it exposes one (such as Tinydroid --serve) that opens on this computer.
func (r *RemoteDesktopState) ActiveDeviceWebURL() string {
	if sim, ok := r.Simulators.ForDisplay(r.DisplayID.Get()); ok {
		return r.Simulators.WebURL(sim)
	}
	return ""
}

// NotifyCopiedWebURL notifies the user that the device web UI URL was copied.
func (r *RemoteDesktopState) NotifyCopiedWebURL(url string) {
	r.app.NotifyInfo(locales.RemoteDeviceWebUICopied(r.app.Scope, url))
}

// NotifyDeviceError surfaces a device action error in the app toast.
func (r *RemoteDesktopState) NotifyDeviceError(msg string) {
	r.app.NotifyError(msg)
}

// InstallDeviceAPK installs a debuggable APK onto the currently shown Android/Tinydroid device.
func (r *RemoteDesktopState) InstallDeviceAPK(file core.File) {
	cl := r.app.askedClient()
	if cl == nil {
		return
	}
	id := r.DisplayID.GetUntracked()
	_, _, remote := r.app.ActiveHostLocation()
	name := file.Name
	if name == "" {
		name = "app.apk"
	}
	go func() {
		defer func() {
			if file.Temporary && file.Path != "" {
				_ = os.Remove(file.Path)
			}
		}()
		req := protocol.RemoteDeviceInstallRequest{
			DisplayID: id,
			FileName:  name,
			Replace:   true,
		}
		if !remote && file.Path != "" && !file.Temporary {
			req.APKPath = file.Path
		} else {
			rc, err := file.Open()
			if err != nil {
				r.app.Scope.Post(func() { r.app.NotifyError(err.Error()) })
				return
			}
			data, err := io.ReadAll(io.LimitReader(rc, maxDeviceUploadAPKBytes+1))
			_ = rc.Close()
			if err != nil {
				r.app.Scope.Post(func() { r.app.NotifyError(err.Error()) })
				return
			}
			if len(data) > maxDeviceUploadAPKBytes {
				r.app.Scope.Post(func() {
					r.app.NotifyError(fmt.Sprintf("APK exceeds %d MB upload limit; install from the host with kaji simulator install", maxDeviceUploadAPKBytes>>20))
				})
				return
			}
			req.APKData = data
		}
		ctx, cancel := context.WithTimeout(context.Background(), adbInstallTimeout)
		defer cancel()
		resp, err := cl.InstallRemoteDeviceAPK(ctx, req)
		r.app.Scope.Post(func() {
			if err != nil {
				r.app.NotifyError(r.app.UserError(err))
				return
			}
			if resp.Output != "" {
				r.app.NotifyInfo(locales.RemoteDeviceInstalled(r.app.Scope, name) + " (" + resp.Output + ")")
				return
			}
			r.app.NotifyInfo(locales.RemoteDeviceInstalled(r.app.Scope, name))
		})
	}()
}

// OpenLogcat opens the logcat viewer dialog for the currently shown Android/Tinydroid device and loads recent logs.
func (r *RemoteDesktopState) OpenLogcat() {
	r.LogcatOpen.Set(true)
	r.LogcatError.Set("")
	// What is left there can be of another device.
	r.LogcatOutput.Set("")
	r.RefreshLogcat()
}

// RefreshLogcat fetches recent adb logcat lines for the currently shown device (optionally filtered to a debuggable package).
func (r *RemoteDesktopState) RefreshLogcat() {
	cl := r.app.Client()
	if cl == nil {
		return
	}
	id := r.DisplayID.GetUntracked()
	pkg := strings.TrimSpace(r.LogcatPackage.GetUntracked())
	r.LogcatLoading.Set(true)
	r.LogcatError.Set("")
	r.logcatAsked++
	asked := r.logcatAsked
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), deviceTimeout)
		defer cancel()
		resp, err := cl.RemoteDeviceLogcat(ctx, protocol.RemoteDeviceLogcatRequest{
			DisplayID: id,
			Package:   pkg,
			Lines:     200,
		})
		r.app.Scope.Post(func() {
			// The dialog can show another device by now.
			if r.logcatAsked != asked {
				return
			}
			r.LogcatLoading.Set(false)
			if err != nil {
				r.LogcatError.Set(r.app.UserError(err))
				return
			}
			r.LogcatOutput.Set(resp.Output)
		})
	}()
}

// ClearLogcat clears the device's adb logcat buffer.
func (r *RemoteDesktopState) ClearLogcat() {
	id := r.DisplayID.GetUntracked()
	r.askDevice(func(ctx context.Context, cl *client.Client) (func(), error) {
		_, err := cl.RemoteDeviceLogcat(ctx, protocol.RemoteDeviceLogcatRequest{DisplayID: id, Clear: true})
		return func() {
			r.LogcatOutput.Set("")
			r.LogcatError.Set("")
			r.app.NotifyInfo(locales.RemoteDeviceLogcatCleared(r.app.Scope))
		}, err
	})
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
				r.app.NotifyError(r.app.UserError(err))
			case then != nil:
				then()
			}
		})
	}()
}
