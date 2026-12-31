//go:build !js

package daemoncmd

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	jsonv2 "github.com/go-json-experiment/json"
	jsonv1 "github.com/go-json-experiment/json/v1"
	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/apps/cli/internal/toolcmd"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/protocol"
	"golang.org/x/term"
)

// cloudTimeout covers requests for which the daemon asks a provider or a node.
const cloudTimeout = 2 * time.Minute

// NewCloudCmd creates and destroys machines in public clouds that run a kaji daemon and take placed work.
func NewCloudCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "cloud",
		Short: "Run work on machines that Kaji creates in your cloud account and destroys when they are idle",
		Long: `Run work on machines that Kaji creates in your cloud account and destroys when they are idle.

A cloud node is a virtual machine with its own kaji daemon. It joins the connected hosts, so placement can put work on it. The daemon that created it keeps your credentials, watches the node and destroys it after it was idle for the time you chose. It can do so only while it runs itself: a node whose daemon is off goes on costing money.

A node costs money only after you accept its price, or once you approved the pool: ` + "`kaji cloud pool enable`" + ` lets the daemon create nodes of listed machine types for work that no host has room for.

Commands take a provider, such as gcp, or one of several accounts there, such as gcp/work. Add an account with "kaji daemon config set cloud.gcp.accounts.work.daily_budget_usd 10", then sign in with "kaji cloud login gcp/work". Each account has its own credentials, region and budget, and takes other settings from its provider. cloud_pool.accounts lists the accounts that the pool uses.

Every account has a daily budget, 30 USD per UTC day unless its daily_budget_usd says otherwise. A node that you approve has to fit into it for whole days. Nodes of the pool take what is left and stop when it is used up.

cloud.<provider> in config.yaml also holds region, instance_type, allowed_types, images and image, and cloud_pool holds what only the pool needs. Change them with "kaji daemon config set".`,
	}
	cmd.AddCommand(newCloudListCmd(), newCloudPoolCmd(), newCloudLoginCmd(), newCloudLogoutCmd(), newCloudQuoteCmd(), newCloudApproveCmd(), newCloudCreateCmd(), newCloudDestroyCmd(), newCloudImageCmd())
	cmdutil.AddOnFlag(cmd)
	return cmd
}

func newCloudListCmd() *cobra.Command {
	return &cobra.Command{
		Use: "list", Aliases: []string{"ls", "status"},
		Short: "List the cloud nodes, and what each account costs today",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				st, err := cl.CloudStatus(ctx)
				if err != nil {
					return err
				}
				ids := make([]string, len(st.Nodes))
				for i, n := range st.Nodes {
					ids[i] = n.ID
				}
				cmdutil.PrintOutputIDs(st, ids, func() { printCloudStatus(st, time.Now()) })
				return nil
			})
		},
	}
}

// poolLine says whether the daemon creates nodes by itself.
func poolLine(p protocol.CloudPoolStatus) string {
	switch {
	case !p.Enabled:
		return "Pool: off; approve its machine types and budget with `kaji cloud pool enable`"
	case p.Blocked != "":
		return "Pool: on, but creates no node now: " + p.Blocked
	}
	return "Pool: on, at most " + protocol.FormatUSD(p.HourlyCapUSD) + " USD per hour at " + strings.Join(poolAccounts(p), ", ")
}

// poolAccounts names the accounts of the pool. A daemon that predates named accounts tells only the provider.
func poolAccounts(p protocol.CloudPoolStatus) []string {
	if len(p.Accounts) == 0 {
		return []string{p.Provider}
	}
	return p.Accounts
}

// budgetLine says what an account costs today.
func budgetLine(b *protocol.CloudBudget) string {
	if b == nil {
		return "Budget: unknown, as what the nodes have cost could not be read; see `kaji daemon logs`"
	}
	return fmt.Sprintf("Budget: %.2f of %s USD spent today, %.2f USD per hour now", b.SpentUSD, protocol.FormatUSD(b.DailyUSD), b.HourlyUSD)
}

