package protocol

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

// CloudPoolProviders are the providers that the pool works with. It has to be able to stop their machines and to know what their disks and addresses cost.
var CloudPoolProviders = []string{"aws", "gcp", "azure"}

// defaultCloudPrefer is the order in which the pool uses the providers unless cloud_pool.prefer names another.
// AWS and GCP are preferred so their available quota is used before Azure.
var defaultCloudPrefer = []string{"aws", "gcp", "azure"}

// CloudPoolConfig lets the daemon create and destroy cloud nodes by itself, within a list of machine types and the budgets of some accounts, which the user approves once. The region, the usual machine type and the daily budget are those of each account in DaemonConfig.Cloud. A setting that is left out takes its default, so config.yaml holds only what differs. All amounts are US dollars.
type CloudPoolConfig struct {
	// Enabled is the approval of the types and the budget. Without it every node needs an approval of its own.
	Enabled bool `yaml:"enabled,omitempty"`
	// Accounts are the accounts that nodes are created in, such as aws and gcp/work (see CloudAccountRef). Prefer decides which of them gets a new node. Without a list they are the default account of Provider, or else of every provider of the pool. One without credentials is passed over.
	Accounts []string `yaml:"accounts,omitempty"`
	Provider string   `yaml:"provider,omitempty"`
	// Prefer lists providers in the order in which new nodes use them: the accounts of a later one get a node only when those of an earlier one cannot have it. Among the accounts of one provider, and among the providers that are not listed and come last, the one with the most budget left goes first. An empty list goes by the budget alone.
	Prefer *[]string `yaml:"prefer,omitempty"`
	// Types are the machine types that may be created, with the highest price per hour that is accepted. A list here replaces the default one, for all providers.
	Types map[string]float64 `yaml:"types,omitempty"`
	// Tiers names the machine types of the tiers light and heavy, the first one of each provider that can be had. All have to be in Types. A tier that is left out has a type for each provider by default, and the type of standard work is the instance_type of the account.
	Tiers  map[TaskTier][]string `yaml:"tiers,omitempty"`
	DiskGB *int                  `yaml:"disk_gb,omitempty"`
	// DiskGBMonthUSD and AddressHourUSD are what a node costs on top of its type: its disk, per GB and month, and its public address, per hour. Each provider has a default of its own; a value here is for all of them.
	DiskGBMonthUSD *float64 `yaml:"disk_gb_month_usd,omitempty"`
	AddressHourUSD *float64 `yaml:"address_hour_usd,omitempty"`
	// DailyAlertUSD is reported once a day for each account that passes it; 0 reports nothing.
	DailyAlertUSD *float64 `yaml:"daily_alert_usd,omitempty"`
	// HourlyCapUSD bounds what the running nodes of all accounts cost together per hour. Without it the cap follows the daily budgets; see hourlyCapFor.
	HourlyCapUSD *float64 `yaml:"hourly_cap_usd,omitempty"`
	// IdleDestroy is how long a node may be without work, such as 30m.
	IdleDestroy string `yaml:"idle_destroy,omitempty"`
	// SessionsPerNode is how much waiting work one new node is created for. One with SmallHostCores or fewer is created for one piece.
	SessionsPerNode *int `yaml:"sessions_per_node,omitempty"`
	// Providers are the agent providers a node is meant for. It takes work once at least one is ready, and only for those that are.
	Providers *[]string `yaml:"providers,omitempty"`
	// OverflowOnly keeps sessions on the user's own computers, where the agents are signed in to their subscriptions. A node gets one only while none of them has a free slot, and runs its agent through EveryAPI (see OverflowProvider). Builds of those sessions run on the nodes all the same, see SandboxJob.
	OverflowOnly bool `yaml:"overflow_only,omitempty"`
	// Projects are repositories every node clones, besides the one of the work it is created for.
	Projects *[]string `yaml:"projects,omitempty"`
	// GitHub is deploy_key, which gives each node a key of its own for each of its repositories, or off. With GitHubApp nodes get its tokens in place of keys.
	GitHub string `yaml:"github,omitempty"`
	// GitHubApp is an app of the user, installed on the repositories of the nodes. With it a node gets tokens that end after an hour and may do what the app may: read, open pull requests, and with Contents: write push and merge. It gets no deploy key then.
	GitHubApp CloudGitHubApp `yaml:"github_app,omitempty"`
	// ReadRepos are further GitHub repositories, as owner/repo, that every node may read with a token of GitHubApp, such as private Go modules of the projects.
	ReadRepos *[]string `yaml:"read_repos,omitempty"`
	// SetupFile is a shell script on the daemon's computer that runs on every new node before it takes work.
	SetupFile string `yaml:"setup_file,omitempty"`
	// Tailscale has every new node join the user's tailnet as an ephemeral device. All that the daemon does with the node from then on, builds included, goes to its address there.
	Tailscale CloudTailscale `yaml:"tailscale,omitempty"`
}

