package protocol

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strings"
)

// DefaultCloudDailyBudgetUSD is the daily budget of a cloud account whose configuration names none. Every account has its own; none is shared.
const DefaultCloudDailyBudgetUSD = 30

// CloudAnyType in AllowedTypes allows every machine type.
const CloudAnyType = "*"

// CloudStockImage names the provider's plain Ubuntu, whatever image is configured as the default.
const CloudStockImage = "ubuntu"

// CloudImageLayers are the image layers Kaji knows how to make: base has the agent CLIs and common tools, each of the others adds one language to it. A node gets their tools even where no image of them exists.
var CloudImageLayers = []string{"base", "go", "node", "rust", "python"}

// UnlimitedEveryAPIQuotaUSD stands for an EveryAPI token without a limit of its own, which is what nodes get unless the configuration says otherwise. 0 is no token.
const UnlimitedEveryAPIQuotaUSD = -1

// validEveryAPIQuota reports whether q is an amount, 0 for no token or UnlimitedEveryAPIQuotaUSD.
func validEveryAPIQuota(q float64) bool {
	return q == UnlimitedEveryAPIQuotaUSD || q >= 0 && !math.IsInf(q, 0)
}

// CloudProjectConfig is the cloud section of a repository's kaji.yaml.
type CloudProjectConfig struct {
	// Image is the image layer that nodes for this repository start from.
	Image string `yaml:"image,omitempty"`
	// Tier is how large a machine work in this repository needs, unless the work says it itself.
	Tier TaskTier `yaml:"tier,omitempty"`
}

// The defaults of the providers that the pool works with.
const (
	DefaultAWSRegion = "ap-northeast-1"
	// The default types are those of the standard tier, with four cores and 16 GB; see cloudPoolDefaults for the other tiers.
	DefaultAWSInstanceType = "m7i.xlarge"
	DefaultGCPRegion       = "asia-northeast1"
	DefaultGCPInstanceType = "e2-standard-4"

	DefaultAzureRegion       = "eastus"
	DefaultAzureInstanceType = "Standard_D4s_v5"
)

// CloudProviderIDs are the providers that DaemonConfig.Cloud can hold.
var CloudProviderIDs = []string{"aws", "gcp", "azure", "aliyun", "tencent", "volcengine"}

// CloudAccountRef names an account in one word: the provider for its default account, such as gcp, and provider/account for a named one, such as gcp/work.
func CloudAccountRef(provider, account string) string {
	if account == "" {
		return provider
	}
	return provider + "/" + account
}

// SplitCloudAccount is the reverse of CloudAccountRef.
func SplitCloudAccount(ref string) (provider, account string, err error) {
	provider, account, named := strings.Cut(ref, "/")
	if named {
		err = checkCloudAccountName(account)
	}
	return provider, account, err
}

// maxCloudAccountName bounds the name of an account.
const maxCloudAccountName = 40

