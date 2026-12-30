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

type PushDevice struct {
	Token        string    `json:"token"`
	Platform     string    `json:"platform"` // "ios" | "android" | "macos" | "web" | "webhook"
	DeviceName   string    `json:"deviceName,omitempty"`
	EndpointURL  string    `json:"endpointUrl,omitempty"`
	RegisteredAt time.Time `json:"registeredAt"`
	// Preferences filters which attention pushes reach this device; nil means the defaults.
	Preferences *NotificationPreferences `json:"preferences,omitempty"`
}
