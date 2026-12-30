package protocol

const (
	MsgWorkspaceEnvGetReq  = "workspace.env.get.request"
	MsgWorkspaceEnvGetResp = "workspace.env.get.response"
	MsgWorkspaceEnvSetReq  = "workspace.env.set.request"
	MsgWorkspaceEnvSetResp = "workspace.env.set.response"
)

type WorkspaceEnvRequest struct {
	WorkspaceID string            `json:"workspaceId"`
	Env         map[string]string `json:"env,omitempty"`
	SyncDotEnv  bool              `json:"syncDotEnv,omitempty"`
	// Names limits a change to these variables: one that Env has gets its value, any other is removed, and what else was set stays. Older daemons ignore it and make the variables exactly Env, so Env still has to hold them all.
	Names []string `json:"names,omitempty"`
}

type WorkspaceEnvResponse struct {
	WorkspaceID string            `json:"workspaceId"`
	Env         map[string]string `json:"env"`
	DotEnvPath  string            `json:"dotEnvPath,omitempty"`
	// DotEnvError says why Env lacks the variables of a .env file that is there but could not be read.
	DotEnvError string `json:"dotEnvError,omitempty"`
	// Unused names the variables of .env that terminals, scripts and other processes do not get, because they steer programs, such as PATH: the user sets those in Kaji, a repository cannot.
	Unused []string `json:"unused,omitempty"`
	// Secrets names the secrets in effect for the workspace, which processes get over Env; never their values.
	Secrets []SecretInfo `json:"secrets,omitempty"`
}
