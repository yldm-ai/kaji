package protocol

import (
	"strings"
	"time"
)

// Simulators: the iOS simulators and Android emulators installed on the daemon's machine, which a client of its remote desktop may start and shut down. A running one is a device display of the remote desktop (RemoteDisplay.IsDevice).
const (
	MsgRemoteSimulatorsReq  = "remote_desktop.simulators.request"
	MsgRemoteSimulatorsResp = "remote_desktop.simulators.response"
	// MsgRemoteSimulatorSetReq starts or shuts down one. The answer comes at once and holds the list, in which it is RemoteSimulatorStarting or RemoteSimulatorStopping until it is done.
	MsgRemoteSimulatorSetReq  = "remote_desktop.simulator.set.request"
	MsgRemoteSimulatorSetResp = "remote_desktop.simulator.set.response"
)

// States of a simulator.
const (
	RemoteSimulatorOff         = "off"
	RemoteSimulatorStarting    = "starting"
	RemoteSimulatorOn          = "on"
	RemoteSimulatorStopping    = "stopping"
	RemoteSimulatorUnsupported = "unsupported"
)

// Codes of the reasons why a simulator cannot run on this host, for which a client has words in its own languages.
const (
	RemoteSimulatorNotOnMacOS = "macos"
	RemoteSimulatorNeedsLinux = "needs-linux-x86-64"
	// RemoteSimulatorNoHostLock says that /dev/full is not the host's own, as in a container.
	RemoteSimulatorNoHostLock = "no-host-lock"
	RemoteSimulatorNoProgram  = "no-program"
	RemoteSimulatorNoImage    = "no-system-image"
	RemoteSimulatorNoADB      = "no-adb"
)

// RemoteSimulator is an installed simulator or emulator.
type RemoteSimulator struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// System is the system it runs, such as "iOS 27.0" or "Android API 36".
	System string `json:"system,omitempty"`
	State  string `json:"state"`
	// Started is set while one runs that this daemon started. Any other may be in use by a person or a program.
	Started bool `json:"started,omitempty"`
	// DisplayID is the display that shows it while it runs.
	DisplayID int `json:"displayId,omitempty"`
	// Failed says why it did not start or shut down when last asked to.
	Failed string `json:"failed,omitempty"`
	// Reason explains why this option cannot run on this host when State is RemoteSimulatorUnsupported.
	Reason string `json:"reason,omitempty"`
	// ReasonCode names the reason, "" when it has no code or the daemon is older. A client that does not know the code shows Reason.
	ReasonCode string `json:"reasonCode,omitempty"`
	// WebURL is the local web UI address served while running, such as Tinydroid's --serve page.
	WebURL string `json:"webUrl,omitempty"`
	// ADBAddr is the local adb TCP endpoint when exposed, such as 127.0.0.1:5555 for Tinydroid.
	ADBAddr string `json:"adbAddr,omitempty"`
}

// RemoteSimulatorList answers both requests.
type RemoteSimulatorList struct {
	Simulators []RemoteSimulator `json:"simulators"`
}

// RemoteSimulatorSetRequest starts simulator ID or shuts it down.
type RemoteSimulatorSetRequest struct {
	ID string `json:"id"`
	On bool   `json:"on"`
	// Foreign confirms that a simulator this daemon did not start is to be shut down, which is refused without it.
	Foreign bool `json:"foreign,omitempty"`
}

const (
	// MsgRemoteDevicePressReq presses a button of a device display, without a stream of its picture.
	MsgRemoteDevicePressReq  = "remote_desktop.device.press.request"
	MsgRemoteDevicePressResp = "remote_desktop.device.press.response"
	// MsgRemoteDeviceShotReq takes a picture of a device display in its full size.
	MsgRemoteDeviceShotReq  = "remote_desktop.device.shot.request"
	MsgRemoteDeviceShotResp = "remote_desktop.device.shot.response"
	// MsgRemoteDeviceInstallReq installs an APK on an attached Android device display.
	MsgRemoteDeviceInstallReq  = "remote_desktop.device.install.request"
	MsgRemoteDeviceInstallResp = "remote_desktop.device.install.response"
	// MsgRemoteDeviceLogcatReq reads or clears logcat on an attached Android device display.
	MsgRemoteDeviceLogcatReq  = "remote_desktop.device.logcat.request"
	MsgRemoteDeviceLogcatResp = "remote_desktop.device.logcat.response"
)