// CloudTailscale names an OAuth client of the user's tailnet with the scopes auth_keys and devices:core, both for writing. SecretFile holds its secret on the daemon's computer and Tag, which the client has to own, is what the nodes are in the access rules of the tailnet.
type CloudTailscale struct {
	ClientID   string `yaml:"client_id,omitempty"`
	SecretFile string `yaml:"secret_file,omitempty"`
	Tag        string `yaml:"tag,omitempty"`
}

// DefaultCloudTailscaleTag is the tag of the nodes unless cloud_pool.tailscale.tag names another.
const DefaultCloudTailscaleTag = "tag:kaji-node"

// CloudGitHubApp names a GitHub App with at least the permissions Pull requests: write and Contents: read. KeyFile is its private key on the daemon's computer.
type CloudGitHubApp struct {
	ID      int64  `yaml:"id,omitempty"`
	KeyFile string `yaml:"key_file,omitempty"`
}

// Values of cloud_pool.github.
const (
	CloudGitHubDeployKey = "deploy_key"
	CloudGitHubOff       = "off"
	// CloudGitHubAppToken is what deploy_key resolves to with cloud_pool.github_app. It is no value of its own in the configuration.
	CloudGitHubAppToken = "app_token"
)

// CloudPoolAccount is an account of the pool with the settings that its configuration gives it.
type CloudPoolAccount struct {
	Provider, Account string
	Region            string
	DefaultType       string
	DailyCapUSD       float64
}

// Ref names the account; see CloudAccountRef.
func (a CloudPoolAccount) Ref() string { return CloudAccountRef(a.Provider, a.Account) }

// CloudPool holds the settings in force.
type CloudPool struct {
	Enabled bool
	// Accounts has at least one entry.
	Accounts []CloudPoolAccount
	// Prefer lists providers; see CloudPoolConfig.
	Prefer []string
	Types  map[string]float64
	// Tiers are the types that the configuration names for a tier; see TierTypes.
	Tiers map[TaskTier][]string
	// DiskGB is the disk of a node for standard work, and with DiskSet of every node.
	DiskGB  int
	DiskSet bool
	// DiskGBMonthUSD and AddressHourUSD are by provider, for those of CloudPoolProviders.
	DiskGBMonthUSD  map[string]float64
	AddressHourUSD  map[string]float64
	DailyAlertUSD   float64
	HourlyCapUSD    float64
	IdleDestroy     time.Duration
	SessionsPerNode int
	Providers       []string
	OverflowOnly    bool
	Projects        []string
	GitHub          string
	GitHubApp       CloudGitHubApp
	ReadRepos       []string
	SetupFile       string
	// Tailscale is empty when nodes join no tailnet, and has a Tag otherwise.
	Tailscale CloudTailscale
}

// Where a setting in force comes from.
const (
	SettingDefault = "default"
	SettingConfig  = "config.yaml"
)

// CloudPoolSetting is one setting in force. Path is its key for `kaji daemon config set`.
type CloudPoolSetting struct {
	Path   string `json:"path"`
	Value  string `json:"value"`
	Source string `json:"source"`
}

