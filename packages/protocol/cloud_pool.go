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

// CloudPoolConfig lets the daemon create and destroy cloud nodes by itself, within a list of machine types and a budget that the user approves once. The region, the usual machine type and the daily budget of each cloud are those of its provider in DaemonConfig.Cloud. A setting that is left out takes its default, so config.yaml holds only what differs. All amounts are US dollars.
type CloudPoolConfig struct {
	// Enabled is the approval of the types and the budget. Without it every node needs an approval of its own.
	Enabled bool `yaml:"enabled,omitempty"`
	// Clouds are the providers that the approval covers. Without any it covers AWS only: that is what was approved before the pool worked with others.
	Clouds []string `yaml:"clouds,omitempty"`
	// Provider is the older form of Clouds, which replaces it.
	Provider string `yaml:"provider,omitempty"`
	// CloudPoolPrices are those of AWS, and GCP those of Google Cloud.
	CloudPoolPrices `yaml:",inline"`
	GCP             CloudPoolPrices `yaml:"gcp,omitempty"`
	DiskGB          *int            `yaml:"disk_gb,omitempty"`
	// DailyAlertUSD is reported once a day for each cloud that passes it; 0 reports nothing.
	DailyAlertUSD *float64 `yaml:"daily_alert_usd,omitempty"`
	// HourlyCapUSD bounds what the running nodes of each cloud cost together per hour.
	HourlyCapUSD *float64 `yaml:"hourly_cap_usd,omitempty"`
	// IdleDestroy is how long a node may be without work, such as 30m.
	IdleDestroy string `yaml:"idle_destroy,omitempty"`
	// SessionsPerNode is how much waiting work one new node is created for.
	SessionsPerNode *int `yaml:"sessions_per_node,omitempty"`
	// Providers are the agent providers a node is meant for. It takes work once at least one is ready, and only for those that are.
	Providers *[]string `yaml:"providers,omitempty"`
	// Projects are repositories every node clones, besides the one of the work it is created for.
	Projects *[]string `yaml:"projects,omitempty"`
	// GitHub is deploy_key, which gives each node a key of its own for each of its repositories, or off.
	GitHub string `yaml:"github,omitempty"`
	// SetupFile is a shell script on the daemon's computer that runs on every new node before it takes work.
	SetupFile string `yaml:"setup_file,omitempty"`
}

// CloudPoolPrices are what the pool may create at one cloud, and what it costs there.
type CloudPoolPrices struct {
	// Types are the machine types that may be created, with their price per hour. A list here replaces the default one.
	Types map[string]float64 `yaml:"types,omitempty"`
	// DiskGBMonthUSD and AddressHourUSD are what a node costs on top of its type: its disk, per GB and month, and its public address, per hour.
	DiskGBMonthUSD *float64 `yaml:"disk_gb_month_usd,omitempty"`
	AddressHourUSD *float64 `yaml:"address_hour_usd,omitempty"`
}

// CloudPoolProviders are the clouds that the pool works with.
var CloudPoolProviders = []string{"aws", "gcp"}

// Values of cloud_pool.github.
const (
	CloudGitHubDeployKey = "deploy_key"
	CloudGitHubOff       = "off"
)

// CloudPool holds the settings in force.
type CloudPool struct {
	Enabled bool
	// Clouds holds every cloud that the pool works with, also those it does not cover: the nodes there count against a budget too. The covered ones come first, in the order of the configuration.
	Clouds          []CloudPoolCloud
	DiskGB          int
	DailyAlertUSD   float64
	HourlyCapUSD    float64
	IdleDestroy     time.Duration
	SessionsPerNode int
	Providers       []string
	Projects        []string
	GitHub          string
	SetupFile       string
}

// CloudPoolCloud is what the pool may do at one cloud. Its caps are its own; what other clouds cost does not count against them.
type CloudPoolCloud struct {
	Provider string
	// Covered reports that the approval of the pool includes this cloud.
	Covered bool
	// Region, DefaultType and DailyCapUSD come from the provider's configuration.
	Region         string
	Types          map[string]float64
	DefaultType    string
	DiskGBMonthUSD float64
	AddressHourUSD float64
	DailyCapUSD    float64
	HourlyCapUSD   float64
}

// Setting is the path of one of the cloud's prices in config.yaml.
func (c CloudPoolCloud) Setting(key string) string {
	if c.Provider == "aws" {
		return "cloud_pool." + key
	}
	return "cloud_pool." + c.Provider + "." + key
}

// Cloud returns the settings for a provider; those of one that the pool does not work with are empty.
func (p CloudPool) Cloud(provider string) CloudPoolCloud {
	for _, c := range p.Clouds {
		if c.Provider == provider {
			return c
		}
	}
	return CloudPoolCloud{Provider: provider}
}

