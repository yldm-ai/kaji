//go:build !js

package daemoncmd

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func newHostCredentialsCmd() *cobra.Command {
	var all bool
	cmd := &cobra.Command{
		Use: "credentials", Aliases: []string{"creds"},
		Short: "List the credentials that Kaji issued to connected hosts and cloud nodes",
		Long: `List the credentials that Kaji issued to connected hosts and cloud nodes.

Every host that joins the fleet gets the EveryAPI CLI, its agents and an EveryAPI token of its own by itself, as long as the control computer is signed in to EveryAPI, and a GitHub App installation token signing gh and Git in when a GitHub App is configured (` + "`node_credentials.github_app`" + ` or ` + "`cloud_pool.github_app`" + `). After ` + "`kaji host credentials enable`" + `, run once there, a host also gets a deploy key for each repository it works on, unless there is a GitHub App. They are renewed while the host shows up and revoked when it is removed. ` + "`kaji host credentials disable`" + ` ends all of it.

The list never shows a credential itself. With --all it also has those that ended.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				list, err := cl.NodeCredentials(ctx)
				if err != nil {
					return err
				}
				if !all {
					list.Credentials = slices.DeleteFunc(list.Credentials, func(c protocol.NodeCredential) bool { return !c.Live() })
				}
				cmdutil.PrintOutput(list, func() { printNodeCredentials(list) })
				return nil
			})
		},
	}
	cmd.Flags().BoolVar(&all, "all", false, "Also list credentials that were revoked")

	var quota float64
	var repos []string
	enable := &cobra.Command{
		Use:   "enable",
		Short: "Issue credentials to every connected host, now and when one joins",
		Long: `Issue credentials to every connected host, now and when one joins.

This is the one approval for all hosts. Run it on the computer that is signed in to EveryAPI (everyapi auth login) and to GitHub (gh auth login) with the right to administer the repositories. A host gets access to the repositories named with --repo and to the projects that it shares with this computer. What the user of a host signed in to there stays as it is.`,
		Example: "  kaji host credentials enable --repo yldm-ai/kaji",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if os.Getenv("KAJI_SESSION_ID") != "" {
				return errors.New("a session cannot approve credentials for other computers; ask the user to run this command")
			}
			if c := otherControl(); c != nil {
				return fmt.Errorf("%s is the control computer and issues the credentials; run this command there, or run `kaji control promote` here first", c.Name)
			}
			return editConfigAndApply(func(mgr *config.Manager) error {
				next := mgr.Config().NodeCredentials
				values := []struct {
					key   string
					set   bool
					value any
				}{{"everyapi_quota_usd", cmd.Flags().Changed("quota"), quota}, {"repos", cmd.Flags().Changed("repo"), repos}, {"enabled", true, true}}
				if values[0].set {
					next.EveryAPIQuotaUSD = &quota
				}
				if values[1].set {
					next.Repos = repos
				}
				s, err := next.Resolve()
				if err != nil {
					return err
				}
				if !cmdutil.StructuredOutput() && !cmdutil.FlagQuiet {
					fmt.Fprintf(cmdutil.Stdout, "EveryAPI: %s\nGitHub:   %s\n", quotaLine(s), repoLine(s))
				}
				for _, v := range values {
					if v.set {
						if _, err := mgr.SetConfigValue("node_credentials."+v.key, v.value); err != nil {
							return err
						}
					}
				}
				return nil
			})
		},
	}
	enable.Flags().Float64Var(&quota, "quota", protocol.UnlimitedEveryAPIQuotaUSD, "What one host may spend at EveryAPI in 30 days, in US dollars; -1 sets no limit and 0 gives no token")
	enable.Flags().StringSliceVar(&repos, "repo", nil, "GitHub repository, as owner/repo, that every host may read and push to (repeatable; replaces the last list)")
	disable := &cobra.Command{
		Use:   "disable",
		Short: "Issue no more credentials to connected hosts and revoke those that were issued",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return editConfigAndApply(func(mgr *config.Manager) error {
				// Without a value hosts get an EveryAPI token.
				_, err := mgr.SetConfigValue("node_credentials.enabled", false)
				return err
			})
		},
	}
	cmd.AddCommand(enable, disable)
	return cmd
}

// otherControl returns the control computer of the local daemon's fleet, or nil when that is the daemon itself or none answers.
func otherControl() (c *protocol.PlacementControl) {
	_ = cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
		st, err := cl.PlacementStatus(ctx)
		if err == nil && st.Control != nil && st.Control.ServerID != cl.ServerInfo().ServerID {
			c = st.Control
		}
		return err
	})
	return c
}

func quotaLine(s protocol.NodeCredentials) string {
	if s.QuotaUSD == 0 {
		return "no token"
	}
	if s.QuotaUSD == protocol.UnlimitedEveryAPIQuotaUSD {
		return "a token for each host, without a spending limit"
	}
	return "a token for each host, up to " + protocol.FormatUSD(s.QuotaUSD) + " USD in 30 days"
}

func repoLine(s protocol.NodeCredentials) string {
	if !s.DeployKeys {
		return "no access"
	}
	return "a token of the GitHub App, or without one a deploy key for each host and repository: " + strings.Join(append(slices.Clone(s.Repos), "the projects it shares with this computer"), ", ")
}

func printNodeCredentials(list protocol.NodeCredentialList) {
	switch {
	case list.Automatic:
		fmt.Println("Every connected host gets an EveryAPI token and (when a GitHub App is configured) a GitHub App token of its own. For custom tools, or deploy keys without a GitHub App, run `kaji host credentials enable`.")
	case list.Enabled:
		fmt.Println("Every connected host gets credentials of its own.")
	default:
		fmt.Println("Connected hosts get no credentials; turn it on with `kaji host credentials enable`. Cloud nodes always get theirs.")
	}
	day := func(t time.Time) string { return t.Local().Format("2006-01-02 15:04") }
	if len(list.Credentials) > 0 {
		rows := make([][]string, len(list.Credentials))
		for i, c := range list.Credentials {
			limit, state, expires := "-", "active", "with the machine"
			if c.LimitUSD == protocol.UnlimitedEveryAPIQuotaUSD {
				limit = "no limit"
			}
			if c.LimitUSD > 0 {
				limit = protocol.FormatUSD(c.LimitUSD) + " USD"
				if c.LeftUSD != nil && c.Live() {
					limit += ", " + protocol.FormatUSD(max(*c.LeftUSD, 0)) + " left"
				}
			}
			if !c.ExpiresAt.IsZero() {
				expires = day(c.ExpiresAt)
			}
			switch {
			case c.RevokedAt != nil:
				state = "revoked " + day(*c.RevokedAt) + ": " + c.Reason
			case c.Error != "":
				state = "not revoked yet: " + c.Error
			case c.Replaced:
				state = "replaced, ends when it expires"
			case c.InstalledAt == nil:
				state = "on its way"
			case c.Quota == protocol.NodeQuotaUsed:
				state = "quota used up, gets no new work"
			case c.Quota == protocol.NodeQuotaNearlyUsed:
				state = "quota nearly used up, gets no new work"
			case c.Quota == protocol.NodeQuotaLow:
				state = "active, quota low"
			}
			rows[i] = []string{cmp.Or(c.NodeName, c.Node), c.Kind, c.Name, cmdutil.OrDash(c.Scope), limit, day(c.IssuedAt), expires, state}
		}
		fmt.Println()
		cmdutil.PrintTable([]string{"HOST", "KIND", "NAME", "SCOPE", "LIMIT", "ISSUED", "EXPIRES", "STATE"}, rows)
	}
	for _, n := range list.Nodes {
		if n.Ready {
			fmt.Printf("\n%s is ready for sessions through EveryAPI\n", cmp.Or(n.Name, n.Node))
		}
		if n.GitHubReady {
			fmt.Printf("\n%s is signed in to GitHub with a GitHub App token\n", cmp.Or(n.Name, n.Node))
		}
		if len(n.Own) > 0 {
			fmt.Printf("\n%s keeps the sign-in of its user: %s\n", cmp.Or(n.Name, n.Node), strings.Join(n.Own, ", "))
		}
		for _, m := range n.Missing {
			fmt.Printf("\n%s lacks %s\n", cmp.Or(n.Name, n.Node), m)
		}
	}
}