// Buttons of a device.
const (
	RemoteDeviceVolumeUp   = "volume-up"
	RemoteDeviceVolumeDown = "volume-down"
	// RemoteDeviceTurn turns a simulator to the left by a quarter. Only a hand turns a real device.
	RemoteDeviceTurn = "turn"
	RemoteDeviceHome = "home"
	// RemoteDeviceBack and RemoteDeviceRecents, the list of the apps used last, are Android's.
	RemoteDeviceBack    = "back"
	RemoteDeviceRecents = "recents"
	// RemoteDevicePower turns the screen off, which locks the device, or on again.
	RemoteDevicePower = "power"
	// RemoteDeviceShake shakes an iOS simulator, for apps that listen for it.
	RemoteDeviceShake = "shake"
)

// RemoteDeviceButtons are all buttons; RemoteDisplay.Buttons holds those of one device.
var RemoteDeviceButtons = []string{RemoteDeviceHome, RemoteDeviceBack, RemoteDeviceRecents, RemoteDevicePower, RemoteDeviceVolumeUp, RemoteDeviceVolumeDown, RemoteDeviceTurn, RemoteDeviceShake}

// RemoteDevicePressRequest presses Button of the device display DisplayID.
type RemoteDevicePressRequest struct {
	DisplayID int    `json:"displayId"`
	Button    string `json:"button"`
}

// RemoteDeviceShotRequest asks for a picture of the device display DisplayID.
type RemoteDeviceShotRequest struct {
	DisplayID int `json:"displayId"`
}

// RemoteDeviceShot is a picture of a device: a PNG, or a JPEG when the PNG is too large for one message.
type RemoteDeviceShot struct {
	MIMEType string `json:"mimeType"`
	Data     []byte `json:"data"`
}

// RemoteDeviceInstallRequest installs an APK on an attached Android device display.
// Give APKPath (a file on the daemon's machine) or APKData (the APK bytes, for clients on another computer).
type RemoteDeviceInstallRequest struct {
	DisplayID int    `json:"displayId"`
	APKPath   string `json:"apkPath,omitempty"`
	APKData   []byte `json:"apkData,omitempty"`
	FileName  string `json:"fileName,omitempty"`
	// Replace passes -r to adb install so an already installed debug build is updated in place.
	Replace bool `json:"replace,omitempty"`
}

// RemoteDeviceInstallResponse holds adb install's output.
type RemoteDeviceInstallResponse struct {
	Output string `json:"output,omitempty"`
}

// RemoteDeviceLogcatRequest dumps or clears logcat from an attached Android device display.
type RemoteDeviceLogcatRequest struct {
	DisplayID int `json:"displayId"`
	// Package limits the dump to one debuggable app package.
	Package string `json:"package,omitempty"`
	// Lines caps the tail lines returned (default 200, max 2000).
	Lines int `json:"lines,omitempty"`
	// Filter is an optional adb logcat filter spec, such as "*:W" or "MyTag:D *:S".
	Filter string `json:"filter,omitempty"`
	// Clear clears the logcat buffer instead of dumping it.
	Clear bool `json:"clear,omitempty"`
}

// RemoteDeviceLogcatResponse holds the logcat output.
type RemoteDeviceLogcatResponse struct {
	Output string `json:"output"`
}

// FileName is a name for the picture of the device called name, taken at at.
func (s RemoteDeviceShot) FileName(name string, at time.Time) string {
	name = strings.Map(func(r rune) rune {
		if r < ' ' || strings.ContainsRune(`/\:*?"<>|`, r) {
			return '-'
		}
		return r
	}, name)
	ext := ".png"
	if s.MIMEType == "image/jpeg" {
		ext = ".jpg"
	}
	return name + " " + at.Format("2006-01-02 15.04.05") + ext
}
