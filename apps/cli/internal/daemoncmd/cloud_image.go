//go:build !js

package daemoncmd

import (
	"cmp"
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// cloudImageAccount is the account of the image commands when none is named: the daemon makes images only at AWS.
const cloudImageAccount = "aws"

func newCloudImageCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "image",
		Short: "Make and list the images that let cloud nodes start with their tools",
	}
	cmd.AddCommand(newCloudImageBuildCmd(), newCloudImageListCmd())
	return cmd
}

func newCloudImageBuildCmd() *cobra.Command {
	var accept cloudAcceptFlags
	var spec protocol.CloudNodeSpec
	cmd := &cobra.Command{
		Use:   "build <layer> [aws[/account]]",
		Short: "Make the image of a layer with the credentials that the daemon stores",
		Long: `Make the image of a layer with the credentials that the daemon stores: base, go, node, rust or python.

The daemon starts a machine from plain Ubuntu, installs the newest version of every tool, removes the keys and accounts of the machine, saves its disk as an image and destroys it. New nodes of the layer start from the image from then on. The two newest images of a layer are kept.

The machine counts against the budget like a node. Its type decides whether the image is for amd64 or arm64. While the provider still checks a new account and starts no machine, the build waits up to 6 hours.`,
		Example: "  kaji cloud image build go\n  kaji cloud image build base aws/work --type t4g.large",
		Args:    cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			spec.Image, spec.BuildsImage = args[0], true
			return accept.create(cmp.Or(strings.Join(args[1:], ""), cloudImageAccount), protocol.CloudQuoteRequest{Spec: spec})
		},
	}
	fs := cmd.Flags()
	fs.StringVar(&spec.Region, "region", "", "Region, which is the only one that gets the image (default: the account's, see `kaji cloud list`)")
	fs.StringVar(&spec.Zone, "zone", "", "Zone in the region")
	fs.StringVar(&spec.InstanceType, "type", "", "Machine type (default: see `kaji cloud list`)")
	fs.StringVar(&spec.Subnet, "subnet", "", "Subnet of your account")
	fs.StringVar(&spec.SecurityGroup, "security-group", "", "Security group that allows SSH from the daemon")
	accept.bind(cmd)
	return cmd
}

func newCloudImageListCmd() *cobra.Command {
	var region string
	cmd := &cobra.Command{
		Use: "list [aws[/account]]", Aliases: []string{"ls"},
		Short: "List the images of Kaji's layers in a cloud account, newest first",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cloudTimeout, func(ctx context.Context, cl *client.Client) error {
				req := protocol.CloudImagesRequest{Region: region}
				var err error
				if req.Provider, req.Account, err = namedAccount(ctx, cl, cmp.Or(strings.Join(args, ""), cloudImageAccount)); err != nil {
					return err
				}
				images, err := cl.CloudImages(ctx, req)
				if err != nil {
					return err
				}
				ids, rows := make([]string, len(images)), make([][]string, len(images))
				for i, image := range images {
					ids[i] = image.ID
					rows[i] = []string{image.ID, image.Layer, image.Arch, image.Region, strings.TrimSpace(image.State + " " + image.Error), image.CreatedAt.Local().Format(time.DateTime)}
				}
				cmdutil.PrintOutputIDs(images, ids, func() {
					if len(images) == 0 {
						fmt.Println("No images; make one with `kaji cloud image build <layer>`")
						return
					}
					cmdutil.PrintTable([]string{"ID", "LAYER", "ARCH", "REGION", "STATE", "CREATED"}, rows)
				})
				return nil
			})
		},
	}
	cmd.Flags().StringVar(&region, "region", "", "Region (default: the account's, see `kaji cloud list`)")
	return cmd
}

func cloudImageLine(n protocol.CloudNode) string {
	return fmt.Sprintf("Making the image %s on machine %s. Follow it with `kaji cloud list%s`; when the machine is gone from there, `kaji cloud image list%s` shows the image.", n.Spec.Image, n.ID, cmdutil.OnArg(), cmdutil.OnArg())
}
