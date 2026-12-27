//go:build !js

package daemoncmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestParseCloudPrice(t *testing.T) {
	for in, want := range map[string]string{
		"0.0832 USD": "0.0832 USD/h", "0.2 usd": "0.2 USD/h", " 1.5  CNY ": "1.5 CNY/h", "0 USD": "0 USD/h",
		"": "", "0.2": "", "USD": "", "-1 USD": "", "NaN USD": "", "Inf USD": "", "0.2 US": "", "0,2 USD": "",
	} {
		v, currency, err := parseCloudPrice("price", in)
		got := ""
		if err == nil {
			got = formatCloudPrice(protocol.CloudPrice{Known: true, Hourly: v, Currency: currency})
		}
		if got != want {
			t.Errorf("%q = %q, %v; want %q", in, got, err, want)
		}
	}
}

func TestAcceptsCloudPrice(t *testing.T) {
	known := protocol.CloudPrice{Known: true, Hourly: 0.2, Currency: "USD"}
	for _, tc := range []struct {
		name     string
		price    protocol.CloudPrice
		limited  bool
		limit    float64
		currency string
		unknown  bool
		want     bool
		err      string
	}{
		{name: "nothing accepted", price: known},
		{name: "at the limit", price: known, limited: true, limit: 0.2, currency: "USD", want: true},
		{name: "above the limit", price: known, limited: true, limit: 0.19, currency: "USD", err: "above --max-hourly"},
		{name: "another currency", price: known, limited: true, limit: 5, currency: "CNY", err: "is in USD"},
		{name: "a known price is not an unknown one", price: known, unknown: true},
		{name: "a limit says nothing about an unknown price", limited: true, limit: 5, currency: "USD"},
		{name: "unknown and accepted", unknown: true, want: true},
	} {
		got, err := acceptsCloudPrice(tc.price, tc.limited, tc.limit, tc.currency, tc.unknown)
		if got != tc.want || (err == nil) != (tc.err == "") || (err != nil && !strings.Contains(err.Error(), tc.err)) {
			t.Errorf("%s: %v, %v", tc.name, got, err)
		}
	}
}

func TestCloudSpecFlags(t *testing.T) {
	for idle, want := range map[string]int{"": 0, "never": protocol.CloudIdleNever, "45m": 45, "2h": 120} {
		f := cloudSpecFlags{idle: idle}
		if req, err := f.request("aws"); err != nil || req.Spec.IdleMinutes != want || req.Spec.Provider != "aws" {
			t.Errorf("--idle %q: %+v, %v", idle, req.Spec, err)
		}
	}
	for _, idle := range []string{"90s", "0m", "-5m", "soon"} {
		f := cloudSpecFlags{idle: idle}
		if _, err := f.request("aws"); err == nil {
			t.Errorf("--idle %q was taken", idle)
		}
	}
	if _, err := (&cloudSpecFlags{setupFile: filepath.Join(t.TempDir(), "none.sh")}).request("aws"); err == nil {
		t.Error("a missing setup script was ignored")
	}
}

func TestReadCloudCredentials(t *testing.T) {
	aws := protocol.CloudProvider{ID: "aws", Fields: []protocol.CloudCredentialField{{Name: "accessKeyId", Env: "KAJI_TEST_CLOUD_ID"}, {Name: "secretAccessKey", Env: "KAJI_TEST_CLOUD_SECRET"}}}
	gcp := protocol.CloudProvider{ID: "gcp", Fields: []protocol.CloudCredentialField{{Name: "serviceAccount"}}}
	read := func(p protocol.CloudProvider, fromEnv bool, text string) (map[string]string, error) {
		path := filepath.Join(t.TempDir(), "in")
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		in, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer in.Close()
		return readCloudCredentials(p, fromEnv, in)
	}
	if got, err := read(aws, false, `{"accessKeyId":"id","secretAccessKey":"s3cret"}`+"\n"); err != nil || got["accessKeyId"] != "id" || got["secretAccessKey"] != "s3cret" {
		t.Errorf("JSON: %v, %v", got, err)
	}
	if got, err := read(gcp, false, "{\"type\":\"service_account\"}\n"); err != nil || got["serviceAccount"] != `{"type":"service_account"}` {
		t.Errorf("key file: %v, %v", got, err)
	}
	if _, err := read(aws, false, "s3cret"); err == nil || strings.Contains(err.Error(), "s3cret") || !strings.Contains(err.Error(), "secretAccessKey") {
		t.Errorf("not JSON: %v", err)
	}
	t.Setenv("KAJI_TEST_CLOUD_ID", "id")
	t.Setenv("KAJI_TEST_CLOUD_SECRET", "")
	if _, err := read(aws, true, ""); err == nil || !strings.Contains(err.Error(), "KAJI_TEST_CLOUD_SECRET") {
		t.Errorf("a missing variable: %v", err)
	}
	t.Setenv("KAJI_TEST_CLOUD_SECRET", "s3cret")
	if got, err := read(aws, true, ""); err != nil || got["secretAccessKey"] != "s3cret" {
		t.Errorf("environment: %v, %v", got, err)
	}
}

