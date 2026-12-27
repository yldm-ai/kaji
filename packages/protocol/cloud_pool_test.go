package protocol

import (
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
	aws := p.Cloud("aws")
	if covered := p.Covered(); len(covered) != 1 || covered[0].Provider != "aws" {
		t.Fatalf("covered = %+v, want AWS only until somebody approves more", covered)
	}
	if p.Enabled || aws.Region != "ap-northeast-1" || aws.DailyCapUSD != 30 || p.DailyAlertUSD != 20 || p.HourlyCapUSD != 3 || p.IdleDestroy != 30*time.Minute {
		t.Fatalf("defaults = %+v", p)
	}
	if len(aws.Types) != 6 || aws.Types["t3.large"] != 0.1088 || aws.Types["c7i.xlarge"] != 0.2247 {
		t.Fatalf("types = %v", aws.Types)
	}
	for _, s := range settings {
		if s.Source != SettingDefault {
			t.Errorf("%s comes from %s", s.Path, s.Source)
		}
	}
}

func TestCloudPoolOverrides(t *testing.T) {
	p, settings, err := readCloudPool(t, "enabled: true\ntypes: {t3.small: 0.03, m7i.large: 0.13}\ndaily_alert_usd: 0\nidle_destroy: 1h\n").Resolve(map[string]CloudProviderConfig{"aws": {DailyBudgetUSD: new(12.5), InstanceType: "m7i.large"}})
	if err != nil {
		t.Fatal(err)
	}
	aws := p.Cloud("aws")
	if !p.Enabled || aws.DailyCapUSD != 12.5 || p.DailyAlertUSD != 0 || p.HourlyCapUSD != 3 || p.IdleDestroy != time.Hour || len(aws.Types) != 2 || aws.DefaultType != "m7i.large" {
		t.Fatalf("pool = %+v", p)
	}
	got := map[string]CloudPoolSetting{}
	for _, s := range settings {
		got[s.Path] = s
	}
	for key, want := range map[string][2]string{
		"cloud.aws.daily_budget_usd": {"12.5", SettingConfig},
		"cloud.aws.instance_type":    {"m7i.large", SettingConfig},
		"cloud.aws.region":           {"ap-northeast-1", SettingDefault},
		"cloud_pool.daily_alert_usd": {"0", SettingConfig}, // a zero is a choice, not a missing value
		"cloud_pool.hourly_cap_usd":  {"3", SettingDefault},
		"cloud_pool.types":           {"{t3.small: 0.03, m7i.large: 0.13}", SettingConfig},
		"cloud_pool.idle_destroy":    {"1h", SettingConfig},
	} {
		if got[key].Value != want[0] || got[key].Source != want[1] {
			t.Errorf("%s = %+v, want %v", key, got[key], want)
		}
	}
}

// TestCloudPoolTypesDecide: a usual machine type outside the pool's list does not stop the pool.
func TestCloudPoolTypesDecide(t *testing.T) {
	p, _, err := readCloudPool(t, "types: {t3.small: 0.03, m7i.large: 0.13}\n").Resolve(nil)
	if got := p.Cloud("aws").DefaultType; err != nil || got != "t3.small" {
		t.Fatalf("default type = %q, %v", got, err)
	}
}

func TestCloudPoolRefusesWhatItCannotUse(t *testing.T) {
	for doc, want := range map[string]string{
		"github: token":        "deploy_key or off",
		"projects: ['']":       "projects",
		"hourly_cap_usd: .nan": "hourly_cap_usd",
		"types: {t3.small: 0}": "price per hour",
		"idle_destroy: 1m":     "idle_destroy",
		"idle_destroy: soon":   "idle_destroy",
		"sessions_per_node: 0": "sessions_per_node",
		"disk_gb: 5":           "disk_gb",
		"provider: azure":      "aws and gcp only",
		"clouds: [aws, azure]": "aws and gcp only",
		"clouds: [gcp, gcp]":   "twice",
		"clouds: []":           "at least one cloud",
		// Also while the pool does not cover it, since its nodes count against a budget anyway.
		"gcp: {types: {e2-small: 0}}":   "cloud_pool.gcp.types",
		"gcp: {address_hour_usd: .inf}": "cloud_pool.gcp.address_hour_usd",
	} {
		if err := readCloudPool(t, doc).Validate(); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", doc, err, want)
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

// TestCloudPoolCloudsAreSeparate: each cloud has its own types, prices and daily budget, and settings that say so.
func TestCloudPoolCloudsAreSeparate(t *testing.T) {
	c := readCloudPool(t, "enabled: true\nclouds: [gcp, aws]\ntypes: {t3.small: 0.03}\ngcp: {types: {e2-medium: 0.05}, disk_gb_month_usd: 0.2}\n")
	p, settings, err := c.Resolve(map[string]CloudProviderConfig{"aws": {DailyBudgetUSD: new(5.0)}, "gcp": {DailyBudgetUSD: new(7.0), Region: "europe-west4"}})
	if err != nil {
		t.Fatal(err)
	}
	covered := p.Covered()
	if len(covered) != 2 || covered[0].Provider != "gcp" || covered[1].Provider != "aws" {
		t.Fatalf("covered = %+v", covered)
	}
	gcp, aws := covered[0], covered[1]
	if gcp.DailyCapUSD != 7 || gcp.Region != "europe-west4" || gcp.DefaultType != "e2-medium" || gcp.DiskGBMonthUSD != 0.2 || gcp.HourlyCapUSD != 3 {
		t.Errorf("gcp = %+v", gcp)
	}
	if aws.DailyCapUSD != 5 || aws.Region != DefaultAWSRegion || aws.DefaultType != "t3.small" || aws.DiskGBMonthUSD != 0.096 || aws.HourlyCapUSD != 3 {
		t.Errorf("aws = %+v", aws)
	}
	got := map[string]CloudPoolSetting{}
	for _, s := range settings {
		got[s.Path] = s
	}
	for path, want := range map[string]CloudPoolSetting{
		"cloud_pool.clouds":                {Value: "gcp, aws", Source: SettingConfig},
		"cloud_pool.types":                 {Value: "{t3.small: 0.03}", Source: SettingConfig},
		"cloud_pool.gcp.types":             {Value: "{e2-medium: 0.05}", Source: SettingConfig},
		"cloud_pool.gcp.address_hour_usd":  {Value: "0.005", Source: SettingDefault},
		"cloud.gcp.daily_budget_usd":       {Value: "7", Source: SettingConfig},
		"cloud_pool.gcp.disk_gb_month_usd": {Value: "0.2", Source: SettingConfig},
	} {
		if want.Path = path; got[path] != want {
			t.Errorf("%s = %+v, want %+v", path, got[path], want)
		}
	}
	p, _, err = CloudPoolConfig{Clouds: []string{"aws", "gcp"}}.Resolve(nil)
	if a, g := p.Cloud("aws").DailyCapUSD, p.Cloud("gcp").DailyCapUSD; err != nil || a != 30 || g != 500 {
		t.Errorf("default daily budgets = %v and %v, %v; want 30 and 500", a, g, err)
	}
	// The file keeps the form that is documented.
	b, err := yaml.Marshal(CloudPoolConfig{Enabled: true})
	if err != nil || string(b) != "enabled: true\n" {
		t.Errorf("yaml = %q, %v", b, err)
	}
}