func newCloudPoolCmd() *cobra.Command {
	show := func(cmd *cobra.Command, args []string) error {
		return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
			st, err := cl.CloudStatus(ctx)
			if err != nil {
				return err
			}
			out := struct {
				protocol.CloudPoolStatus
				// Budget is that of the first account with credentials, or of the first when none has them, and Budgets has those of all by their names.
				Budget  *protocol.CloudBudget            `json:"budget,omitempty"`
				Budgets map[string]*protocol.CloudBudget `json:"budgets"`
			}{CloudPoolStatus: st.Pool, Budgets: map[string]*protocol.CloudBudget{}}
			var lines []string
			signedIn := false
			for i, ref := range poolAccounts(st.Pool) {
				p, err := cloudProvider(st, ref)
				if err != nil {
					return err
				}
				if i == 0 || p.Configured && !signedIn {
					out.Budget = p.Budget
				}
				signedIn = signedIn || p.Configured
				out.Budgets[ref] = p.Budget
				lines = append(lines, ref+": "+budgetLine(p.Budget))
			}
			cmdutil.PrintOutput(out, func() {
				fmt.Printf("%s\n%s\n\n", poolLine(st.Pool), strings.Join(lines, "\n"))
				printCloudTiers(st.Pool.Tiers)
				rows := make([][]string, len(st.Pool.Settings))
				for i, s := range st.Pool.Settings {
					rows[i] = []string{s.Path, s.Value, s.Source}
				}
				cmdutil.PrintTable([]string{"SETTING", "VALUE", "FROM"}, rows)
				fmt.Println("\nChange one with: kaji daemon config set <setting> <value>")
			})
			return nil
		})
	}
	cmd := &cobra.Command{
		Use:   "pool",
		Short: "Show the budget and the settings of the nodes that Kaji creates by itself",
		Args:  cobra.NoArgs,
		RunE:  show,
	}
	enable := &cobra.Command{
		Use:   "enable",
		Short: "Let the daemon create nodes for waiting work within the budget",
		Long: `Let the daemon create nodes for waiting work within the budget.

This approves the machine types and the caps that the command shows, once for all nodes. The daemon stops before a cap is passed, and asks nobody as long as it stays below.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := refuseAgentApproval(); err != nil {
				return err
			}
			return editConfigAndApply(func(mgr *config.Manager) error {
				cfg := mgr.Config()
				p, _, err := cfg.CloudPool.Resolve(cfg.Cloud)
				if err != nil {
					return err
				}
				if !cmdutil.StructuredOutput() && !cmdutil.FlagQuiet {
					fmt.Fprint(cmdutil.Stdout, poolApproval(p))
				}
				_, err = mgr.SetConfigValue("cloud_pool.enabled", true)
				return err
			})
		},
	}
	disable := &cobra.Command{
		Use:   "disable",
		Short: "Create no more nodes without asking; existing ones stay until they are idle",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return editConfigAndApply(func(mgr *config.Manager) error {
				_, err := mgr.UnsetConfigValue("cloud_pool.enabled")
				return err
			})
		},
	}
	cmd.AddCommand(enable, disable)
	return cmd
}

// poolApproval says what enabling the pool approves.
func poolApproval(p protocol.CloudPool) string {
	var b strings.Builder
	total := 0.0
	for _, a := range p.Accounts {
		var types []string
		for _, t := range slices.Sorted(maps.Keys(p.Types)) {
			if protocol.CloudTypeProvider(t) == a.Provider {
				types = append(types, t)
			}
		}
		fmt.Fprintf(&b, "Account:       %s in %s, at most %s USD per day, with %s\n", a.Ref(), a.Region, protocol.FormatUSD(a.DailyCapUSD), strings.Join(types, ", "))
		total += a.DailyCapUSD
	}
	for _, t := range p.TierNodes() {
		fmt.Fprintf(&b, "%-14s %s %s, %d GB disk, %.3f USD per hour, or %.3f per session at %d at once\n", string(t.Tier)+":", t.Account, t.InstanceType, t.DiskGB, t.HourlyUSD, t.SessionHourlyUSD, t.Sessions)
	}
	fmt.Fprintf(&b, "At most:       %s USD per day and %s USD per hour, all nodes there together, plus traffic\nIdle nodes:    destroyed after %s\n", protocol.FormatUSD(total), protocol.FormatUSD(p.HourlyCapUSD), p.IdleDestroy)
	return b.String()
}

func printCloudStatus(st protocol.CloudStatus, now time.Time) {
	fmt.Printf("%s\n\n", poolLine(st.Pool))
	providers := make([][]string, len(st.Providers))
	for i, p := range st.Providers {
		login := "-"
		if p.Configured {
			login = "stored"
		}
		budget, spent, reserved, hourly := "-", "-", "-", "-"
		if b := p.Budget; b != nil {
			budget, spent, reserved, hourly = formatUSD(b.DailyUSD), formatUSD(b.SpentUSD), formatUSD(b.ReservedUSD), formatUSD(b.HourlyUSD)
			if b.Uncounted > 0 {
				spent += fmt.Sprintf(" + %d without a USD price", b.Uncounted)
			}
		}
		providers[i] = []string{p.Ref(), p.Name, login, p.Region, p.InstanceType, cmdutil.OrDash(p.Image), budget, spent, hourly, reserved}
	}
	cmdutil.PrintTable([]string{"ACCOUNT", "PROVIDER", "CREDENTIALS", "DEFAULT REGION", "DEFAULT TYPE", "DEFAULT IMAGE", "BUDGET/DAY", "SPENT TODAY", "PER HOUR", "IF ALL RUN ON"}, providers)
	fmt.Println()
	if len(st.Nodes) == 0 {
		fmt.Println("No cloud nodes")
		return
	}
	rows := make([][]string, len(st.Nodes))
	for i, n := range st.Nodes {
		idle := "-"
		if n.IdleSince != nil && n.Phase == protocol.CloudNodeReady {
			idle = now.Sub(*n.IdleSince).Round(time.Minute).String()
			if n.OverdueSince != nil {
				idle += fmt.Sprintf(" (OVERDUE by %s)", now.Sub(*n.OverdueSince).Round(time.Minute))
			}
		}
		cost := "-"
		if n.CostUSD != nil {
			cost = formatUSD(*n.CostUSD)
		}
		rows[i] = []string{n.ID, cmdutil.OrDash(n.Spec.Name), n.Spec.AccountRef(), n.Spec.Region, n.Spec.InstanceType, string(n.Phase), formatCloudPrice(n.Price), formatSessionCost(n.CloudSessionCost), cost, idle, cmdutil.OrDash(strings.TrimSpace(cmp.Or(n.Error, n.Detail) + " " + n.Missing))}
	}
	cmdutil.PrintTable([]string{"ID", "NAME", "ACCOUNT", "REGION", "TYPE", "PHASE", "PRICE", "PER SESSION", "COST SO FAR", "IDLE", "DETAIL"}, rows)
}

func formatUSD(v float64) string { return fmt.Sprintf("%.2f USD", v) }

// formatSessionCost is what one session costs per hour while its node is as full as it is meant to be.
func formatSessionCost(c protocol.CloudSessionCost) string {
	if c.SessionHourlyUSD <= 0 {
		return "-"
	}
	return fmt.Sprintf("%.3f USD/h", c.SessionHourlyUSD)
}

// printCloudTiers shows the machines that new nodes get.
func printCloudTiers(tiers []protocol.CloudTier) {
	if len(tiers) == 0 {
		return
	}
	rows := make([][]string, len(tiers))
	for i, t := range tiers {
		cores := "-"
		if t.Cores > 0 {
			cores = strconv.Itoa(t.Cores)
		}
		rows[i] = []string{string(t.Tier), t.Account, t.InstanceType, cores, strconv.Itoa(t.DiskGB) + " GB", strconv.Itoa(t.Sessions), fmt.Sprintf("%.3f USD/h", t.HourlyUSD), formatSessionCost(t.CloudSessionCost)}
	}
	cmdutil.PrintTable([]string{"TIER", "ACCOUNT", "TYPE", "CORES", "DISK", "SESSIONS", "NODE", "PER SESSION"}, rows)
	fmt.Println()
}

func formatCloudPrice(p protocol.CloudPrice) string {
	if !p.Known {
		return "unknown"
	}
	return strconv.FormatFloat(p.Hourly, 'f', -1, 64) + " " + p.Currency + "/h"
}

func newCloudLoginCmd() *cobra.Command {
	var fromEnv bool
	cmd := &cobra.Command{
		Use:   "login <provider>[/<account>]",
		Short: "Store the credentials of a cloud account in the daemon",
		Long: `Store the credentials of a cloud account in the daemon, which keeps them encrypted and shows them to nobody.

A terminal asks for each value without showing it. Otherwise standard input holds a JSON object with the provider's credential fields, or for gcp the service account key file itself. Use credentials that may only manage virtual machines.`,
		Example: "  kaji cloud login aws\n  kaji cloud login aws --from-env\n  kaji cloud login gcp < service-account.json\n  kaji cloud login gcp/work < work-account.json",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			// The prompts come before the timeout starts.
			var p protocol.CloudProvider
			if err := cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				st, err := cl.CloudStatus(ctx)
				if err != nil {
					return err
				}
				p, err = cloudProvider(st, args[0])
				return err
			}); err != nil {
				return err
			}
			credentials, err := readCloudCredentials(p, fromEnv, os.Stdin)
			if err != nil {
				return err
			}
			return cmdutil.WithClient(cloudTimeout, func(ctx context.Context, cl *client.Client) error {
				if err := cl.CloudLogin(ctx, protocol.CloudLoginRequest{Provider: p.ID, Account: p.Account, Credentials: credentials}); err != nil {
					return err
				}
				cmdutil.PrintDone("login", p.Ref(), "The daemon stored the credentials for "+cloudTitle(p)+". The first quote shows whether the provider accepts them.")
				return nil
			})
		},
	}
	cmd.Flags().BoolVar(&fromEnv, "from-env", false, "Read the values from the provider's usual environment variables")
	return cmd
}

