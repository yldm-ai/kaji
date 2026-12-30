package protocol

import "time"

const (
	// Network Tunnels (Tailscale Funnel / Cloudflared)
	MsgTunnelStatusReq  = "tunnel.status.request"
	MsgTunnelStatusResp = "tunnel.status.response"
	MsgTunnelStartReq   = "tunnel.start.request"
	MsgTunnelStartResp  = "tunnel.start.response"
	MsgTunnelStopReq    = "tunnel.stop.request"
	MsgTunnelStopResp   = "tunnel.stop.response"
)

type TunnelStatus struct {
	Provider  string     `json:"provider"` // "tailscale" | "cloudflared"
	Installed bool       `json:"installed"`
	Running   bool       `json:"running"`
	PublicURL string     `json:"publicUrl,omitempty"`
	LocalAddr string     `json:"localAddr,omitempty"`
	Error     string     `json:"error,omitempty"`
	StartedAt *time.Time `json:"startedAt,omitempty"`
}