// cloudPoolDefaults are what the pool knows about a provider: its default region, with the on-demand prices for Linux there of December 2026.
var cloudPoolDefaults = map[string]struct {
	region, machineType string
	// light and heavy are the types of these tiers; machineType is that of the standard one.
	light, heavy  string
	types         map[string]float64
	disk, address float64
}{
	"aws": {DefaultAWSRegion, DefaultAWSInstanceType, "t3.medium", "c7i.2xlarge", map[string]float64{
		"t3.small": 0.0272, "t3.medium": 0.0544, "t3.large": 0.1088, "t3.xlarge": 0.2176,
		"c7i.large": 0.11235, "c7i.xlarge": 0.2247, "c7i.2xlarge": 0.4494, "m7i.xlarge": 0.2604,
	}, 0.096, 0.005},
	"gcp": {DefaultGCPRegion, DefaultGCPInstanceType, "e2-standard-2", "e2-standard-8", map[string]float64{
		"e2-small": 0.0215, "e2-medium": 0.043, "e2-standard-2": 0.086, "e2-standard-4": 0.172, "e2-standard-8": 0.344,
		"n2-standard-2": 0.1246, "n2-standard-4": 0.2492,
	}, 0.13, 0.005},
	// The disk is a Standard SSD, whose price per GB is that of its whole size; see CloudBilledDiskGB.
	"azure": {DefaultAzureRegion, DefaultAzureInstanceType, "Standard_B2als_v2", "Standard_D8s_v5", map[string]float64{
		"Standard_B2als_v2": 0.0376,
		"Standard_B2s":      0.0416, "Standard_B2ms": 0.0832, "Standard_B4ms": 0.166,
		"Standard_D2as_v5": 0.086, "Standard_D4as_v5": 0.172, "Standard_D2s_v5": 0.096, "Standard_D4s_v5": 0.192, "Standard_D8s_v5": 0.384,
	}, 0.075, 0.005},
}

// CloudTypeProvider tells which provider of the pool a machine type belongs to: all types of AWS have a dot in their name, such as t3.large, those of Azure start with Standard_, and those of Google Cloud have dashes only, such as e2-medium.
func CloudTypeProvider(machineType string) string {
	if strings.HasPrefix(machineType, "Standard_") {
		return "azure"
	}
	if strings.Contains(machineType, "-") && !strings.Contains(machineType, ".") {
		return "gcp"
	}
	return "aws"
}

// CloudTypeCores is how many vCPUs a machine type of the pool's providers has by its name, 0 when the name does not tell. Types that share cores count with those they show.
func CloudTypeCores(machineType string) int {
	number := func(s string) int {
		end := 0
		for end < len(s) && s[end] >= '0' && s[end] <= '9' {
			end++
		}
		n, _ := strconv.Atoi(s[:end])
		return n
	}
	switch CloudTypeProvider(machineType) {
	case "azure":
		return number(strings.TrimLeft(strings.TrimPrefix(machineType, "Standard_"), "ABCDEFGHIJKLMNOPQRSTUVWXYZ"))
	case "gcp":
		// family-kind-cores, such as n2-standard-4, or n2-custom-4-8192 with the memory last.
		parts := strings.Split(machineType, "-")
		switch {
		case parts[1] == "micro" || parts[1] == "small" || parts[1] == "medium":
			return 2
		case len(parts) > 2:
			return number(parts[2])
		}
		return 0
	}
	_, size, _ := strings.Cut(machineType, ".")
	switch size {
	case "nano", "micro", "small", "medium", "large":
		return 2 // some have one
	case "xlarge":
		return 4
	}
	if n, ok := strings.CutSuffix(size, "xlarge"); ok {
		return 4 * number(n)
	}
	return 0
}

// SmallCloudType reports whether a machine type is known to be too small for builds; see SmallHostCores.
func SmallCloudType(machineType string) bool {
	cores := CloudTypeCores(machineType)
	return cores > 0 && cores <= SmallHostCores
}

// DefaultCloudDiskGB is the disk of a node with the default two sessions.
const DefaultCloudDiskGB = 100

const (
	cloudDiskBaseGB       = 40
	cloudDiskPerSessionGB = 30
)

// CloudDiskGBForSessions returns the default root disk for a pool node, never less than DefaultCloudDiskGB: the build cache, the clone and an Android device take the same room for one session as for two. The base covers Ubuntu, the image tools, and the free-space reserve; each session gets room for its checkout, compiler work files, and a share of the build cache.
func CloudDiskGBForSessions(sessions int) int {
	return max(cloudDiskBaseGB+sessions*cloudDiskPerSessionGB, DefaultCloudDiskGB)
}

// A node for heavy work is meant for HeavyCloudSessions, as one large build uses most of its cores, and has a disk with room for the output of such builds.
const (
	HeavyCloudSessions = 2
	HeavyCloudDiskGB   = 160
)

// TierDiskGB is the disk of a node for work of a tier.
func (p CloudPool) TierDiskGB(tier TaskTier) int {
	switch {
	case p.DiskSet || tier == TaskTierStandard || tier == "":
		return p.DiskGB
	case tier == TaskTierHeavy:
		return max(p.DiskGB, HeavyCloudDiskGB)
	}
	return DefaultCloudDiskGB
}

