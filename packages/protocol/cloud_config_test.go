package protocol

import (
	"math"
	"slices"
	"testing"
)

func TestValidateCloudConfig(t *testing.T) {
	usd := func(v float64) CloudProviderConfig { return CloudProviderConfig{DailyBudgetUSD: &v} }
	for name, c := range map[string]struct {
		id  string
		cfg CloudProviderConfig
		ok  bool
	}{
		"empty":             {"gcp", CloudProviderConfig{}, true},
		"zero budget":       {"aws", usd(0), true},
		"negative budget":   {"aws", usd(-1), false},
		"no number":         {"aws", usd(math.NaN()), false},
		"endless budget":    {"aws", usd(math.Inf(1)), false},
		"unknown provider":  {"gpc", CloudProviderConfig{}, false},
		"empty type":        {"gcp", CloudProviderConfig{AllowedTypes: []string{""}}, false},
		"layers":            {"gcp", CloudProviderConfig{Image: "base", Images: map[string]string{"base": "kaji-base"}}, true},
		"stock by name":     {"gcp", CloudProviderConfig{Image: CloudStockImage}, true},
		"missing layer":     {"gcp", CloudProviderConfig{Image: "cuda", Images: map[string]string{"base": "kaji-base"}}, false},
		"built-in layer":    {"gcp", CloudProviderConfig{Image: "go"}, true},
		"regional layer":    {"aws", CloudProviderConfig{Image: "cuda", Images: map[string]string{"cuda@ap-northeast-1": "ami-1"}}, true},
		"no region":         {"aws", CloudProviderConfig{Images: map[string]string{"go@": "ami-1"}}, false},
		"regional stock":    {"aws", CloudProviderConfig{Images: map[string]string{CloudStockImage + "@eu-west-1": "ami-1"}}, false},
		"no token":          {"aws", CloudProviderConfig{EveryAPIQuotaUSD: new(0.0)}, true},
		"no limit":          {"aws", CloudProviderConfig{EveryAPIQuotaUSD: new(-1.0)}, true},
		"negative quota":    {"aws", CloudProviderConfig{EveryAPIQuotaUSD: new(-2.0)}, false},
		"account":           {"aws", CloudProviderConfig{AccountID: "012345678901"}, true},
		"short account":     {"aws", CloudProviderConfig{AccountID: "12345678901"}, false},
		"account by name":   {"aws", CloudProviderConfig{AccountID: "acme-company"}, false},
		"project":           {"gcp", CloudProviderConfig{AccountID: "123456789012"}, false},
		"layer named stock": {"gcp", CloudProviderConfig{Images: map[string]string{CloudStockImage: "x"}}, false},
	} {
		if err := ValidateCloudConfig(map[string]CloudProviderConfig{c.id: c.cfg}); (err == nil) != c.ok {
			t.Errorf("%s: %v", name, err)
		}
	}
	if q := (CloudProviderConfig{}).EveryAPIQuota(); q != UnlimitedEveryAPIQuotaUSD {
		t.Errorf("without a setting a node may spend %v", q)
	}
	c := CloudProviderConfig{Images: map[string]string{"go": "kaji-go", "go@ap-northeast-1": "ami-1", "base": "kaji-base"}}
	if a, b := c.ImageFor("go", "ap-northeast-1"), c.ImageFor("go", "us-east-1"); a != "ami-1" || b != "kaji-go" {
		t.Errorf("regional image = %q, other region = %q", a, b)
	}
	if got := c.Layers(); !slices.Equal(got, []string{"base", "go"}) {
		t.Errorf("layers = %v", got)
	}
	if b := (CloudProviderConfig{}).DailyBudget(); b != DefaultCloudDailyBudgetUSD {
		t.Errorf("default budget = %v", b)
	}
	if b := usd(0).DailyBudget(); b != 0 {
		t.Errorf("a budget of 0 became %v", b)
	}
}

func TestCloudAccounts(t *testing.T) {
	account := func(name string, a CloudProviderConfig) map[string]CloudProviderConfig {
		return map[string]CloudProviderConfig{"gcp": {Images: map[string]string{"cuda": "x"}, Accounts: map[string]CloudProviderConfig{name: a}}}
	}
	for name, c := range map[string]struct {
		cfg map[string]CloudProviderConfig
		ok  bool
	}{
		"empty":                   {account("work-2", CloudProviderConfig{}), true},
		"image of the provider":   {account("work", CloudProviderConfig{Image: "cuda"}), true},
		"negative budget":         {account("work", CloudProviderConfig{DailyBudgetUSD: new(-1.0)}), false},
		"name with a dot":         {account("acme.com", CloudProviderConfig{}), false},
		"upper case":              {account("Work", CloudProviderConfig{}), false},
		"the name of the default": {account("default", CloudProviderConfig{}), false},
		"accounts of an account":  {account("work", CloudProviderConfig{Accounts: map[string]CloudProviderConfig{"x": {}}}), false},
	} {
		if err := ValidateCloudConfig(c.cfg); (err == nil) != c.ok {
			t.Errorf("%s: %v", name, err)
		}
	}
	clouds := map[string]CloudProviderConfig{"aws": {Region: "us-east-1", DailyBudgetUSD: new(10.0), EveryAPIQuotaUSD: new(5.0), Accounts: map[string]CloudProviderConfig{"work": {Region: "eu-west-1", EveryAPIQuotaUSD: new(0.0)}, "free": {DailyBudgetUSD: new(0.0)}}}}
	c, known := CloudAccountConfig(clouds, "aws", "work")
	if !known || c.Region != "eu-west-1" || c.DailyBudget() != 10 || c.EveryAPIQuota() != 0 || c.Accounts != nil {
		t.Errorf("work = %+v, %v", c, known)
	}
	ids := map[string]CloudProviderConfig{"aws": {AccountID: "111111111111", Accounts: map[string]CloudProviderConfig{"work": {AccountID: "222222222222"}, "free": {}}}}
	for name, want := range map[string]string{"": "111111111111", "work": "222222222222", "free": "", "gone": ""} {
		if c, _ := CloudAccountConfig(ids, "aws", name); c.AccountID != want {
			t.Errorf("the account ID of %q = %q, want %q", name, c.AccountID, want)
		}
	}
	clouds["gcp"] = CloudProviderConfig{DailyBudgetUSD: new(500.0), Accounts: map[string]CloudProviderConfig{"work": {}, "large": {DailyBudgetUSD: new(200.0)}}}
	if c, _ := CloudAccountConfig(clouds, "gcp", "work"); c.DailyBudget() != DefaultCloudDailyBudgetUSD {
		t.Errorf("the raised budget of the provider went to another account: %v", c.DailyBudget())
	}
	if c, _ := CloudAccountConfig(clouds, "gcp", "large"); c.DailyBudget() != 200 {
		t.Errorf("an account's own budget = %v", c.DailyBudget())
	}
	if c, _ := CloudAccountConfig(clouds, "aws", "free"); c.Region != "us-east-1" || c.DailyBudget() != 0 {
		t.Errorf("free = %+v", c)
	}
	if c, known := CloudAccountConfig(clouds, "aws", "gone"); known || c.DailyBudget() != 0 {
		t.Errorf("an account that is not configured = %+v, %v", c, known)
	}
	for ref, want := range map[string][2]string{"aws": {"aws", ""}, "gcp/work": {"gcp", "work"}} {
		if p, a, err := SplitCloudAccount(ref); err != nil || p != want[0] || a != want[1] || CloudAccountRef(p, a) != ref {
			t.Errorf("%s = %q %q %v", ref, p, a, err)
		}
	}
}
