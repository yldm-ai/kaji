//go:build !js

package automationcmd

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

var (
	errBotChatsNeedUpdate   = errors.New("writing to chats needs a newer daemon; update it first")
	errBotChatSetNeedUpdate = errors.New("a project and instructions for a chat need a newer daemon; update it first")
)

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
				names := map[string]string{}
				if slices.ContainsFunc(list, func(c protocol.BotChat) bool { return c.ProjectID != "" }) {
					projects, err := cl.ListProjects(ctx)
					if err != nil {
						return err
					}
					for _, p := range projects {
						names[p.ID] = p.Name
					}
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
						rows[i] = []string{c.Address, c.BotName, string(c.Kind), c.Name, cmp.Or(names[c.ProjectID], c.ProjectID, "-"), state}
					}
					cmdutil.PrintTable([]string{"CHAT", "BOT", "SERVICE", "NAME", "PROJECT", "STATE"}, rows)
				})
				return nil
			})
		},
	}
}

func newBotChatSetCmd() *cobra.Command {
	var project, prompt string
	var ownFolder bool
	c := &cobra.Command{
		Use:   "chat-set <chat-or-connector>",
		Short: "Tie a chat to a project, or give its bot instructions for this chat only (see kaji bot chats)",
		Long:  "Tie a chat to a project, or give its bot instructions for this chat only. The bot then answers there in the folder of the project. For Slack, GitHub, Linear and webhooks give the ID of the connector, which kaji bot connector ls shows. What comes in there is worked on only in its project. A GitHub event without one belongs to the project that has its repository, if there is only one, and all others stay in the bot's own folder, which --own-folder chooses for good. What is not given stays as it is, and an empty value removes it. The next message in the chat begins a new conversation.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !cmd.Flags().Changed("project") && !cmd.Flags().Changed("prompt") && !ownFolder {
				return errors.New("give a --project, a --prompt or both")
			}
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				if !cl.ServerInfo().Features.BotChatSettings {
					return errBotChatSetNeedUpdate
				}
				list, err := cl.ListBotChats(ctx, "")
				if err != nil {
					return err
				}
				inbound, err := inboundConnectors(ctx, cl)
				if err != nil {
					return err
				}
				list = append(list, inbound...)
				i := slices.IndexFunc(list, func(c protocol.BotChat) bool { return c.Address == args[0] })
				if i < 0 {
					return fmt.Errorf("chat not found: %s", args[0])
				}
				req := protocol.BotChatSetRequest{Address: args[0], ProjectID: list[i].ProjectID, Prompt: list[i].Prompt}
				if cmd.Flags().Changed("prompt") {
					req.Prompt = prompt
				}
				if cmd.Flags().Changed("project") {
					if req.ProjectID, err = chatProjectID(ctx, cl, project); err != nil {
						return err
					}
				}
				if ownFolder {
					if !slices.ContainsFunc(inbound, func(c protocol.BotChat) bool { return c.Address == args[0] }) {
						return errors.New("--own-folder is for a Slack, GitHub, Linear or webhook connector; for a chat give an empty --project")
					}
					req.ProjectID = protocol.BotOwnFolder
				}
				saved, err := cl.SetBotChat(ctx, req)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(saved, func() { fmt.Println("Saved.") })
				return nil
			})
		},
	}
	c.Flags().StringVar(&project, "project", "", "Project ID, name or path")
	c.Flags().StringVar(&prompt, "prompt", "", "Instructions for this chat")
	c.Flags().BoolVar(&ownFolder, "own-folder", false, "Keep what a connector sends in the bot's own folder")
	c.MarkFlagsMutuallyExclusive("project", "own-folder")
	return c
}

// inboundConnectors are the connectors that have the settings of a chat, as chats.
func inboundConnectors(ctx context.Context, cl *client.Client) ([]protocol.BotChat, error) {
	bots, err := cl.ListBots(ctx)
	if err != nil {
		return nil, err
	}
	var out []protocol.BotChat
	for _, b := range bots {
		conns, err := cl.ListBotConnectors(ctx, b.ID)
		if err != nil {
			return nil, err
		}
		for _, c := range conns {
			if c.Kind.Inbound() {
				out = append(out, protocol.BotChat{Address: c.ID, ProjectID: c.ProjectID, Prompt: c.Prompt})
			}
		}
	}
	return out, nil
}

func chatProjectID(ctx context.Context, cl *client.Client, name string) (string, error) {
	if name == "" {
		return "", nil
	}
	list, err := cl.ListProjects(ctx)
	if err != nil {
		return "", err
	}
	found := ""
	for _, p := range list {
		if p.ID == name || p.Path == name {
			return p.ID, nil
		}
		if strings.EqualFold(p.Name, name) {
			if found != "" {
				return "", fmt.Errorf("several projects are called %s: give the ID or path", name)
			}
			found = p.ID
		}
	}
	if found == "" {
		return "", fmt.Errorf("project not found: %s", name)
	}
	return found, nil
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
					if cmdutil.AnswerLost(err) {
						return fmt.Errorf("%w\nThe chat may have got the message. Look there before you send it again", err)
					}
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