// SessionsOn is how many sessions a node with this machine type is meant for.
func (p CloudPool) SessionsOn(machineType string) int {
	switch cores := CloudTypeCores(machineType); {
	case SmallCloudType(machineType):
		return 1
	case cores >= HeavyHostCores:
		return HeavyCloudSessions
	}
	return max(p.SessionsPerNode, 1)
}

// SessionCost shares what a node costs per hour among the sessions it is meant for.
func (p CloudPool) SessionCost(machineType string, hourly float64) CloudSessionCost {
	n := p.SessionsOn(machineType)
	return CloudSessionCost{Sessions: n, SessionHourlyUSD: hourly / float64(n)}
}

// TierType is the machine type for work of a tier in an account: the approved one, or else the default one of its provider, which a person can still approve. It is empty when Kaji knows none.
func (p CloudPool) TierType(provider string, tier TaskTier) string {
	if tier != TaskTierLight && tier != TaskTierHeavy {
		return ""
	}
	if names := p.TierTypes(CloudPoolAccount{Provider: provider}, tier); len(names) > 0 {
		return names[0]
	}
	if d := cloudPoolDefaults[provider]; tier == TaskTierHeavy {
		return d.heavy
	} else {
		return d.light
	}
}

// TierNodes lists the node that each account gives work of each tier, as long as its first choice can be had.
func (p CloudPool) TierNodes() []CloudTier {
	var out []CloudTier
	for _, tier := range TaskTiers {
		accounts := slices.Clone(p.Accounts)
		rank := func(a CloudPoolAccount) int {
			if i := slices.Index(p.Prefer, a.Provider); i >= 0 {
				return i
			}
			return len(p.Prefer)
		}
		slices.SortStableFunc(accounts, func(a, b CloudPoolAccount) int { return cmp.Compare(rank(a), rank(b)) })
		for _, a := range accounts {
			name := a.DefaultType
			if names := p.TierTypes(a, tier); len(names) > 0 {
				name = names[0]
			}
			t := CloudTier{Tier: tier, Account: a.Ref(), InstanceType: name, Cores: CloudTypeCores(name), DiskGB: p.TierDiskGB(tier)}
			t.HourlyUSD = p.Types[name] + p.DiskHourly(a.Provider, t.DiskGB) + p.AddressHourUSD[a.Provider]
			t.CloudSessionCost = p.SessionCost(name, t.HourlyUSD)
			out = append(out, t)
		}
	}
	return out
}

// TierTypes lists the approved machine types for work of a tier in an account, the first choice first. Without one the tier uses the default type of the account, which is all there is for standard work.
func (p CloudPool) TierTypes(a CloudPoolAccount, tier TaskTier) []string {
	names := p.Tiers[tier]
	configured := len(names) > 0
	d := cloudPoolDefaults[a.Provider]
	switch {
	case tier != TaskTierLight && tier != TaskTierHeavy:
		return []string{a.DefaultType}
	case configured:
	case tier == TaskTierLight:
		names = []string{d.light}
	default:
		// After the default one, whatever else has the cores.
		names = slices.SortedFunc(maps.Keys(p.Types), func(a, b string) int {
			return cmp.Or(cmp.Compare(p.Types[a], p.Types[b]), strings.Compare(a, b))
		})
		names = slices.DeleteFunc(names, func(name string) bool { return name == d.heavy || CloudTypeCores(name) < HeavyHostCores })
		names = append([]string{d.heavy}, names...)
	}
	var out []string
	for _, name := range names {
		if _, ok := p.Types[name]; ok && CloudTypeProvider(name) == a.Provider {
			out = append(out, name)
		}
	}
	return out
}

// leastHourlyCapUSD is the hourly cap of a pool whose daily budgets are small, so that several nodes can run at once for a while.
const leastHourlyCapUSD = 3

// hourlyCapFor is the hourly cap unless cloud_pool.hourly_cap_usd names one: in whole dollars, what it takes to use the daily budgets of all accounts around the clock. A lower one would leave a part of what the user approved out of reach.
func hourlyCapFor(accounts []CloudPoolAccount) float64 {
	daily := 0.0
	for _, a := range accounts {
		daily += a.DailyCapUSD
	}
	return max(leastHourlyCapUSD, math.Ceil(daily/24))
}