// cloudTitle names an account for people.
func cloudTitle(p protocol.CloudProvider) string {
	if p.Account == "" {
		return p.Name
	}
	return p.Name + " (" + p.Account + ")"
}

// cloudProvider finds an account by its name, such as aws or gcp/work.
func cloudProvider(st protocol.CloudStatus, ref string) (protocol.CloudProvider, error) {
	provider, account, err := protocol.SplitCloudAccount(ref)
	if err != nil {
		return protocol.CloudProvider{}, err
	}
	refs := make([]string, len(st.Providers))
	known := false
	for i, p := range st.Providers {
		if p.Ref() == ref {
			return p, nil
		}
		refs[i] = p.Ref()
		known = known || p.ID == provider
	}
	if known && account != "" {
		return protocol.CloudProvider{}, cmp.Or(accountsSupported(st), protocol.UnknownCloudAccount(provider, account))
	}
	return protocol.CloudProvider{}, fmt.Errorf("unknown cloud provider %q; choose one of %s", ref, strings.Join(refs, ", "))
}

// accountsSupported refuses a daemon that predates named accounts: it would ignore the name and use the provider's default account.
func accountsSupported(st protocol.CloudStatus) error {
	if len(st.Pool.Accounts) == 0 {
		return errors.New("the daemon is older than this command and knows one account per provider; update it first")
	}
	return nil
}

