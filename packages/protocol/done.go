package protocol

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
)

// The done mark of a workspace. The daemon that owns the workspace keeps it, so that every connected device shows the same workspaces as done.
const (
	MsgWorkspaceDoneSetReq  = "workspace.done.set.request"
	MsgWorkspaceDoneSetResp = "workspace.done.set.response"
)

// WorkspaceDoneRequest marks a workspace as done at Stamp, or as not done when Stamp is empty.
type WorkspaceDoneRequest struct {
	WorkspaceID string `json:"workspaceId"`
	Stamp       string `json:"stamp,omitempty"`
}

// Check reports what is wrong with the request.
func (r WorkspaceDoneRequest) Check() error {
	if r.Stamp == "" {
		return nil
	}
	if sum, err := hex.DecodeString(r.Stamp); err != nil || len(sum) != sha256.Size || hex.EncodeToString(sum) != r.Stamp {
		return errors.New("stamp is not one of a workspace's sessions")
	}
	return nil
}

// DonePosition is where a settled session stands. Apps of different versions compare stamps made of it, so its fields and their names stay as they are.
type DonePosition struct {
	Epoch    int
	Sequence int64
	Status   SessionStatus
	Failure  string
}

// DoneStamp is the state of the sessions, by ID.
func DoneStamp(sessions map[string]DonePosition) string {
	pb, data, _ := encodeProtoJSONPooled(sessions)
	sum := sha256.Sum256(data)
	putProtoJSONBuf(pb)
	return hex.EncodeToString(sum[:])
}