func defaultCloudPool() CloudPool {
	return CloudPool{
		Types: map[string]float64{}, DiskGB: DefaultCloudDiskGB, DiskGBMonthUSD: map[string]float64{}, AddressHourUSD: map[string]float64{},
		DailyAlertUSD: 20, HourlyCapUSD: leastHourlyCapUSD,
		IdleDestroy: 30 * time.Minute, SessionsPerNode: 2,
		Providers: []string{EveryAPIClaudeProviderID, EveryAPICodexProviderID, EveryAPIAntigravityProviderID, EveryAPIPiProviderID, EveryAPIOpenCodeProviderID},
		GitHub:    CloudGitHubDeployKey,
		Prefer:    defaultCloudPrefer,
	}
}

// hoursPerMonth is what providers divide a monthly price by.
const hoursPerMonth = 730

// CloudBilledDiskGB is the size of the disk that a provider makes and bills for one of at least gb. Azure has fixed sizes, each twice the one before, and bills a disk of 100 GB as one of 128.
func CloudBilledDiskGB(provider string, gb int) int {
	if provider != "azure" || gb <= 0 {
		return gb
	}
	size := 32 // the smallest that holds Ubuntu
	for size < gb {
		size *= 2
	}
	return size
}

// DiskHourly is what a disk costs per hour, whether its machine runs or not. It is 0 at a provider whose price is not known.
func (p CloudPool) DiskHourly(provider string, gb int) float64 {
	return float64(CloudBilledDiskGB(provider, gb)) * p.DiskGBMonthUSD[provider] / hoursPerMonth
}

// StoppedHourly is what a node goes on costing per hour while its machine is stopped: its disk, and at Azure its address too, which it keeps there.
func (p CloudPool) StoppedHourly(provider string, diskGB int) float64 {
	hourly := p.DiskHourly(provider, diskGB)
	if provider == "azure" {
		hourly += p.AddressHourUSD[provider]
	}
	return hourly
}

// Account returns the account of the pool that a spec names.
func (p CloudPool) Account(ref string) (CloudPoolAccount, bool) {
	i := slices.IndexFunc(p.Accounts, func(a CloudPoolAccount) bool { return a.Ref() == ref })
	if i < 0 {
		return CloudPoolAccount{}, false
	}
	return p.Accounts[i], true
}

// AccountRefs names the accounts of the pool.
func (p CloudPool) AccountRefs() []string {
	out := make([]string, len(p.Accounts))
	for i, a := range p.Accounts {
		out[i] = a.Ref()
	}
	return out
}

