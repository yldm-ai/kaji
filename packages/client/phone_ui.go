package client

import (
	"context"
	"errors"
	"io"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// PhoneUI returns the phone's user interface that the daemon hands out, without a Revision when it has none.
func (c *Client) PhoneUI(ctx context.Context) (protocol.PhoneUI, error) {
	var out protocol.PhoneUI
	return out, c.Call(ctx, protocol.MsgPhoneUIReq, nil, &out)
}

// ReadPhoneUIFile writes a file of the phone's user interface to w. The caller compares the hash.
func (c *Client) ReadPhoneUIFile(ctx context.Context, file protocol.PhoneUIFile, w io.Writer) error {
	for offset := int64(0); offset < file.Size; {
		var part protocol.PhoneUIReadResponse
		if err := c.Call(ctx, protocol.MsgPhoneUIReadReq, protocol.PhoneUIReadRequest{SHA256: file.SHA256, Offset: offset}, &part); err != nil {
			return err
		}
		if len(part.Data) == 0 || int64(len(part.Data)) > file.Size-offset {
			return errors.New("the computer sent a file of another size")
		}
		if _, err := w.Write(part.Data); err != nil {
			return err
		}
		offset += int64(len(part.Data))
	}
	return nil
}

// AuthToken is the credential this client says hello with.
func (c *Client) AuthToken() string { return c.opts.AuthToken }
