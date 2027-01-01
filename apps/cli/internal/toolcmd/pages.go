//go:build !js

package toolcmd

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// sharedPageTimeout leaves the daemon time to upload a page over a slow line.
const sharedPageTimeout = 2 * time.Minute

// NewPagesCmd shares visuals as public pages and shows what is shared.
func NewPagesCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "pages", Short: "Share visuals as public pages, and stop sharing them"}
	cmd.AddCommand(newPagesListCmd(), newPagesShareCmd(), newPagesSetCmd(), newPagesStopCmd(), newPagesServerCmd())
	return cmd
}

// personOnly refuses inside a session: what is public is for a person to decide. As with a deploy, it does not ask whether the session belongs to the daemon in use.
func personOnly(verb string) error {
	if os.Getenv("KAJI_SESSION_ID") != "" {
		return fmt.Errorf("kaji pages %s does not work inside a Kaji session, also not with --yes: a person has to decide what is public, in the app or in a terminal", verb)
	}
	return nil
}

func newPagesListCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "ls",
		Short: "List the shared pages with their views",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(sharedPageTimeout, func(ctx context.Context, cl *client.Client) error {
				list, err := cl.SharedPages(ctx)
				if err != nil {
					return err
				}
				ids := make([]string, len(list.Pages))
				rows := make([][]string, len(list.Pages))
				for i, p := range list.Pages {
					views, state := strconv.Itoa(p.Views), "until "+p.ExpiresAt.Local().Format("2006-01-02 15:04")
					if list.Problem != nil {
						views = "-"
					}
					if p.Passcode {
						state += ", passcode"
					}
					if p.Removed {
						state = "taken down by the server's operator"
					}
					ids[i], rows[i] = p.ID, []string{p.ID, cmdutil.OrDash(p.Title), views, state, p.Address}
				}
				cmdutil.PrintOutputIDs(list, ids, func() {
					switch {
					case list.Server == "":
						fmt.Println("No pages server is set up. See kaji pages server --help.")
						return
					case len(rows) == 0:
						fmt.Println("Nothing is shared.")
					default:
						cmdutil.PrintTable([]string{"ID", "TITLE", "VIEWS", "SHARED", "ADDRESS"}, rows)
					}
					if list.Problem != nil {
						fmt.Fprintln(cmdutil.Stderr, list.Problem.Message)
					}
				})
				return nil
			})
		},
	}
}

