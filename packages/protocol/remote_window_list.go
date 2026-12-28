package protocol

// The windows open on the daemon's machine, which a client of its remote desktop lists and brings to the front, as a small screen has no room for its Dock or taskbar.
const (
	MsgRemoteWindowsReq     = "remote_desktop.windows.request"
	MsgRemoteWindowsResp    = "remote_desktop.windows.response"
	MsgRemoteWindowFrontReq = "remote_desktop.window.front.request"
	// MsgRemoteWindowFrontResp carries no data.
	MsgRemoteWindowFrontResp = "remote_desktop.window.front.response"
)

// RemoteWindow is an open window, or an app whose windows cannot be told apart, such as one with all of them on another desktop.
type RemoteWindow struct {
	// ID names it in a RemoteWindowFrontRequest.
	ID  string `json:"id"`
	App string `json:"app"`
	// Title is empty for an app as a whole and for a window without one.
	Title string `json:"title,omitempty"`
	// DisplayID is the display its middle is on, 0 for the primary one or when it is on none.
	DisplayID int `json:"displayId,omitempty"`
	// Front is the window that gets the keyboard.
	Front     bool `json:"front,omitempty"`
	Minimized bool `json:"minimized,omitempty"`
}

// RemoteWindowList has the windows that were in front last first.
type RemoteWindowList struct {
	Windows []RemoteWindow `json:"windows"`
}

// RemoteWindowFrontRequest brings a window of the last list to the front.
type RemoteWindowFrontRequest struct {
	ID string `json:"id"`
}
