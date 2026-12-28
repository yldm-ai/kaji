//go:build !js

package daemoncmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/apps/cli/internal/toolcmd"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// newDaemonPicturesCmd shows or sets the service that makes pictures for sessions.
func newDaemonPicturesCmd() *cobra.Command {
	var address, model string
	var askKey, off bool
	cmd := &cobra.Command{
		Use:   "pictures",
		Short: "Show or set the service that makes and edits pictures for sessions",
		Long:  "Show or set the service that makes and edits pictures for sessions. It must speak the Images API of OpenAI. Until one is set, no session has the make_picture tool. Descriptions and the pictures to edit go to this service, and each picture may cost money.",
		Example: `  kaji daemon pictures --url https://api.openai.com/v1 --model gpt-image-2 --key
  kaji daemon pictures --off`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			set := cmd.Flags().Changed("url") || cmd.Flags().Changed("model") || askKey
			if off && set {
				return errors.New("--off goes without other flags")
			}
			key := ""
			if askKey {
				var err error
				if key, err = toolcmd.ReadSecretValue(os.Stdin, os.Stderr, "the key of the service"); err != nil {
					return err
				}
				if key == "" {
					return errors.New("the key is empty")
				}
			}
			return cmdutil.WithClient(15*time.Second, func(ctx context.Context, cl *client.Client) error {
				if !cl.ServerInfo().Features.PictureService {
					return errors.New("this daemon is too old to have pictures made: update it first")
				}
				cfg, err := cl.GetDaemonConfig(ctx)
				if err != nil {
					return err
				}
				if off {
					cfg.Pictures = protocol.PictureService{}
				}
				if cmd.Flags().Changed("url") {
					cfg.Pictures.URL = address
				}
				if cmd.Flags().Changed("model") {
					cfg.Pictures.Model = model
				}
				cfg.Pictures.Key = key
				if off || set {
					if cfg, err = cl.SetDaemonConfig(ctx, cfg); err != nil {
						return err
					}
				}
				cmdutil.PrintOutput(cfg.Pictures, func() { printPictureService(cfg.Pictures) })
				return nil
			})
		},
	}
	cmd.Flags().StringVar(&address, "url", "", "Address of the service with its API version, such as https://api.openai.com/v1")
	cmd.Flags().StringVar(&model, "model", "", "Model to ask for pictures")
	cmd.Flags().BoolVar(&askKey, "key", false, "Read the key of the service from a prompt, or from stdin")
	cmd.Flags().BoolVar(&off, "off", false, "Forget the service and its key")
	return cmd
}

func printPictureService(s protocol.PictureService) {
	if s.URL == "" && s.Model == "" {
		fmt.Println("No service makes pictures")
		return
	}
	line := s.URL
	switch {
	case s.URL == "":
		line = "no address"
	case s.KeySet:
		line += ", with a key"
	default:
		line += ", without a key"
	}
	if s.Model == "" {
		line += ", no model"
	} else {
		line += ", model " + s.Model
	}
	fmt.Println(line)
	if s.Ready() {
		fmt.Println("Sessions get the make_picture tool when they start or continue")
	} else {
		fmt.Println("Off until both an address and a model are set")
	}
}