func newPagesShareCmd() *cobra.Command {
	var days int
	var title, update string
	var passcode, yes, allowSecrets bool
	cmd := &cobra.Command{
		Use:   "share <session> [visual]",
		Short: "Make a visual of a chat public (default: the latest one)",
		Long:  "Make a visual of a chat public, by default the latest one, at an address that anybody who has it can open. Kaji shows what leaves this computer and asks first.",
		Args:  cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := personOnly("share"); err != nil {
				return err
			}
			// A page that shows another visual keeps its time unless the person names one.
			if update != "" && !cmd.Flags().Changed("days") {
				days = 0
			}
			req := protocol.SharedPageShareRequest{Update: update, Days: days, AllowSensitive: allowSecrets}
			var found protocol.SharedPagePrepared
			err := cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				ses, err := cmdutil.ResolveSession(ctx, cl, args[0])
				if err != nil {
					return err
				}
				if req.SessionID = ses.ID; len(args) == 2 {
					req.VisualID = args[1]
				} else if req.VisualID, err = latestVisual(ctx, cl, ses.ID); err != nil {
					return err
				}
				found, err = cl.PrepareSharedPage(ctx, req.SessionID, req.VisualID)
				return err
			})
			if err != nil {
				return err
			}
			req.Hash, req.Title = found.Hash, cmp.Or(title, found.Title)
			if found.Sensitive() && yes && !allowSecrets {
				return errors.New(sensitiveText(found) + "; add --allow-secrets to share it all the same")
			}
			if !yes {
				fmt.Fprintf(os.Stderr, "%s (%s) becomes public: anybody who has the address can open it.\n", strconv.Quote(req.Title), protocol.FormatBytes(uint64(found.Bytes)))
				if found.WebPictures {
					fmt.Fprintln(os.Stderr, "Its pictures from the web will be missing.")
				}
				if found.Sensitive() {
					fmt.Fprintln(os.Stderr, "Careful: "+sensitiveText(found)+".")
				}
				if !cmdutil.Confirm("Share it?") {
					return errors.New("nothing was shared")
				}
				req.AllowSensitive = req.AllowSensitive || found.Sensitive()
			}
			if passcode {
				if req.Passcode, err = ReadSecretValue(os.Stdin, os.Stderr, "the passcode"); err != nil {
					return err
				}
				if req.Passcode == "" {
					return errors.New("the passcode is empty")
				}
			}
			return cmdutil.WithClient(sharedPageTimeout, func(ctx context.Context, cl *client.Client) error {
				page, err := cl.ShareVisual(ctx, req)
				if err != nil {
					return err
				}
				cmdutil.PrintOutputIDs(page, []string{page.ID}, func() { fmt.Println(page.Address) })
				return nil
			})
		},
	}
	cmd.Flags().IntVar(&days, "days", protocol.SharedPageDefaultDays, "How many days it is shared for; a page named with --update keeps its time without it")
	cmdutil.NamedVar(cmd.Flags(), &title, "title", "Title that visitors see (default: the visual's)")
	cmdutil.NamedVar(cmd.Flags(), &update, "update", "ID of a shared page that shows this visual from now on, at the same address")
	cmd.Flags().BoolVar(&passcode, "passcode", false, "Ask visitors for a passcode, which is read from stdin or a prompt that does not echo")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "Share without asking for confirmation")
	cmd.Flags().BoolVar(&allowSecrets, "allow-secrets", false, "Share although the visual looks like it holds a secret")
	return cmd
}

func sensitiveText(p protocol.SharedPagePrepared) string {
	var what []string
	if len(p.Secrets) > 0 {
		what = append(what, "a secret ("+strings.Join(p.Secrets, ", ")+")")
	}
	if p.Home {
		what = append(what, "the path of your home folder")
	}
	return "the visual looks like it holds " + strings.Join(what, " and ")
}

// latestVisual finds the visual that a chat shows last.
func latestVisual(ctx context.Context, cl *client.Client, sessionID string) (string, error) {
	req := protocol.FetchTimelineRequest{SessionID: sessionID, Direction: protocol.TimelineDirectionTail, Limit: 200}
	for {
		page, err := cl.FetchTimeline(ctx, req)
		if err != nil {
			return "", err
		}
		for i := len(page.Rows) - 1; i >= 0; i-- {
			if it := page.Rows[i].Item; it.Type == protocol.TimelineVisual && !page.Rows[i].Retired {
				return it.VisualID, nil
			}
		}
		if !page.HasOlder || page.StartCursor == nil {
			return "", errors.New("this chat shows no visual")
		}
		req.Direction, req.Cursor = protocol.TimelineDirectionBefore, page.StartCursor
	}
}