// namedAccount splits the name of an account, and checks that the daemon knows named ones if it is one.
func namedAccount(ctx context.Context, cl *client.Client, ref string) (provider, account string, err error) {
	provider, account, err = protocol.SplitCloudAccount(ref)
	if err != nil || account == "" {
		return provider, account, err
	}
	st, err := cl.CloudStatus(ctx)
	if err != nil {
		return "", "", err
	}
	return provider, account, accountsSupported(st)
}

// cloudQuote asks for the price of a node in an account, or with "" where the pool chooses.
func cloudQuote(ctx context.Context, cl *client.Client, ref string, req protocol.CloudQuoteRequest) (protocol.CloudQuote, error) {
	var err error
	if req.Spec.Provider, req.Spec.Account, err = namedAccount(ctx, cl, ref); err != nil {
		return protocol.CloudQuote{}, err
	}
	if info := cl.ServerInfo(); req.Spec.Tier != "" && !info.Features.TaskTiers {
		return protocol.CloudQuote{}, fmt.Errorf("the daemon %s is too old for --tier; update it first", info.Version)
	}
	return cl.CloudQuote(ctx, req)
}

func readCloudCredentials(p protocol.CloudProvider, fromEnv bool, in *os.File) (map[string]string, error) {
	out := map[string]string{}
	if fromEnv {
		for _, f := range p.Fields {
			if out[f.Name] = os.Getenv(f.Env); out[f.Name] == "" {
				return nil, fmt.Errorf("%s is not set", f.Env)
			}
		}
		return out, nil
	}
	if term.IsTerminal(int(in.Fd())) {
		if p.ID == "gcp" {
			return nil, fmt.Errorf("a service account key is a file; run `kaji cloud login %s < key.json`", p.Ref())
		}
		for _, f := range p.Fields {
			v, err := toolcmd.ReadSecretValue(in, os.Stderr, f.Label)
			if err != nil {
				return nil, err
			}
			out[f.Name] = v
		}
		return out, nil
	}
	raw, err := toolcmd.ReadSecretValue(in, os.Stderr, p.Name)
	if err != nil {
		return nil, err
	}
	if len(p.Fields) == 1 {
		out[p.Fields[0].Name] = raw
		return out, nil
	}
	if jsonv2.Unmarshal([]byte(raw), &out, jsonv1.DefaultOptionsV1()) != nil {
		// The parser's error could quote the credentials.
		names := make([]string, len(p.Fields))
		for i, f := range p.Fields {
			names[i] = f.Name
		}
		return nil, fmt.Errorf("standard input has to be a JSON object with the text fields %s", strings.Join(names, ", "))
	}
	return out, nil
}

func newCloudLogoutCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "logout <provider>[/<account>]",
		Short: "Make the daemon forget the credentials of a cloud account",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				provider, account, err := namedAccount(ctx, cl, args[0])
				if err != nil {
					return err
				}
				if err := cl.CloudLogout(ctx, protocol.CloudLogoutRequest{Provider: provider, Account: account}); err != nil {
					return err
				}
				cmdutil.PrintDone("logout", args[0], "The daemon forgot the credentials for "+args[0])
				return nil
			})
		},
	}
}

// cloudSpecFlags describe a node on the command line.
type cloudSpecFlags struct {
	spec      protocol.CloudNodeSpec
	idle      string
	setupFile string
}

func (f *cloudSpecFlags) bind(cmd *cobra.Command) {
	fs := cmd.Flags()
	fs.StringVar(&f.spec.Name, "name", "", "Name of the node")
	fs.StringVar(&f.spec.Region, "region", "", "Region (default: the account's, see `kaji cloud list`)")
	fs.StringVar(&f.spec.Zone, "zone", "", "Zone in the region")
	fs.StringVar(&f.spec.InstanceType, "type", "", "Machine type (default: see `kaji cloud list`)")
	fs.StringVar((*string)(&f.spec.Tier), "tier", "", "Work the node is for, which chooses its machine type and disk: light (2 cores), standard (4) or heavy (8); --type and --disk go first")
	fs.IntVar(&f.spec.DiskGB, "disk", 0, "Disk size in GB (default: cloud_pool.disk_gb, or 100, and 160 for a heavy node)")
	fs.StringVar(&f.spec.Subnet, "subnet", "", "Subnet of your account; for tencent VPC/SUBNET")
	fs.StringVar(&f.spec.SecurityGroup, "security-group", "", "Security group that allows SSH from the daemon; for gcp a network tag")
	fs.StringVar(&f.spec.Image, "image", "", "Image layer to start from: base, go, node, rust, python, a name in cloud.<provider>.images of config.yaml, or ubuntu for plain Ubuntu (default: chosen by the project)")
	fs.StringVar(&f.spec.Project, "project", "", "Project that the node is for, by ID, name or folder; its kaji.yaml and language choose the image (default: the project of --repo)")
	fs.StringVar(&f.idle, "idle", "", "Destroy the node after this long without work, such as 45m, or never (default: cloud_pool.idle_destroy, 30m)")
	fs.StringVar(&f.spec.Repo, "repo", "", "Repository to clone on the node, so that work for it can be placed there")
	fs.StringVar(&f.setupFile, "setup", "", "Shell script to run on the node before it takes work (default: cloud_pool.setup_file)")
	fs.BoolVar(&f.spec.Exclusive, "exclusive", false, "Keep automatic placement off the node, so that only work that names it runs there")
}

