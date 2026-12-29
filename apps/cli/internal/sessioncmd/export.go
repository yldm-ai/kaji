//go:build !js

package sessioncmd

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	jsonv2 "github.com/go-json-experiment/json"
	"github.com/go-json-experiment/json/jsontext"
	jsonv1 "github.com/go-json-experiment/json/v1"
	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func newSessionExportCmd() *cobra.Command {
	var full bool
	cmd := &cobra.Command{
		Use:     "export <session-id>",
		Short:   "Print a session's whole conversation as Markdown, or with --json everything the daemon keeps of it",
		Long:    "Print a session's whole conversation. Markdown has the messages and names the tools that ran, with --full also the thinking and the input and output of the tools. With --json it is every entry of the timeline as the daemon keeps it. Access keys that show by their shape are masked.",
		Example: "  kaji session export 3e01 > chat.md\n  kaji session export 3e01 --full > whole.md\n  kaji session export 3e01 --json > chat.json",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(5*time.Minute, func(ctx context.Context, cl *client.Client) error {
				var out protocol.ExportedConversation
				var err error
				if out.Session, err = cmdutil.ResolveSession(ctx, cl, args[0]); err != nil {
					return err
				}
				if out.Rows, err = fetchAllTimeline(ctx, cl, out.Session.ID); err != nil {
					return err
				}
				if len(out.Rows) == 0 {
					return fmt.Errorf("session %s has no conversation yet", out.Session.ID)
				}
				masked, err := maskExportedConversation(out)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(masked, func() {
					write := protocol.ConversationMarkdown
					if full {
						write = protocol.ConversationMarkdownFull
					}
					fmt.Println(strings.TrimSpace(write(masked.Session, masked.Rows)))
				})
				return nil
			})
		},
	}
	cmd.Flags().BoolVar(&full, "full", false, "Markdown with the thinking and the input and output of tools")
	return cmd
}

var (
	exportJSONOpts = jsonv1.DefaultOptionsV1()
	exportEncPool  = sync.Pool{
		New: func() any {
			return &exportMaskEncoder{}
		},
	}
)

type exportMaskEncoder struct {
	buf bytes.Buffer
	enc *jsontext.Encoder
}

func (e *exportMaskEncoder) marshal(v any) ([]byte, error) {
	e.buf.Reset()
	if e.enc == nil {
		e.enc = jsontext.NewEncoder(&e.buf, exportJSONOpts)
	} else {
		e.enc.Reset(&e.buf, exportJSONOpts)
	}
	if err := jsonv2.MarshalEncode(e.enc, v, exportJSONOpts); err != nil {
		return nil, err
	}
	return e.buf.Bytes(), nil
}

func maskJSONValue[T any](e *exportMaskEncoder, v *T) (T, bool, error) {
	data, err := e.marshal(v)
	if err != nil {
		var zero T
		return zero, false, err
	}
	maskedBytes := protocol.MaskKeysBytes(data)
	if len(maskedBytes) == len(data) && (len(data) == 0 || &maskedBytes[0] == &data[0]) {
		return *v, false, nil
	}
	var masked T
	if err := jsonv2.Unmarshal(maskedBytes, &masked, exportJSONOpts); err != nil {
		var zero T
		return zero, false, err
	}
	return masked, true, nil
}

func maskExportedConversation(out protocol.ExportedConversation) (protocol.ExportedConversation, error) {
	enc := exportEncPool.Get().(*exportMaskEncoder)
	defer func() {
		if enc.buf.Cap() <= 1<<20 {
			exportEncPool.Put(enc)
		}
	}()

	maskedSession, sessionChanged, err := maskJSONValue(enc, &out.Session)
	if err != nil {
		return protocol.ExportedConversation{}, err
	}
	if sessionChanged {
		out.Session = maskedSession
	}

	var rowsCloned bool
	for i := range out.Rows {
		maskedRow, changed, err := maskJSONValue(enc, &out.Rows[i])
		if err != nil {
			return protocol.ExportedConversation{}, err
		}
		if changed {
			if !rowsCloned {
				out.Rows = slices.Clone(out.Rows)
				rowsCloned = true
			}
			out.Rows[i] = maskedRow
		}
	}
	return out, nil
}
