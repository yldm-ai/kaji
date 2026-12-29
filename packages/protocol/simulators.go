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
	RemoteSimulatorOff      = "off"
	RemoteSimulatorStarting = "starting"
	RemoteSimulatorOn       = "on"
	RemoteSimulatorStopping = "stopping"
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