func (f *cloudSpecFlags) request() (protocol.CloudQuoteRequest, error) {
	req := protocol.CloudQuoteRequest{Spec: f.spec}
	if err := f.spec.Tier.Validate(); err != nil {
		return req, fmt.Errorf("--tier: %w", err)
	}
	switch f.idle {
	case "":
	case "never":
		req.Spec.IdleMinutes = protocol.CloudIdleNever
	default:
		d, err := cmdutil.ParseDurationFlag("--idle", f.idle)
		if err != nil {
			return req, err
		}
		if d < time.Minute || d%time.Minute != 0 {
			return req, errors.New("--idle takes whole minutes, or never")
		}
		req.Spec.IdleMinutes = int(d / time.Minute)
	}
	if f.setupFile != "" {
		b, err := os.ReadFile(f.setupFile)
		if err != nil {
			return req, err
		}
		req.Setup = string(b)
	}
	return req, nil
}

func printCloudQuote(q protocol.CloudQuote) {
	place := q.Spec.Region
	if q.Spec.Zone != "" {
		place += ", " + q.Spec.Zone
	}
	idle := "never destroyed by itself"
	if q.Spec.IdleMinutes > 0 {
		idle = "destroyed after " + (time.Duration(q.Spec.IdleMinutes) * time.Minute).String() + " without work"
	}
	fmt.Printf("quote:    %s, valid until %s\n", q.ID, q.ExpiresAt.Local().Format(time.TimeOnly))
	fmt.Printf("machine:  %s %s (%s), %d GB disk, %s\n", q.Spec.AccountRef(), q.Spec.InstanceType, q.Arch, q.Spec.DiskGB, place)
	if q.Spec.Image != "" {
		image := q.Spec.Image
		if q.ImageNote != "" {
			image += ", " + q.ImageNote
		}
		fmt.Printf("image:    %s\n", image)
	}
	if q.EveryAPIQuotaUSD == protocol.UnlimitedEveryAPIQuotaUSD {
		fmt.Println("everyapi: a token of its own without a spending limit, revoked with the node")
	} else if q.EveryAPIQuotaUSD > 0 {
		fmt.Printf("everyapi: a token of its own that may spend %s, revoked with the node\n", formatUSD(q.EveryAPIQuotaUSD))
	}
	fmt.Printf("price:    %s\n", formatCloudPrice(q.Price))
	if q.SessionHourlyUSD > 0 {
		fmt.Printf("session:  %s, with disk and address, at %d at once\n", formatSessionCost(q.CloudSessionCost), q.Sessions)
	}
	if q.Price.Note != "" {
		fmt.Printf("note:     %s\n", q.Price.Note)
	}
	fmt.Printf("lifetime: %s\n", idle)
	if q.Covered {
		fmt.Println("budget:   the pool covers it")
	} else if q.NotCovered != "" {
		fmt.Printf("budget:   needs your approval, as %s\n", q.NotCovered)
	}
}

func newCloudQuoteCmd() *cobra.Command {
	var f cloudSpecFlags
	cmd := &cobra.Command{
		Use:   "quote [provider[/account]]",
		Short: "Show what a cloud node would cost, without creating it",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			req, err := f.request()
			if err != nil {
				return err
			}
			return cmdutil.WithClient(cloudTimeout, func(ctx context.Context, cl *client.Client) error {
				q, err := cloudQuote(ctx, cl, strings.Join(args, ""), req)
				if err != nil {
					return err
				}
				cmdutil.PrintOutput(q, func() {
					printCloudQuote(q)
					fmt.Printf("\nAccept it with: %s\n", cloudApproveCommand(q))
				})
				return nil
			})
		},
	}
	f.bind(cmd)
	return cmd
}

func approvalFlag(p protocol.CloudPrice) string {
	if !p.Known {
		return "--accept-unknown-price"
	}
	return fmt.Sprintf("--price %q", strconv.FormatFloat(p.Hourly, 'f', -1, 64)+" "+p.Currency)
}

// refuseAgentApproval keeps an agent from accepting a price by itself. It is a guard against eagerness, not a boundary: a program with the user's rights can clear the variable.
func refuseAgentApproval() error {
	if os.Getenv("KAJI_SESSION_ID") != "" {
		return errors.New("a session cannot approve what cloud nodes cost; ask the user to run this command")
	}
	return nil
}