func newPagesSetCmd() *cobra.Command {
	var days int
	var passcode, noPasscode bool
	cmd := &cobra.Command{
		Use:   "set <page>",
		Short: "Change how long a page is shared, or its passcode",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := personOnly("set"); err != nil {
				return err
			}
			if days <= 0 && !passcode && !noPasscode {
				return errors.New("pass --days, --passcode or --no-passcode")
			}
			req := protocol.SharedPageChangeRequest{ID: args[0], Days: days}
			if passcode {
				code, err := ReadSecretValue(os.Stdin, os.Stderr, "the passcode")
				if err != nil {
					return err
				}
				if code == "" {
					return errors.New("the passcode is empty; use --no-passcode to take it away")
				}
				req.Passcode = &code
			} else if noPasscode {
				req.Passcode = new("")
			}
			return cmdutil.WithClient(sharedPageTimeout, func(ctx context.Context, cl *client.Client) error {
				page, err := cl.ChangeSharedPage(ctx, req)
				if err != nil {
					return err
				}
				cmdutil.PrintOutputIDs(page, []string{page.ID}, func() {
					fmt.Printf("Shared until %s\n", page.ExpiresAt.Local().Format("2006-01-02 15:04"))
				})
				return nil
			})
		},
	}
	cmd.Flags().IntVar(&days, "days", 0, "How many days it is shared for from now on")
	cmd.Flags().BoolVar(&passcode, "passcode", false, "Set a passcode, which is read from stdin or a prompt that does not echo")
	cmd.Flags().BoolVar(&noPasscode, "no-passcode", false, "Take the passcode away")
	cmd.MarkFlagsMutuallyExclusive("passcode", "no-passcode")
	return cmd
}

func newPagesStopCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "stop <page>...",
		Short: "Stop sharing pages and delete them from the server",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := personOnly("stop"); err != nil {
				return err
			}
			return cmdutil.WithClient(sharedPageTimeout, func(ctx context.Context, cl *client.Client) error {
				for _, id := range args {
					res, err := cl.StopSharedPage(ctx, id)
					if err != nil {
						return fmt.Errorf("%s: %w", id, err)
					}
					cmdutil.PrintOutputIDs(res, []string{id}, func() {
						if res.Later {
							fmt.Printf("%s can no longer be opened; the server deletes its content within the hour\n", id)
							return
						}
						fmt.Printf("Deleted %s\n", id)
					})
				}
				return nil
			})
		},
	}
}

func newPagesServerCmd() *cobra.Command {
	var remove, forget bool
	cmd := &cobra.Command{
		Use:   "server [address]",
		Short: "Show or set the server that visuals are shared on",
		Long:  "Show the server that visuals are shared on, or set it. The key that its operator gave you is read from stdin or a prompt that does not echo, and stays with the daemon. apps/pages in Kaji's repository is such a server for your own Cloudflare account.",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			req := protocol.SharedPageServerRequest{Forget: forget}
			switch {
			case remove && len(args) > 0:
				return errors.New("pass an address or --remove, not both")
			case !remove && len(args) == 0:
				return cmdutil.WithClient(sharedPageTimeout, func(ctx context.Context, cl *client.Client) error {
					list, err := cl.SharedPages(ctx)
					if err != nil {
						return err
					}
					cmdutil.PrintOutputIDs(map[string]string{"server": list.Server}, []string{list.Server}, func() { fmt.Println(cmp.Or(list.Server, "none")) })
					return nil
				})
			}
			if err := personOnly("server"); err != nil {
				return err
			}
			if !remove {
				req.Address = args[0]
				key, err := ReadSecretValue(os.Stdin, os.Stderr, "the key")
				if err != nil {
					return err
				}
				req.Key = key
			}
			return cmdutil.WithClient(sharedPageTimeout, func(ctx context.Context, cl *client.Client) error {
				err := cl.SetSharedPageServer(ctx, req)
				if errors.Is(err, &protocol.SharedPageError{Code: protocol.SharedPageErrInUse}) {
					return fmt.Errorf("%w; stop them first, or add --forget", err)
				}
				if err != nil {
					return err
				}
				if remove {
					cmdutil.PrintDone("removed", "", "Visuals are shared nowhere any more")
				} else {
					cmdutil.PrintDone("set", req.Address, "Visuals are shared on "+req.Address)
				}
				return nil
			})
		},
	}
	cmd.Flags().BoolVar(&remove, "remove", false, "Share nowhere any more")
	cmd.Flags().BoolVar(&forget, "forget", false, "Go on although pages are still shared on the server so far")
	return cmd
}
