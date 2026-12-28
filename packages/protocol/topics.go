package protocol

import (
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Topics group the workspaces of a host by what the work is about. The metadata model sorts them while MetadataGenerationConfig.SortTopics is on, and a topic the user chose stays as it is.
const (
	MsgWorkspaceTopicSetReq     = "workspace.topic.set.request"
	MsgWorkspaceTopicSetResp    = "workspace.topic.set.response"
	MsgWorkspaceTopicRenameReq  = "workspace.topic.rename.request"
	MsgWorkspaceTopicRenameResp = "workspace.topic.rename.response"
	MsgWorkspaceTopicSortReq    = "workspace.topic.sort.request"
	MsgWorkspaceTopicSortResp   = "workspace.topic.sort.response"
)

const (
	// MaxTopics is the most topics the model sorts the workspaces of a host into. The user may make more.
	MaxTopics = 8
	// MaxTopicRunes bounds the name of a topic.
	MaxTopicRunes = 40
)

// WorkspaceTopicSetRequest moves a workspace to a topic, or out of all topics when Topic is empty; the response is the updated Workspace. A topic that differs from an existing one only in upper and lower case is that one.
type WorkspaceTopicSetRequest struct {
	WorkspaceID string `json:"workspaceId"`
	Topic       string `json:"topic"`
}

// WorkspaceTopicRenameRequest gives the workspaces of Topic the topic To, or none when To is empty. All of them count as sorted by the user afterwards.
type WorkspaceTopicRenameRequest struct {
	Topic string `json:"topic"`
	To    string `json:"to"`
}

// WorkspaceTopicSortRequest has the metadata model sort the workspaces that have no topic yet, and with Anew all but those the user sorted. The response comes once they are sorted.
type WorkspaceTopicSortRequest struct {
	Anew bool `json:"anew,omitempty"`
}

// CleanTopic puts the name of a topic on one line.
func CleanTopic(name string) string {
	return strings.Join(strings.FieldsFunc(name, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) || r == utf8.RuneError }), " ")
}

// CheckTopic cleans the name of a topic that somebody typed, and refuses one that is too long. An empty one is no topic.
func CheckTopic(name string) (string, error) {
	name = CleanTopic(name)
	if utf8.RuneCountInString(name) > MaxTopicRunes {
		return "", fmt.Errorf("the name of a topic has at most %d characters", MaxTopicRunes)
	}
	return name, nil
}

// ErrTopicsOff refuses to sort workspaces on a host whose user did not turn that on.
var ErrTopicsOff = errors.New("sorting workspaces by topic is off on this computer")
