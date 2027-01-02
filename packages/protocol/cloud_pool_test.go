package protocol

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"
)

func readCloudPool(t *testing.T, doc string) CloudPoolConfig {
	t.Helper()
	var c CloudPoolConfig
	if err := yaml.Unmarshal([]byte(doc), &c); err != nil {
		t.Fatal(err)
	}
	return c
}

func TestCloudPoolDefaults(t *testing.T) {
	p, settings, err := CloudPoolConfig{}.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	if p.Enabled || !slices.Equal(p.AccountRefs(), []string{"aws", "gcp", "azure"}) || p.Accounts[0] != (CloudPoolAccount{Provider: "aws", Region: "ap-northeast-1", DefaultType: DefaultAWSInstanceType, DailyCapUSD: 30}) || p.DailyAlertUSD != 20 || p.HourlyCapUSD != 4 || p.IdleDestroy != 30*time.Minute {
		t.Fatalf("defaults = %+v", p)
	}
	if p.Types["c7i.2xlarge"] != 0.4494 || p.Types[p.Accounts[0].DefaultType] == 0 || p.Types[p.Accounts[1].DefaultType] == 0 {
		t.Fatalf("types = %v", p.Types)
	}
	for _, s := range settings {
		if s.Source != SettingDefault {
			t.Errorf("%s comes from %s", s.Path, s.Source)
		}
	}
}

func TestCloudDiskGBForSessions(t *testing.T) {
	for sessions, want := range map[int]int{0: 100, 1: 100, 2: 100, 4: 160} {
		if got := CloudDiskGBForSessions(sessions); got != want {
			t.Errorf("sessions=%d: disk=%d, want %d", sessions, got, want)
		}
	}
	for sessions, want := range map[int]int{1: 100, 3: 130} {
		p, _, err := readCloudPool(t, fmt.Sprintf("sessions_per_node: %d\n", sessions)).Resolve(nil)
		if err != nil {
			t.Fatal(err)
		}
		if p.DiskGB != want {
			t.Errorf("sessions_per_node=%d: disk=%d, want %d", sessions, p.DiskGB, want)
		}
	}
	configured, _, err := readCloudPool(t, "sessions_per_node: 4\ndisk_gb: 80\n").Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	if configured.DiskGB != 80 {
		t.Fatalf("explicit disk=%d, want 80", configured.DiskGB)
	}
}

func TestCloudPoolOverrides(t *testing.T) {
	p, settings, err := readCloudPool(t, "enabled: true\ntypes: {t3.small: 0.03, m7i.large: 0.13}\ndaily_alert_usd: 0\nidle_destroy: 1h\n").Resolve(map[string]CloudProviderConfig{"aws": {DailyBudgetUSD: new(12.5), InstanceType: "m7i.large"}})
	if err != nil {
		t.Fatal(err)
	}
	if !p.Enabled || p.Accounts[0].DailyCapUSD != 12.5 || p.DailyAlertUSD != 0 || p.HourlyCapUSD != 3 || p.IdleDestroy != time.Hour || len(p.Types) != 2 || p.Accounts[0].DefaultType != "m7i.large" {
		t.Fatalf("pool = %+v", p)
	}
	got := map[string]CloudPoolSetting{}
	for _, s := range settings {
		got[s.Path] = s
	}
	for key, want := range map[string][2]string{
		"cloud.aws.daily_budget_usd":   {"12.5", SettingConfig},
		"cloud.aws.instance_type":      {"m7i.large", SettingConfig},
		"cloud.aws.region":             {"ap-northeast-1", SettingDefault},
		"cloud_pool.daily_alert_usd":   {"0", SettingConfig}, // a zero is a choice, not a missing value
		"cloud_pool.disk_gb_month_usd": {"0.096", SettingDefault},
		"cloud_pool.hourly_cap_usd":    {"3", SettingDefault},
		"cloud_pool.types":             {"{t3.small: 0.03, m7i.large: 0.13}", SettingConfig},
		"cloud_pool.idle_destroy":      {"1h", SettingConfig},
	} {
		if got[key].Value != want[0] || got[key].Source != want[1] {
			t.Errorf("%s = %+v, want %v", key, got[key], want)
		}
	}
}