// parseCloudPrice reads an amount per hour with its currency, such as "0.20 USD".
func parseCloudPrice(flag, s string) (float64, string, error) {
	amount, currency, _ := strings.Cut(strings.TrimSpace(s), " ")
	v, err := strconv.ParseFloat(amount, 64)
	currency = strings.ToUpper(strings.TrimSpace(currency))
	if err != nil || !(v >= 0 && v < 1e9) || len(currency) != 3 {
		return 0, "", fmt.Errorf("--%s takes an amount per hour and its currency, such as \"0.20 USD\"", flag)
	}
	return v, currency, nil
}

func cloudApproveCommand(q protocol.CloudQuote) string {
	return fmt.Sprintf("kaji cloud approve %s %s%s", q.ID, approvalFlag(q.Price), cmdutil.OnArg())
}

func cloudCreatedLine(id string) string {
	return fmt.Sprintf("Creating cloud node %s. Follow it with `kaji cloud list%s`; it takes work once it is ready.", id, cmdutil.OnArg())
}

func cloudDestroyLine(node string, forget bool) string {
	if forget {
		return "Forgot " + node + "; check in your cloud account that its machine is gone"
	}
	return "Destroying " + node + "; it leaves `kaji cloud list" + cmdutil.OnArg() + "` once its machine is gone"
}

func printCloudNode(n protocol.CloudNode) {
	cmdutil.PrintOutput(n, func() {
		if n.Spec.BuildsImage {
			fmt.Println(cloudImageLine(n))
			return
		}
		fmt.Println(cloudCreatedLine(n.ID))
	})
}

func newCloudApproveCmd() *cobra.Command {
	var price string
	var unknown bool
	cmd := &cobra.Command{
		Use:   "approve <quote>",
		Short: "Accept the price of a quote and create its node",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := refuseAgentApproval(); err != nil {
				return err
			}
			req := protocol.CloudApproveRequest{QuoteID: args[0], AcceptUnknownPrice: unknown}
			if price != "" {
				var err error
				if req.Hourly, req.Currency, err = parseCloudPrice("price", price); err != nil {
					return err
				}
			}
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				n, err := cl.CloudApprove(ctx, req)
				if err != nil {
					return err
				}
				printCloudNode(n)
				return nil
			})
		},
	}
	cmd.Flags().StringVar(&price, "price", "", "The price you accept, exactly as the quote names it, such as \"0.0832 USD\"")
	cmd.Flags().BoolVar(&unknown, "accept-unknown-price", false, "Accept a quote whose price the provider did not tell")
	cmd.MarkFlagsOneRequired("price", "accept-unknown-price")
	cmd.MarkFlagsMutuallyExclusive("price", "accept-unknown-price")
	return cmd
}

// cloudAcceptFlags accept the price of a machine on the command line.
type cloudAcceptFlags struct {
	maxHourly string
	unknown   bool
}

func (f *cloudAcceptFlags) bind(cmd *cobra.Command) {
	cmd.Flags().StringVar(&f.maxHourly, "max-hourly", "", "Accept a price up to this without asking, such as \"0.20 USD\"")
	cmd.Flags().BoolVar(&f.unknown, "accept-unknown-price", false, "Accept without asking when the provider does not tell the price")
}

// create asks for the price of a machine and creates it if the pool covers it or the price is accepted.
func (f *cloudAcceptFlags) create(ref string, req protocol.CloudQuoteRequest) error {
	var limit float64
	var currency string
	var err error
	if f.maxHourly != "" {
		if limit, currency, err = parseCloudPrice("max-hourly", f.maxHourly); err != nil {
			return err
		}
	}
	var q protocol.CloudQuote
	if err := cmdutil.WithClient(cloudTimeout, func(ctx context.Context, cl *client.Client) error {
		if q, err = cloudQuote(ctx, cl, ref, req); err == nil && req.Spec.BuildsImage && !q.Spec.BuildsImage {
			err = errors.New("the daemon is too old to make images; update it first")
		}
		return err
	}); err != nil {
		return err
	}
	if !cmdutil.StructuredOutput() && !cmdutil.FlagQuiet {
		cmdutil.PrintForPeople(func() { printCloudQuote(q) })
	}
	create := func(req protocol.CloudApproveRequest) error {
		req.QuoteID = q.ID
		return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
			n, err := cl.CloudApprove(ctx, req)
			if err != nil {
				return err
			}
			printCloudNode(n)
			return nil
		})
	}
	if q.Covered {
		return create(protocol.CloudApproveRequest{WithinBudget: true})
	}
	if err := refuseAgentApproval(); err != nil {
		return err
	}
	interactive := term.IsTerminal(int(os.Stdin.Fd())) && !cmdutil.StructuredOutput()
	if !interactive && f.maxHourly == "" && !f.unknown {
		return errors.New("nobody can be asked to accept the price here; pass --max-hourly, or use `kaji cloud quote` and `kaji cloud approve`")
	}
	accepted, err := acceptsCloudPrice(q.Price, f.maxHourly != "", limit, currency, f.unknown)
	if err != nil {
		return err
	}
	if !accepted {
		if !interactive {
			return errors.New("the price was not accepted; nothing was created")
		}
		if !cmdutil.Confirm("Create this machine for " + formatCloudPrice(q.Price) + "?") {
			return errors.New("nothing was created")
		}
	}
	return create(protocol.CloudApproveRequest{Hourly: q.Price.Hourly, Currency: q.Price.Currency, AcceptUnknownPrice: !q.Price.Known})
}