// Resolve fills in the defaults and tells where each setting comes from. clouds is DaemonConfig.Cloud.
func (c CloudPoolConfig) Resolve(clouds map[string]CloudProviderConfig) (CloudPool, []CloudPoolSetting, error) {
	p := defaultCloudPool()
	p.Enabled = c.Enabled
	var settings []CloudPoolSetting
	var err error
	from := func(path string, set bool, value string) {
		source := SettingDefault
		if set {
			source = SettingConfig
		}
		settings = append(settings, CloudPoolSetting{Path: path, Value: value, Source: source})
	}
	add := func(key string, set bool, value string) { from("cloud_pool."+key, set, value) }
	add("enabled", c.Enabled, strconv.FormatBool(c.Enabled))
	text := func(key, set string, into *string) {
		*into = cmp.Or(set, *into)
		add(key, set != "", *into)
	}
	if c.Prefer != nil {
		p.Prefer = *c.Prefer
	}
	for i, provider := range p.Prefer {
		switch {
		case !slices.Contains(CloudPoolProviders, provider):
			err = errors.Join(err, fmt.Errorf("cloud_pool.prefer: %q is not one of %s", provider, strings.Join(CloudPoolProviders, ", ")))
		case slices.Contains(p.Prefer[:i], provider):
			err = errors.Join(err, fmt.Errorf("cloud_pool.prefer: %q is listed twice", provider))
		}
	}
	refs, refsKey := c.Accounts, "cloud_pool.accounts"
	if len(refs) == 0 {
		provider := c.Provider
		if provider == "" {
			// Every provider belongs to the pool, whether or not it has settings in config.yaml: what decides is whether the user signed in to it. Their order is that of cloud_pool.prefer, which also says who gets a node first. A provider without a machine in cloud_pool.types is left out instead of refused, because nobody named it for the pool.
			candidates := slices.Clone(p.Prefer)
			for _, candidate := range defaultCloudPrefer {
				if !slices.Contains(candidates, candidate) {
					candidates = append(candidates, candidate)
				}
			}
			for _, candidate := range candidates {
				if !slices.Contains(CloudPoolProviders, candidate) {
					continue // the check of cloud_pool.prefer refuses it
				}
				if len(c.Types) == 0 || slices.ContainsFunc(slices.Collect(maps.Keys(c.Types)), func(name string) bool { return CloudTypeProvider(name) == candidate }) {
					refs = append(refs, candidate)
				}
			}
		} else {
			refs = []string{provider}
		}
		refsKey = "cloud_pool.provider"
	}
	add("accounts", len(c.Accounts) > 0 || c.Provider != "", strings.Join(refs, ", "))
	add("prefer", c.Prefer != nil, cmp.Or(strings.Join(p.Prefer, ", "), "none"))
	seen := map[string]bool{}
	for _, ref := range refs {
		provider, account, refErr := SplitCloudAccount(ref)
		_, known := CloudAccountConfig(clouds, provider, account)
		switch {
		case !slices.Contains(CloudPoolProviders, provider):
			refErr = fmt.Errorf("the pool works with %s only, not with %q; create nodes elsewhere with `kaji cloud create`", strings.Join(CloudPoolProviders, ", "), ref)
		case refErr == nil && !known:
			refErr = UnknownCloudAccount(provider, account)
		case refErr == nil && seen[ref]:
			refErr = fmt.Errorf("%q is listed twice", ref)
		}
		if refErr != nil {
			err = errors.Join(err, fmt.Errorf("%s: %w", refsKey, refErr))
			continue
		}
		seen[ref] = true
		p.Accounts = append(p.Accounts, CloudPoolAccount{Provider: provider, Account: account})
		if len(c.Types) == 0 {
			maps.Copy(p.Types, cloudPoolDefaults[provider].types)
		}
	}
	if len(c.Types) > 0 {
		p.Types = c.Types
	}
	names := slices.SortedFunc(maps.Keys(p.Types), func(a, b string) int {
		return cmp.Or(cmp.Compare(p.Types[a], p.Types[b]), strings.Compare(a, b))
	})
	// choose returns the cheapest of names that fits and is not small. If all are small it is the dearest, as the cheapest have too little memory for a build.
	choose := func(fits func(name string) bool) (chosen string, ok bool) {
		for _, name := range names {
			if fits(name) {
				chosen, ok = name, true
				if !SmallCloudType(name) {
					break
				}
			}
		}
		return chosen, ok
	}
	prices := make([]string, len(names))
	for i, name := range names {
		price := p.Types[name]
		prices[i] = name + ": " + FormatUSD(price)
		if name == "" || !(price > 0) || math.IsInf(price, 0) {
			err = errors.Join(err, fmt.Errorf("cloud_pool.types: %q needs its price per hour in US dollars", name))
		}
	}
	add("types", len(c.Types) > 0, "{"+strings.Join(prices, ", ")+"}")
	p.Tiers = c.Tiers
	for _, tier := range slices.Sorted(maps.Keys(c.Tiers)) {
		if tier != TaskTierLight && tier != TaskTierHeavy {
			err = errors.Join(err, fmt.Errorf("cloud_pool.tiers: %q is not light or heavy; the type of standard work is cloud.<provider>.instance_type", string(tier)))
		}
		for _, name := range c.Tiers[tier] {
			if _, ok := p.Types[name]; !ok {
				err = errors.Join(err, fmt.Errorf("cloud_pool.tiers: %s of %s needs a price in cloud_pool.types", name, tier))
			}
		}
	}
	for i := range p.Accounts {
		a := &p.Accounts[i]
		cloud, _ := CloudAccountConfig(clouds, a.Provider, a.Account)
		defaults := cloudPoolDefaults[a.Provider]
		a.Region, a.DefaultType, a.DailyCapUSD = cmp.Or(cloud.Region, defaults.region), cmp.Or(cloud.InstanceType, defaults.machineType), cloud.DailyBudget()
		if cloud.InstanceType == "" && len(cloud.AllowedTypes) > 0 && !slices.Contains(cloud.AllowedTypes, CloudAnyType) && !slices.Contains(cloud.AllowedTypes, a.DefaultType) {
			// One that the account allows.
			if name, ok := choose(func(name string) bool { return slices.Contains(cloud.AllowedTypes, name) }); ok {
				a.DefaultType = name
			}
		}
		if _, ok := p.Types[a.DefaultType]; !ok {
			// One that the pool may create there.
			name, ok := choose(func(name string) bool { return CloudTypeProvider(name) == a.Provider })
			if !ok {
				err = errors.Join(err, fmt.Errorf("cloud_pool.types has no machine type of %s, which %s needs", a.Provider, a.Ref()))
				continue
			}
			a.DefaultType = name
		}
		path := CloudConfigPath(a.Provider, a.Account)
		from(path+".region", cloud.Region != "", a.Region)
		from(path+".instance_type", cloud.InstanceType == a.DefaultType, a.DefaultType)
		from(path+".daily_budget_usd", cloud.DailyBudgetUSD != nil, FormatUSD(a.DailyCapUSD))
	}
	count := func(key string, set *int, into *int, least int) {
		if set != nil {
			*into = *set
		}
		add(key, set != nil, strconv.Itoa(*into))
		if *into < least {
			err = errors.Join(err, fmt.Errorf("cloud_pool.%s must be at least %d", key, least))
		}
	}
	amount := func(key string, set *float64, into *float64) {
		if set != nil {
			*into = *set
		}
		add(key, set != nil, FormatUSD(*into))
		if !(*into >= 0) || math.IsInf(*into, 0) {
			err = errors.Join(err, fmt.Errorf("cloud_pool.%s must be an amount in US dollars", key))
		}
	}
	// Disk sizing follows sessions_per_node unless an operator explicitly sets disk_gb.
	// Also of providers outside the pool, whose nodes count against their budgets all the same.
	perProvider := func(key string, set *float64, into map[string]float64, of func(provider string) float64) {
		if set != nil {
			var v float64
			amount(key, set, &v)
			for _, provider := range CloudPoolProviders {
				into[provider] = v
			}
			return
		}
		var values []string
		for _, provider := range CloudPoolProviders {
			into[provider] = of(provider)
			if slices.ContainsFunc(p.Accounts, func(a CloudPoolAccount) bool { return a.Provider == provider }) {
				values = append(values, FormatUSD(into[provider])+" at "+provider)
			}
		}
		value := strings.Join(values, ", ")
		if len(values) == 1 {
			value, _, _ = strings.Cut(value, " ")
		}
		add(key, false, value)
	}
	perProvider("disk_gb_month_usd", c.DiskGBMonthUSD, p.DiskGBMonthUSD, func(provider string) float64 { return cloudPoolDefaults[provider].disk })
	perProvider("address_hour_usd", c.AddressHourUSD, p.AddressHourUSD, func(provider string) float64 { return cloudPoolDefaults[provider].address })
	amount("daily_alert_usd", c.DailyAlertUSD, &p.DailyAlertUSD)
	p.HourlyCapUSD = hourlyCapFor(p.Accounts)
	amount("hourly_cap_usd", c.HourlyCapUSD, &p.HourlyCapUSD)
	idle := cmp.Or(c.IdleDestroy, "30m")
	d, idleErr := ParseDuration(idle)
	if idleErr == nil && (d < 5*time.Minute || d%time.Minute != 0) {
		idleErr = errors.New("it takes whole minutes, at least 5m")
	}
	if idleErr != nil {
		err = errors.Join(err, fmt.Errorf("cloud_pool.idle_destroy: %w", idleErr))
	}
	p.IdleDestroy = d
	add("idle_destroy", c.IdleDestroy != "", idle)
	count("sessions_per_node", c.SessionsPerNode, &p.SessionsPerNode, 1)
	p.DiskSet = c.DiskGB != nil
	if !p.DiskSet {
		p.DiskGB = CloudDiskGBForSessions(p.SessionsPerNode)
	}
	count("disk_gb", c.DiskGB, &p.DiskGB, 20)
	list := func(key string, set *[]string, into *[]string) {
		if set != nil {
			*into = *set
		}
		add(key, set != nil, cmp.Or(strings.Join(*into, ", "), "none"))
		if slices.Contains(*into, "") {
			err = errors.Join(err, fmt.Errorf("cloud_pool.%s has an empty entry", key))
		}
	}
	list("providers", c.Providers, &p.Providers)
	p.OverflowOnly = c.OverflowOnly
	add("overflow_only", c.OverflowOnly, strconv.FormatBool(c.OverflowOnly))
	list("projects", c.Projects, &p.Projects)
	text("github", c.GitHub, &p.GitHub)
	if p.GitHub != CloudGitHubDeployKey && p.GitHub != CloudGitHubOff {
		err = errors.Join(err, fmt.Errorf("cloud_pool.github must be %s or %s", CloudGitHubDeployKey, CloudGitHubOff))
	}
	p.GitHubApp = c.GitHubApp
	if c.GitHubApp != (CloudGitHubApp{}) && p.GitHub == CloudGitHubDeployKey {
		p.GitHub = CloudGitHubAppToken
	}
	app := "none"
	if c.GitHubApp != (CloudGitHubApp{}) {
		app = strconv.FormatInt(c.GitHubApp.ID, 10) + ", key in " + c.GitHubApp.KeyFile
		if c.GitHubApp.ID <= 0 || c.GitHubApp.KeyFile == "" {
			err = errors.Join(err, errors.New("cloud_pool.github_app needs both id, the App ID, and key_file, its private key"))
		}
	}
	add("github_app", c.GitHubApp != (CloudGitHubApp{}), app)
	list("read_repos", c.ReadRepos, &p.ReadRepos)
	for _, repo := range p.ReadRepos {
		if repo != "" && !ValidGitHubRepository(repo) {
			err = errors.Join(err, fmt.Errorf("cloud_pool.read_repos: %q is not owner/repo", repo))
		}
	}
	if len(p.ReadRepos) > 0 && c.GitHubApp == (CloudGitHubApp{}) {
		err = errors.Join(err, errors.New("cloud_pool.read_repos needs cloud_pool.github_app, whose tokens read them"))
	}
	text("setup_file", c.SetupFile, &p.SetupFile)
	tailnet := "none"
	if c.Tailscale != (CloudTailscale{}) {
		p.Tailscale = c.Tailscale
		p.Tailscale.Tag = cmp.Or(c.Tailscale.Tag, DefaultCloudTailscaleTag)
		tailnet = p.Tailscale.Tag + ", secret in " + c.Tailscale.SecretFile
		if c.Tailscale.ClientID == "" || c.Tailscale.SecretFile == "" {
			err = errors.Join(err, errors.New("cloud_pool.tailscale needs both client_id, the ID of an OAuth client, and secret_file, which holds its secret"))
		}
		if !strings.HasPrefix(p.Tailscale.Tag, "tag:") || len(p.Tailscale.Tag) == len("tag:") {
			err = errors.Join(err, fmt.Errorf("cloud_pool.tailscale.tag: %q does not begin with tag:", p.Tailscale.Tag))
		}
	}
	add("tailscale", c.Tailscale != (CloudTailscale{}), tailnet)
	return p, settings, err
}