// Covered returns the clouds that the approval includes.
func (p CloudPool) Covered() []CloudPoolCloud {
	var out []CloudPoolCloud
	for _, c := range p.Clouds {
		if c.Covered {
			out = append(out, c)
		}
	}
	return out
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

func defaultCloudPool() CloudPool {
	return CloudPool{
		DiskGB: 40, DailyAlertUSD: 20, HourlyCapUSD: 3,
		IdleDestroy: 30 * time.Minute, SessionsPerNode: 2,
		Providers: []string{EveryAPIClaudeProviderID, EveryAPICodexProviderID, EveryAPIAntigravityProviderID},
		GitHub:    CloudGitHubDeployKey,
	}
}

// defaultCloudPoolCloud is Tokyo at either cloud, with its on-demand prices for Linux of December 2026.
func defaultCloudPoolCloud(provider string) CloudPoolCloud {
	if provider == "gcp" {
		return CloudPoolCloud{
			Provider: provider, Region: DefaultGCPRegion, DefaultType: DefaultGCPInstanceType,
			Types: map[string]float64{
				"e2-small": 0.0215, "e2-medium": 0.043, "e2-standard-2": 0.086, "e2-standard-4": 0.172,
				"n2-standard-2": 0.1246, "n2-standard-4": 0.2492,
			},
			DiskGBMonthUSD: 0.13, AddressHourUSD: 0.005,
		}
	}
	return CloudPoolCloud{
		Provider: provider, Region: DefaultAWSRegion, DefaultType: DefaultAWSInstanceType,
		Types: map[string]float64{
			"t3.small": 0.0272, "t3.medium": 0.0544, "t3.large": 0.1088, "t3.xlarge": 0.2176,
			"c7i.large": 0.11235, "c7i.xlarge": 0.2247,
		},
		DiskGBMonthUSD: 0.096, AddressHourUSD: 0.005,
	}
}

// hoursPerMonth is what providers divide a monthly price by.
const hoursPerMonth = 730

// DiskHourly is what a disk costs per hour, whether its machine runs or not.
func (c CloudPoolCloud) DiskHourly(gb int) float64 {
	return float64(gb) * c.DiskGBMonthUSD / hoursPerMonth
}

func poolSetting(path string, set bool, value string) CloudPoolSetting {
	if set {
		return CloudPoolSetting{Path: path, Value: value, Source: SettingConfig}
	}
	return CloudPoolSetting{Path: path, Value: value, Source: SettingDefault}
}

// Resolve fills in the defaults and tells where each setting comes from. clouds is DaemonConfig.Cloud.
func (c CloudPoolConfig) Resolve(clouds map[string]CloudProviderConfig) (CloudPool, []CloudPoolSetting, error) {
	p := defaultCloudPool()
	p.Enabled = c.Enabled
	var settings []CloudPoolSetting
	var err error
	from := func(path string, set bool, value string) { settings = append(settings, poolSetting(path, set, value)) }
	add := func(key string, set bool, value string) { from("cloud_pool."+key, set, value) }
	add("enabled", c.Enabled, strconv.FormatBool(c.Enabled))
	text := func(key, set string, into *string) {
		*into = cmp.Or(set, *into)
		add(key, set != "", *into)
	}
	covered, chosen := []string{"aws"}, true
	switch {
	case len(c.Clouds) > 0:
		covered = c.Clouds
	case c.Provider != "":
		covered = []string{c.Provider}
	default:
		chosen = c.Clouds != nil
	}
	add("clouds", chosen, strings.Join(covered, ", "))
	if c.Clouds != nil && len(c.Clouds) == 0 {
		err = errors.New("cloud_pool.clouds needs at least one cloud; `kaji cloud pool disable` turns the pool off")
	}
	for i, id := range covered {
		if !slices.Contains(CloudPoolProviders, id) {
			err = errors.Join(err, fmt.Errorf("cloud_pool.clouds: the pool works with %s only, not with %q; create nodes elsewhere with `kaji cloud create`", strings.Join(CloudPoolProviders, " and "), id))
		} else if slices.Contains(covered[:i], id) {
			err = errors.Join(err, fmt.Errorf("cloud_pool.clouds names %s twice", id))
		}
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
	amount := func(path string, set *float64, into *float64) {
		if set != nil {
			*into = *set
		}
		from(path, set != nil, FormatUSD(*into))
		if !(*into >= 0) || math.IsInf(*into, 0) {
			err = errors.Join(err, fmt.Errorf("%s must be an amount in US dollars", path))
		}
	}
	count("disk_gb", c.DiskGB, &p.DiskGB, 20)
	amount("cloud_pool.daily_alert_usd", c.DailyAlertUSD, &p.DailyAlertUSD)
	amount("cloud_pool.hourly_cap_usd", c.HourlyCapUSD, &p.HourlyCapUSD)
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
	list("projects", c.Projects, &p.Projects)
	text("github", c.GitHub, &p.GitHub)
	if p.GitHub != CloudGitHubDeployKey && p.GitHub != CloudGitHubOff {
		err = errors.Join(err, fmt.Errorf("cloud_pool.github must be %s or %s", CloudGitHubDeployKey, CloudGitHubOff))
	}
	text("setup_file", c.SetupFile, &p.SetupFile)
	for _, id := range slices.Concat(covered, CloudPoolProviders) {
		if !slices.Contains(CloudPoolProviders, id) || p.Cloud(id).Region != "" {
			continue
		}
		prices := c.CloudPoolPrices
		if id == "gcp" {
			prices = c.GCP
		}
		cloud, more, cloudErr := prices.resolve(id, clouds[id])
		cloud.Covered, cloud.HourlyCapUSD = slices.Contains(covered, id), p.HourlyCapUSD
		p.Clouds = append(p.Clouds, cloud)
		if cloud.Covered {
			settings = append(settings, more...)
		}
		err = errors.Join(err, cloudErr)
	}
	return p, settings, err
}

// resolve fills in the defaults of one cloud. provider is its configuration in DaemonConfig.Cloud.
func (c CloudPoolPrices) resolve(id string, provider CloudProviderConfig) (p CloudPoolCloud, settings []CloudPoolSetting, err error) {
	p = defaultCloudPoolCloud(id)
	add := func(path string, set bool, value string) { settings = append(settings, poolSetting(path, set, value)) }
	p.Region, p.DefaultType, p.DailyCapUSD = cmp.Or(provider.Region, p.Region), cmp.Or(provider.InstanceType, p.DefaultType), provider.DailyBudget(id)
	if len(c.Types) > 0 {
		p.Types = c.Types
	}
	names := slices.SortedFunc(maps.Keys(p.Types), func(a, b string) int {
		return cmp.Or(cmp.Compare(p.Types[a], p.Types[b]), strings.Compare(a, b))
	})
	prices := make([]string, len(names))
	for i, name := range names {
		price := p.Types[name]
		prices[i] = name + ": " + FormatUSD(price)
		if name == "" || !(price > 0) || math.IsInf(price, 0) {
			err = errors.Join(err, fmt.Errorf("%s: %q needs its price per hour in US dollars", p.Setting("types"), name))
		}
	}
	if _, ok := p.Types[p.DefaultType]; !ok {
		p.DefaultType = names[0] // the cheapest that the pool may create
	}
	add("cloud."+id+".region", provider.Region != "", p.Region)
	add("cloud."+id+".instance_type", provider.InstanceType == p.DefaultType, p.DefaultType)
	add("cloud."+id+".daily_budget_usd", provider.DailyBudgetUSD != nil, FormatUSD(p.DailyCapUSD))
	add(p.Setting("types"), len(c.Types) > 0, "{"+strings.Join(prices, ", ")+"}")
	for _, a := range []struct {
		key  string
		set  *float64
		into *float64
	}{{"disk_gb_month_usd", c.DiskGBMonthUSD, &p.DiskGBMonthUSD}, {"address_hour_usd", c.AddressHourUSD, &p.AddressHourUSD}} {
		if a.set != nil {
			*a.into = *a.set
		}
		add(p.Setting(a.key), a.set != nil, FormatUSD(*a.into))
		if !(*a.into >= 0) || math.IsInf(*a.into, 0) {
			err = errors.Join(err, fmt.Errorf("%s must be an amount in US dollars", p.Setting(a.key)))
		}
	}
	return p, settings, err
}

// Validate rejects settings the pool cannot run with.
func (c CloudPoolConfig) Validate() error {
	_, _, err := c.Resolve(nil)
	return err
}

// FormatUSD writes an amount without the noise of its binary form.
func FormatUSD(v float64) string {
	return strconv.FormatFloat(math.Round(v*1e6)/1e6, 'f', -1, 64)
}

// CloudPoolStatus tells whether the daemon creates nodes by itself. What they cost is in the budget of their provider.
type CloudPoolStatus struct {
	Enabled bool `json:"enabled"`
	// Provider is the first of Clouds, for clients that know of one only. A daemon that predates Clouds sends it alone.
	Provider string `json:"provider"`
	// Clouds are the providers that the pool covers.
	Clouds []CloudPoolCloudStatus `json:"clouds,omitempty"`
	// DailyAlertUSD and HourlyCapUSD hold for each cloud on its own.
	DailyAlertUSD float64 `json:"dailyAlertUsd"`
	HourlyCapUSD  float64 `json:"hourlyCapUsd"`
	// Blocked is why no node would be created for waiting work now at any cloud, and what to do about it.
	Blocked  string             `json:"blocked,omitempty"`
	Settings []CloudPoolSetting `json:"settings"`
}

// CloudPoolCloudStatus is one cloud of the pool.
type CloudPoolCloudStatus struct {
	Provider string `json:"provider"`
	// Blocked is why the pool would create no node there now.
	Blocked string `json:"blocked,omitempty"`
}
