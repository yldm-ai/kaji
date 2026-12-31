//go:build !js

package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/agents/metadata"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A client shows the message of a typed refusal, so what the daemon says around the refusal has to be in it.
func TestAReplyKeepsTheWholeTextOfAWrappedRefusal(t *testing.T) {
	d := &Daemon{}
	for _, c := range []struct {
		err     error
		code    string
		wrapped bool
	}{
		{&metadata.TimeoutError{}, protocol.ProviderErrTimeout, false},
		{fmt.Errorf("the branch was pushed, but its text is missing: %w", &metadata.TimeoutError{}), protocol.ProviderErrTimeout, true},
		{notARepository("/srv"), string(protocol.CheckoutErrNotGitRepo), false},
		{errors.Join(nil, notARepository("/srv")), string(protocol.CheckoutErrNotGitRepo), false},
		{fmt.Errorf("the workspace was created, but not its session: %w", requireDirectory("/nosuch/folder")), string(protocol.CheckoutErrFolderGone), true},
	} {
		client := &wsClient{id: "w1", sendCh: make(chan outboundFrame, 1)}
		d.sendSessionReply(client, protocol.MsgMetadataPlanBoardResp, "r1", nil, c.err)
		var env protocol.Envelope
		var msg protocol.SessionMessage
		var refused struct {
			Code, Message string
			Wrapped       bool
		}
		if err := errors.Join(json.Unmarshal((<-client.sendCh).data, &env), json.Unmarshal(env.Payload, &msg), json.Unmarshal(msg.Data, &refused)); err != nil {
			t.Fatal(err)
		}
		if msg.Error != c.err.Error() || refused.Message != c.err.Error() || refused.Code != c.code || refused.Wrapped != c.wrapped {
			t.Errorf("%q is sent as %q with %+v", c.err, msg.Error, refused)
		}
	}
}
