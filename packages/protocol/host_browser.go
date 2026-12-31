package protocol

// The browser that a host runs by itself while no app shows web pages for its sessions (DaemonConfig.BrowserOnHost).
const (
	MsgHostBrowserStatusReq  = "browser.on_host.status.request"
	MsgHostBrowserStatusResp = "browser.on_host.status.response"
)

// HostBrowserStatus is what a host can say about its own browser.
type HostBrowserStatus struct {
	// Path is the program it starts, and Problem says why there is none.
	Path    string `json:"path,omitempty"`
	Problem string `json:"problem,omitempty"`
	Running bool   `json:"running"`
}