func TestCloudBudgetLines(t *testing.T) {
	if got := budgetLine("AWS", &protocol.CloudBudget{SpentUSD: 1.234, HourlyUSD: 0.2, DailyUSD: 30}); !strings.Contains(got, "AWS: 1.23 of 30 USD spent today") {
		t.Errorf("budget: %s", got)
	}
	if got := budgetLine("AWS", nil); !strings.Contains(got, "unknown") {
		t.Errorf("unreadable: %s", got)
	}
	for want, p := range map[string]protocol.CloudPoolStatus{
		"kaji cloud pool enable":                                     {},
		"at most 3 USD per hour at aws":                              {Enabled: true, Provider: "aws", HourlyCapUSD: 3},
		"at each of aws and gcp\nNo node at gcp now: no credentials": {Enabled: true, Provider: "aws", HourlyCapUSD: 3, Clouds: []protocol.CloudPoolCloudStatus{{Provider: "aws"}, {Provider: "gcp", Blocked: "no credentials"}}},
		"creates no node now: today's budget is used up":             {Enabled: true, Blocked: "today's budget is used up"},
	} {
		if got := poolLine(p); !strings.Contains(got, want) {
			t.Errorf("pool: %s, want %q", got, want)
		}
	}
}

// TestPoolEnableApprovesWhatItShows: a plain enable covers every cloud, and never widens a choice that somebody made.
func TestPoolEnableApprovesWhatItShows(t *testing.T) {
	for name, c := range map[string]struct {
		pool  protocol.CloudPoolConfig
		named []string
		want  string
	}{
		"new":                          {want: "aws,gcp"},
		"one by name":                  {named: []string{"gcp"}, want: "gcp"},
		"named twice":                  {named: []string{"gcp", "gcp"}, want: "gcp"},
		"approved before gcp":          {pool: protocol.CloudPoolConfig{Enabled: true}, want: "aws,gcp"},
		"added to an older approval":   {pool: protocol.CloudPoolConfig{Enabled: true}, named: []string{"gcp"}, want: "aws,gcp"},
		"chosen in the settings":       {pool: protocol.CloudPoolConfig{Clouds: []string{"aws"}}, want: "aws"},
		"chosen in the older setting":  {pool: protocol.CloudPoolConfig{Provider: "aws"}, want: "aws"},
		"named while the pool was off": {pool: protocol.CloudPoolConfig{Clouds: []string{"aws"}}, named: []string{"gcp"}, want: "gcp"},
	} {
		if got := strings.Join(cloudsToEnable(c.pool, c.named), ","); got != c.want {
			t.Errorf("%s: %s, want %s", name, got, c.want)
		}
	}
	p, _, err := protocol.CloudPoolConfig{Clouds: []string{"aws", "gcp"}}.Resolve(map[string]protocol.CloudProviderConfig{"gcp": {DailyBudgetUSD: new(12.0)}})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"aws in ap-northeast-1", "t3.large", "30 USD per day", "gcp in asia-northeast1", "e2-standard-2", "12 USD per day", "together: at most 42 USD per day"} {
		if got := poolApproval(p); !strings.Contains(got, want) {
			t.Errorf("the approval does not say %q:\n%s", want, got)
		}
	}
}