// Validate rejects settings the pool cannot run with. clouds is DaemonConfig.Cloud.
func (c CloudPoolConfig) Validate(clouds map[string]CloudProviderConfig) error {
	_, _, err := c.Resolve(clouds)
	return err
}

// FormatUSD writes an amount without the noise of its binary form.
func FormatUSD(v float64) string {
	return strconv.FormatFloat(math.Round(v*1e6)/1e6, 'f', -1, 64)
}

// CloudPoolStatus tells whether the daemon creates nodes by itself. What they cost is in the budgets of their accounts.
type CloudPoolStatus struct {
	Enabled bool `json:"enabled"`
	// Accounts names the accounts that nodes are created in; see CloudAccountRef. A daemon that predates named accounts sends none. Provider is the provider of the first, for older clients.
	Accounts      []string `json:"accounts"`
	Provider      string   `json:"provider"`
	DailyAlertUSD float64  `json:"dailyAlertUsd"`
	HourlyCapUSD  float64  `json:"hourlyCapUsd"`
	// Blocked is why no node would be created for waiting work now, and what to do about it.
	Blocked  string             `json:"blocked,omitempty"`
	Settings []CloudPoolSetting `json:"settings"`
	// Tiers are the machines that new nodes get, by tier and then in the order in which the accounts are asked.
	Tiers []CloudTier `json:"tiers,omitempty"`
}

// CloudTier is the node that an account gives work of a tier, at the prices in cloud_pool.types.
type CloudTier struct {
	Tier    TaskTier `json:"tier"`
	Account string   `json:"account"`
	// InstanceType is the first choice. With Cores 0 its name does not tell them.
	InstanceType string `json:"instanceType"`
	Cores        int    `json:"cores,omitempty"`
	DiskGB       int    `json:"diskGb"`
	// HourlyUSD is the machine with its disk and address.
	HourlyUSD float64 `json:"hourlyUsd"`
	CloudSessionCost
}
