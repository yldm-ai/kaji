package protocol

const (
	MsgPortsListReq  = "ports.list.request"
	MsgPortsListResp = "ports.list.response"
)

type ListeningPort struct {
	Port        int    `json:"port"`
	PID         int    `json:"pid"`
	Process     string `json:"process"`
	Address     string `json:"address"`
	URL         string `json:"url"`
	Cwd         string `json:"cwd,omitempty"`
	WorkspaceID string `json:"workspaceId,omitempty"`
}

type PortsListRequest struct {
	WorkspaceID string `json:"workspaceId,omitempty"`
	Cwd         string `json:"cwd,omitempty"`
}