// checkCloudAccountName keeps names to what works in a path of `kaji daemon config set`.
func checkCloudAccountName(name string) error {
	ok := name != "" && len(name) <= maxCloudAccountName && name[0] != '-' && name != "default"
	for _, c := range name {
		ok = ok && (c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-')
	}
	if !ok {
		return fmt.Errorf("invalid cloud account name %q: it has up to %d lower case letters, digits and dashes, does not start with a dash and is not \"default\", which is the account without a name", name, maxCloudAccountName)
	}
	return nil
}

// CloudConfigPath is where config.yaml holds the settings of an account, such as cloud.gcp.accounts.work.
func CloudConfigPath(provider, account string) string {
	if account == "" {
		return "cloud." + provider
	}
	return "cloud." + provider + ".accounts." + account
}

// UnknownCloudAccount is the error for a named account that is not configured, and says how to add it.
func UnknownCloudAccount(provider, account string) error {
	return fmt.Errorf("there is no cloud account %q; add it with its budget first: kaji daemon config set %s.daily_budget_usd <amount>", CloudAccountRef(provider, account), CloudConfigPath(provider, account))
}

// CloudAccountConfig returns the settings of an account. A named one takes from its provider what it leaves out, but a budget of at most DefaultCloudDailyBudgetUSD. known is false for a named account that is not configured (any more): it keeps the settings of the provider and has a budget of 0, so that nothing new is created there.
func CloudAccountConfig(clouds map[string]CloudProviderConfig, provider, account string) (c CloudProviderConfig, known bool) {
	c = clouds[provider]
	accounts := c.Accounts
	c.Accounts = nil
	if account == "" {
		return c, true
	}
	// A named account is usually another one at the provider.
	c.AccountID = accounts[account].AccountID
	a, known := accounts[account]
	if !known {
		c.DailyBudgetUSD = new(0.0)
		return c, false
	}
	c.Region, c.InstanceType, c.Image = cmp.Or(a.Region, c.Region), cmp.Or(a.InstanceType, c.InstanceType), cmp.Or(a.Image, c.Image)
	// A raised budget was meant for one account: it must not repeat itself with every account that is added.
	c.DailyBudgetUSD, c.EveryAPIQuotaUSD = cmp.Or(a.DailyBudgetUSD, new(min(c.DailyBudget(), DefaultCloudDailyBudgetUSD))), cmp.Or(a.EveryAPIQuotaUSD, c.EveryAPIQuotaUSD)
	if len(a.AllowedTypes) > 0 {
		c.AllowedTypes = a.AllowedTypes
	}
	if len(a.Images) > 0 {
		c.Images = a.Images
	}
	return c, true
}

// CloudProviderConfig replaces a cloud provider's defaults and limits what the daemon may create there. An empty field keeps the built-in default.
type CloudProviderConfig struct {
	// AccountID is the AWS account that the credentials have to belong to. Those of another one are refused, and create nothing. Empty takes any.
	AccountID    string `yaml:"account_id,omitempty"`
	Region       string `yaml:"region,omitempty"`
	InstanceType string `yaml:"instance_type,omitempty"`
	// AllowedTypes are the machine types that may be created; CloudAnyType allows all.
	AllowedTypes []string `yaml:"allowed_types,omitempty"`
	// DailyBudgetUSD limits what the machines of one account may cost per UTC day. Zero creates nothing; without a value it is DefaultCloudDailyBudgetUSD.
	DailyBudgetUSD *float64 `yaml:"daily_budget_usd,omitempty"`
	// Images maps the name of an image layer, such as base or go, to the provider's image; {arch} in it becomes amd64 or arm64. A name with a region, such as go@ap-northeast-1, is for that region only and goes before the plain one.
	Images map[string]string `yaml:"images,omitempty"`
	// Image is the layer for nodes that name none and whose project names none; empty lets the daemon choose by the project's language.
	Image string `yaml:"image,omitempty"`
	// EveryAPIQuotaUSD limits what the EveryAPI token of each node may spend. Zero gives nodes no token; UnlimitedEveryAPIQuotaUSD, or no value, sets no limit.
	EveryAPIQuotaUSD *float64 `yaml:"everyapi_quota_usd,omitempty"`
	// Accounts are further accounts at the provider, by name, each with credentials and a budget of its own. The settings beside it are those of the default account, and what a named one leaves out. An account has no accounts.
	Accounts map[string]CloudProviderConfig `yaml:"accounts,omitempty"`
}

// DailyBudget is the budget with its default.
func (c CloudProviderConfig) DailyBudget() float64 {
	if c.DailyBudgetUSD == nil {
		return DefaultCloudDailyBudgetUSD
	}
	return *c.DailyBudgetUSD
}

// EveryAPIQuota is the limit of a node's EveryAPI token with its default.
func (c CloudProviderConfig) EveryAPIQuota() float64 {
	if c.EveryAPIQuotaUSD == nil {
		return UnlimitedEveryAPIQuotaUSD
	}
	return *c.EveryAPIQuotaUSD
}

// ImageFor returns the configured image of a layer in a region, or "".
func (c CloudProviderConfig) ImageFor(layer, region string) string {
	if image := c.Images[layer+"@"+region]; image != "" {
		return image
	}
	return c.Images[layer]
}

// Layers returns the names of the configured image layers, each once and sorted.
func (c CloudProviderConfig) Layers() []string {
	var out []string
	for name := range c.Images {
		name, _, _ = strings.Cut(name, "@")
		out = append(out, name)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// ValidateCloudConfig checks DaemonConfig.Cloud.
func ValidateCloudConfig(cfg map[string]CloudProviderConfig) error {
	for id, c := range cfg {
		if !slices.Contains(CloudProviderIDs, id) {
			return fmt.Errorf("cloud.%s: unknown cloud provider; choose one of %s", id, strings.Join(CloudProviderIDs, ", "))
		}
		if err := c.validate(id, CloudConfigPath(id, "")); err != nil {
			return err
		}
		for name, a := range c.Accounts {
			if err := checkCloudAccountName(name); err != nil {
				return fmt.Errorf("cloud.%s.accounts: %w", id, err)
			}
			path := CloudConfigPath(id, name)
			if len(a.Accounts) > 0 {
				return fmt.Errorf("%s.accounts: an account has no accounts of its own", path)
			}
			// With what it takes from the provider, such as the images that its image is one of.
			merged, _ := CloudAccountConfig(cfg, id, name)
			if err := merged.validate(id, path); err != nil {
				return err
			}
		}
	}
	return nil
}

// validate checks the settings of one account at a provider, which are at path.
func (c CloudProviderConfig) validate(provider, path string) error {
	if c.AccountID != "" {
		if provider != "aws" {
			return fmt.Errorf("%s.account_id: only AWS accounts can be checked", path)
		}
		if len(c.AccountID) != 12 || strings.Trim(c.AccountID, "0123456789") != "" {
			return fmt.Errorf("%s.account_id must be the 12 digits of an AWS account, in quotes when they start with 0", path)
		}
	}
	if b := c.DailyBudget(); !(b >= 0) || math.IsInf(b, 0) {
		return fmt.Errorf("%s.daily_budget_usd must be an amount in USD, or 0 to create nothing", path)
	}
	if !validEveryAPIQuota(c.EveryAPIQuota()) {
		return fmt.Errorf("%s.everyapi_quota_usd must be an amount in USD, -1 for no limit, or 0 to give nodes no EveryAPI token", path)
	}
	if slices.Contains(c.AllowedTypes, "") {
		return fmt.Errorf("%s.allowed_types has an empty entry", path)
	}
	for name, image := range c.Images {
		layer, region, regional := strings.Cut(name, "@")
		if layer == "" || layer == CloudStockImage || image == "" {
			return fmt.Errorf("%s.images: every image needs a name other than %s and a value", path, CloudStockImage)
		}
		if regional && region == "" {
			return fmt.Errorf("%s.images: %q names no region", path, name)
		}
	}
	if c.Image != "" && c.Image != CloudStockImage && !slices.Contains(CloudImageLayers, c.Image) && !slices.Contains(c.Layers(), c.Image) {
		return fmt.Errorf("%s.image: there is no %q in %s.images", path, c.Image, path)
	}
	return nil
}