func newCloudCreateCmd() *cobra.Command {
	var f cloudSpecFlags
	var accept cloudAcceptFlags
	cmd := &cobra.Command{
		Use:   "create [provider[/account]]",
		Short: "Create a cloud node within the pool's budget, or after you accept its price",
		Long: `Create a cloud node within the pool's budget, or after you accept its price.

Without a provider the node goes to the account of the pool that has the most of today's budget left. A node that the approved pool covers is created without a question. For any other the command shows the price and asks. Without a terminal, --max-hourly accepts any price up to a limit.

At aws and gcp a node has Claude Code, Codex, Antigravity and Pi, signed in through EveryAPI with a token of its own, and the tools of the project's language; use --image to choose. Elsewhere it is plain Ubuntu unless you name an image. Placement gives it work only when it has what the work needs: --repo clones a repository, --setup runs a script of yours.`,
		Example: "  kaji cloud create --repo git@github.com:acme/app.git\n  kaji cloud create --exclusive --type c7i.xlarge --image go\n  kaji cloud create gcp --type e2-standard-4 --idle 1h --max-hourly \"0.20 USD\"",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			req, err := f.request()
			if err != nil {
				return err
			}
			return accept.create(strings.Join(args, ""), req)
		},
	}
	f.bind(cmd)
	accept.bind(cmd)
	return cmd
}

// acceptsCloudPrice reports whether the flags accept a price already. A price above the limit is an error even when someone could be asked, since the limit was the answer.
func acceptsCloudPrice(p protocol.CloudPrice, limited bool, limit float64, currency string, unknown bool) (bool, error) {
	switch {
	case !p.Known:
		return unknown, nil
	case !limited:
		return false, nil
	case p.Currency != currency:
		return false, fmt.Errorf("the price is in %s, but --max-hourly is in %s; nothing was created", p.Currency, currency)
	case p.Hourly > limit:
		return false, fmt.Errorf("the price of %s is above --max-hourly; nothing was created", formatCloudPrice(p))
	}
	return true, nil
}

func newCloudDestroyCmd() *cobra.Command {
	var force, forget bool
	cmd := &cobra.Command{
		Use:   "destroy <node>",
		Short: "Destroy a cloud node with everything on it, or dismiss a failed one",
		Long: `Destroy a cloud node with everything on it, or dismiss a failed one. The sessions that ran on the node go with it.

The command refuses while the node works or holds changes, commits or stashes that exist nowhere else.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmdutil.WithClient(cloudTimeout, func(ctx context.Context, cl *client.Client) error {
				if err := cl.CloudDestroy(ctx, protocol.CloudDestroyRequest{NodeID: args[0], Force: force, Forget: forget}); err != nil {
					return err
				}
				cmdutil.PrintDone("destroy", args[0], cloudDestroyLine(args[0], forget))
				return nil
			})
		},
	}
	cmd.Flags().BoolVar(&force, "force", false, "Destroy it even if it works, holds unsaved work or does not answer")
	cmd.Flags().BoolVar(&forget, "forget", false, "Drop a node whose destruction keeps failing; its machine may go on costing money")
	return cmd
}
