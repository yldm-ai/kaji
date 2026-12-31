package protocol

import "time"

const (
	MsgPushRegisterReq    = "push.register.request"
	MsgPushRegisterResp   = "push.register.response"
	MsgPushUnregisterReq  = "push.unregister.request"
	MsgPushUnregisterResp = "push.unregister.response"
	MsgPushListReq        = "push.list.request"
	MsgPushListResp       = "push.list.response"
	MsgPushTestReq        = "push.test.request"
	MsgPushTestResp       = "push.test.response"
)

// PushTestResult says how many devices took a test push, and which did not.
type PushTestResult struct {
	Sent int `json:"sent"`
	// Failed is left out by daemons that only count.
	Failed []PushFailure `json:"failed,omitempty"`
}

// PushFailure is a device that did not take a push. Name is what it is called, the host of its address, or its kind, and never its token.
type PushFailure struct {
	Name     string `json:"name"`
	Platform string `json:"platform,omitempty"`
	Reason   string `json:"reason"`
}

type PushDevice struct {
	Token        string    `json:"token"`
	Platform     string    `json:"platform"` // "ios" | "android" | "macos" | "web" | "webhook"
	DeviceName   string    `json:"deviceName,omitempty"`
	EndpointURL  string    `json:"endpointUrl,omitempty"`
	RegisteredAt time.Time `json:"registeredAt"`
	// RegisteredBy is the principal that registered the device last. The daemon sets it, and tells it only to those who may manage it. It is empty where that is not known, as for a session that another computer passed on.
	RegisteredBy string `json:"registeredBy,omitempty"`
	// Preferences filters which attention pushes reach this device; nil means the defaults.
	Preferences *NotificationPreferences `json:"preferences,omitempty"`
}