// TestCloudPoolTypesDecide: a usual machine type outside the pool's list does not stop the pool. All that are approved here are small, so it takes the one with the most memory.
func TestCloudPoolTypesDecide(t *testing.T) {
	p, _, err := readCloudPool(t, "types: {t3.small: 0.03, m7i.large: 0.13}\n").Resolve(nil)
	if err != nil || p.Accounts[0].DefaultType != "m7i.large" {
		t.Fatalf("accounts = %+v, %v", p.Accounts, err)
	}
}

func TestCloudPoolHonorsAWSAllowedTypesForDefault(t *testing.T) {
	p, _, err := CloudPoolConfig{}.Resolve(map[string]CloudProviderConfig{"aws": {AllowedTypes: []string{"t3.small"}}})
	if err != nil {
		t.Fatal(err)
	}
	if a := p.Accounts[slices.Index(p.AccountRefs(), "aws")]; a.DefaultType != "t3.small" {
		t.Fatalf("default type = %q, want t3.small", a.DefaultType)
	}
}

// One configured provider does not take the others out of the pool: signing in to them is enough.
func TestCloudPoolCoversAllProvidersWhenOneIsConfigured(t *testing.T) {
	p, _, err := CloudPoolConfig{}.Resolve(map[string]CloudProviderConfig{
		"gcp": {DailyBudgetUSD: new(500.0)},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(p.AccountRefs(), []string{"aws", "gcp", "azure"}) || p.Accounts[1].DailyCapUSD != 500 || p.Accounts[0].DailyCapUSD != 30 {
		t.Fatalf("accounts = %+v, want all three with GCP's budget", p.Accounts)
	}
}

func TestCloudPoolPrefersAWSAmongConfiguredClouds(t *testing.T) {
	p, _, err := CloudPoolConfig{}.Resolve(map[string]CloudProviderConfig{
		"aws": {DailyBudgetUSD: new(30.0)},
		"gcp": {DailyBudgetUSD: new(500.0)},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(p.AccountRefs(), []string{"aws", "gcp", "azure"}) {
		t.Fatalf("accounts = %+v, want AWS, GCP and Azure", p.Accounts)
	}
}

// A list of machine types from before the pool looked at the configured clouds stays valid, while an account that is named needs a type.
func TestCloudPoolLeavesOutProvidersWithoutAType(t *testing.T) {
	both := map[string]CloudProviderConfig{"aws": {Region: "ap-northeast-1"}, "gcp": {Region: "asia-northeast1"}}
	gcp := map[string]CloudProviderConfig{"gcp": both["gcp"]}
	for _, tc := range []struct {
		doc    string
		clouds map[string]CloudProviderConfig
		want   []string
	}{
		{"{}", nil, []string{"aws", "gcp", "azure"}},
		{"types: {t3.medium: 0.06}", both, []string{"aws"}},
		{"types: {t3.medium: 0.06}", gcp, []string{"aws"}},
		{"types: {e2-medium: 0.05}", both, []string{"gcp"}},
		{"types: {e2-medium: 0.05, t3.medium: 0.06}", both, []string{"aws", "gcp"}},
	} {
		p, _, err := readCloudPool(t, tc.doc).Resolve(tc.clouds)
		if err != nil || !slices.Equal(p.AccountRefs(), tc.want) {
			t.Errorf("%s with %d clouds: accounts %v, %v; want %v", tc.doc, len(tc.clouds), p.AccountRefs(), err, tc.want)
		}
	}
	for _, doc := range []string{"{provider: gcp, types: {t3.medium: 0.06}}", "{accounts: [gcp], types: {t3.medium: 0.06}}"} {
		if err := readCloudPool(t, doc).Validate(gcp); err == nil || !strings.Contains(err.Error(), "no machine type of gcp") {
			t.Errorf("%s: %v", doc, err)
		}
	}
}

// TestCloudPoolHourlyCapFollowsTheDailyBudgets: with a fixed cap of 10 USD per hour, at most 240 of 800 approved dollars could be used in a day.
func TestCloudPoolHourlyCapFollowsTheDailyBudgets(t *testing.T) {
	clouds := map[string]CloudProviderConfig{"aws": {DailyBudgetUSD: new(300.0)}, "gcp": {DailyBudgetUSD: new(500.0)}}
	for doc, want := range map[string]float64{
		"{}":                   35, // Azure adds its 30
		"accounts: [aws, gcp]": 34,
		"accounts: [azure]":    3,
		"hourly_cap_usd: 10":   10,
		"hourly_cap_usd: 0":    0,
	} {
		p, _, err := readCloudPool(t, doc).Resolve(clouds)
		if err != nil || p.HourlyCapUSD != want {
			t.Errorf("%s: cap = %v, %v, want %v", doc, p.HourlyCapUSD, err, want)
		}
	}
}

// The pool uses every configured provider that it knows, in the order of cloud_pool.prefer.
func TestCloudPoolPrefer(t *testing.T) {
	clouds := map[string]CloudProviderConfig{"aws": {}, "azure": {}, "gcp": {}, "tencent": {}}
	for doc, want := range map[string][]string{
		"{}":                               {"aws", "gcp", "azure"},
		"prefer: [gcp, aws]":               {"gcp", "aws", "azure"},
		"prefer: [azure]":                  {"azure", "aws", "gcp"},
		"prefer: []":                       {"aws", "gcp", "azure"},
		"types: {Standard_D2s_v5: 0.1}":    {"azure"},
		"{prefer: [gcp], provider: azure}": {"azure"},
	} {
		p, _, err := readCloudPool(t, doc).Resolve(clouds)
		if err != nil || !slices.Equal(p.AccountRefs(), want) {
			t.Errorf("%s: accounts %v, %v; want %v", doc, p.AccountRefs(), err, want)
		}
	}
	p, _, err := readCloudPool(t, "provider: azure").Resolve(clouds)
	if err != nil || p.Accounts[0].Region != DefaultAzureRegion || p.Accounts[0].DefaultType != DefaultAzureInstanceType {
		t.Fatalf("pool = %+v, %v", p, err)
	}
	for name := range p.Types {
		if got := CloudTypeProvider(name); got != "azure" {
			t.Errorf("%s belongs to %s", name, got)
		}
	}
}

func TestCloudBilledDiskGB(t *testing.T) {
	for gb, want := range map[int]int{20: 32, 32: 32, 33: 64, 100: 128, 128: 128, 2000: 2048} {
		if got := CloudBilledDiskGB("azure", gb); got != want {
			t.Errorf("a disk of %d GB at Azure has %d, want %d", gb, got, want)
		}
	}
	if got := CloudBilledDiskGB("gcp", 100); got != 100 {
		t.Errorf("a disk at Google Cloud has %d GB", got)
	}
}

func TestCloudPoolRefusesWhatItCannotUse(t *testing.T) {
	for doc, want := range map[string]string{
		"github: token":                                           "deploy_key or off",
		"github_app: {id: 7}":                                     "both id",
		"github_app: {id: -1, key_file: /k}":                      "both id",
		"tailscale: {client_id: k}":                               "both client_id",
		"tailscale: {client_id: k, secret_file: /s, tag: node}":   "does not begin with tag:",
		"read_repos: [acme/lib]":                                  "needs cloud_pool.github_app",
		"{github_app: {id: 7, key_file: /k}, read_repos: [acme]}": "not owner/repo",
		"projects: ['']":                                          "projects",
		"hourly_cap_usd: .nan":                                    "hourly_cap_usd",
		"types: {t3.small: 0}":                                    "price per hour",
		"idle_destroy: 1m":                                        "idle_destroy",
		"idle_destroy: soon":                                      "idle_destroy",
		"sessions_per_node: 0":                                    "sessions_per_node",
		"disk_gb: 5":                                              "disk_gb",
		"provider: tencent":                                       "aws, gcp, azure only",
		"prefer: [tencent]":                                       "cloud_pool.prefer",
		"prefer: [gcp, gcp]":                                      "listed twice",
		"{provider: azure, types: {e2-medium: 0.05}}":             "no machine type of azure",
		"accounts: [gcp/work]":                                    "cloud.gcp.accounts.work.daily_budget_usd",
		"accounts: [aws, aws]":                                    "listed twice",
		"accounts: [gcp/]":                                        "invalid cloud account name",
		"{accounts: [aws, gcp], types: {t3.small: 0.03}}":         "no machine type of gcp",
	} {
		if err := readCloudPool(t, doc).Validate(nil); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", doc, err, want)
		}
	}
}

// TestCloudPoolAccounts: each account brings its region, budget and usual type, and the types and prices of its provider.
func TestCloudPoolAccounts(t *testing.T) {
	clouds := map[string]CloudProviderConfig{"gcp": {InstanceType: "e2-medium", Accounts: map[string]CloudProviderConfig{"work": {Region: "us-central1", DailyBudgetUSD: new(5.0)}}}}
	p, settings, err := readCloudPool(t, "accounts: [gcp/work, aws]\n").Resolve(clouds)
	if err != nil {
		t.Fatal(err)
	}
	want := []CloudPoolAccount{
		{Provider: "gcp", Account: "work", Region: "us-central1", DefaultType: "e2-medium", DailyCapUSD: 5},
		{Provider: "aws", Region: DefaultAWSRegion, DefaultType: DefaultAWSInstanceType, DailyCapUSD: DefaultCloudDailyBudgetUSD},
	}
	if !slices.Equal(p.Accounts, want) || len(p.Types) != 15 || p.DiskGBMonthUSD["gcp"] == p.DiskGBMonthUSD["aws"] {
		t.Fatalf("pool = %+v", p)
	}
	if !slices.Contains(settings, CloudPoolSetting{Path: "cloud.gcp.accounts.work.daily_budget_usd", Value: "5", Source: SettingConfig}) {
		t.Errorf("settings = %+v", settings)
	}
	if !slices.Contains(settings, CloudPoolSetting{Path: "cloud_pool.disk_gb_month_usd", Value: "0.096 at aws, 0.13 at gcp", Source: SettingDefault}) {
		t.Errorf("settings = %+v", settings)
	}
	for name := range p.Types {
		if got, dot := CloudTypeProvider(name), strings.Contains(name, "."); (got == "aws") != dot {
			t.Errorf("%s belongs to %s", name, got)
		}
	}
}

// TestCloudPoolEmptyListIsAChoice: an empty list has to survive the way through the file, or it would turn back into the default.
func TestCloudPoolEmptyListIsAChoice(t *testing.T) {
	c := readCloudPool(t, "providers: []\n")
	b, err := yaml.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	p, _, err := readCloudPool(t, string(b)).Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Providers) != 0 {
		t.Fatalf("pool = %+v", p)
	}
}

func TestCloudTypeCores(t *testing.T) {
	for name, want := range map[string]int{
		"t3.small": 2, "t3.large": 2, "c7i.xlarge": 4, "c7i.2xlarge": 8, "m7i.metal-24xl": 0,
		"e2-small": 2, "e2-medium": 2, "e2-standard-2": 2, "n2-highcpu-16": 16, "c4-standard-4-lssd": 4, "n2-custom-6-8192": 6, "e2-custom": 0,
		"Standard_B2als_v2": 2, "Standard_D4s_v5": 4, "Standard_DC16as_v5": 16,
	} {
		if got := CloudTypeCores(name); got != want {
			t.Errorf("%s: %d cores, want %d", name, got, want)
		}
	}
	for provider, d := range cloudPoolDefaults {
		if CloudTypeCores(d.machineType) < 4 {
			t.Errorf("the default type of %s is too small for builds: %s", provider, d.machineType)
		}
		if _, ok := d.types[d.machineType]; !ok {
			t.Errorf("the pool may not create the default type of %s", provider)
		}
		for name := range d.types {
			if CloudTypeCores(name) == 0 {
				t.Errorf("the cores of %s are unknown", name)
			}
		}
	}
}

// TestPoolPrefersFourCores: without the default type the pool takes the cheapest approved one that can build, and a small one only when it is chosen or nothing else is approved.
func TestPoolPrefersFourCores(t *testing.T) {
	for config, c := range map[string]struct {
		cloud CloudProviderConfig
		want  string
	}{
		"types: {Standard_B2als_v2: 0.04, Standard_B4als_v2: 0.15, Standard_D8s_v5: 0.4}": {want: "Standard_B4als_v2"},
		"types: {Standard_B2als_v2: 0.04, Standard_B2ms: 0.09}":                           {want: "Standard_B2ms"},
		"enabled: true":   {cloud: CloudProviderConfig{AllowedTypes: []string{"Standard_B2s", "Standard_D4as_v5"}}, want: "Standard_D4as_v5"},
		"provider: azure": {cloud: CloudProviderConfig{InstanceType: "Standard_B2ms"}, want: "Standard_B2ms"},
	} {
		p, _, err := readCloudPool(t, config).Resolve(map[string]CloudProviderConfig{"azure": c.cloud})
		if err != nil {
			t.Fatal(err)
		}
		if a, ok := p.Account("azure"); !ok || a.DefaultType != c.want {
			t.Errorf("%s: %+v, want %s", config, a, c.want)
		}
	}
}
