//go:build !js

package automationcmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

var errBotChatsNeedUpdate = errors.New("writing to chats needs a newer daemon; update it first")

func newBotChatsCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "chats [bot-id-or-handle]",
		Short: "List the chats in Telegram, Discord and other services that a bot may write to first",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				if !cl.ServerInfo().Features.BotChats {
					return errBotChatsNeedUpdate
				}
				list, err := cl.ListBotChats(ctx, strings.Join(args, ""))
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(list, func() {
					if len(list) == 0 {
						fmt.Println("No chats yet. A chat is listed once somebody whom the bot answers has written there.")
						return
					}
					rows := make([][]string, len(list))
					for i, c := range list {
						state := "ready"
						if c.Problem != "" {
							state = "not connected"
						}
						rows[i] = []string{c.Address, c.BotName, string(c.Kind), c.Name, state}
					}
					cmdutil.PrintTable([]string{"CHAT", "BOT", "SERVICE", "NAME", "STATE"}, rows)
				})
				return nil
			})
		},
	}
}

func newBotWriteCmd() *cobra.Command {
	var files []string
	c := &cobra.Command{
		Use:   "write <chat> [message...]",
		Short: "Write to a chat for its bot, with text, files or both (see kaji bot chats)",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			req := protocol.BotChatSendRequest{Address: args[0], Text: strings.Join(args[1:], " ")}
			size := int64(0)
			for _, path := range files {
				info, err := os.Stat(path)
				if err != nil {
					return err
				}
				if !info.Mode().IsRegular() {
					return fmt.Errorf("%s is not a file", path)
				}
				if size += info.Size(); size > protocol.MaxBotChatFileBytes {
					return fmt.Errorf("the files hold more than %s", protocol.FormatBytes(protocol.MaxBotChatFileBytes))
				}
				data, err := os.ReadFile(path)
				if err != nil {
					return err
				}
				req.Files = append(req.Files, protocol.BotChatFile{Name: filepath.Base(path), Data: data})
			}
			if strings.TrimSpace(req.Text) == "" && len(req.Files) == 0 {
				return errors.New("give a message, a --file or both")
			}
			return cmdutil.WithClient(cmdutil.WorktreeTimeout, func(ctx context.Context, cl *client.Client) error {
				if !cl.ServerInfo().Features.BotChats {
					return errBotChatsNeedUpdate
				}
				if err := cl.WriteBotChat(ctx, req); err != nil {
					return err
				}
				cmdutil.PrintOutput(map[string]any{"sent": req.Address}, func() { fmt.Println("Sent.") })
				return nil
			})
		},
	}
	c.Flags().StringArrayVar(&files, "file", nil, "File to send, up to 10 MB in all (repeat for more)")
	return c
}
