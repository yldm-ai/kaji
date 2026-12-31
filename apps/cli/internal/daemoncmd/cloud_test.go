//go:build !js

package daemoncmd

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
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
		if req, err := f.request(); err != nil || req.Spec.IdleMinutes != want {
			t.Errorf("--idle %q: %+v, %v", idle, req.Spec, err)
		}
	}
	for _, idle := range []string{"90s", "0m", "-5m", "soon"} {
		f := cloudSpecFlags{idle: idle}
		if _, err := f.request(); err == nil {
			t.Errorf("--idle %q was taken", idle)
		}
	}
	if _, err := (&cloudSpecFlags{setupFile: filepath.Join(t.TempDir(), "none.sh")}).request(); err == nil {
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
	if got := budgetLine(&protocol.CloudBudget{SpentUSD: 1.234, HourlyUSD: 0.2, DailyUSD: 30}); !strings.Contains(got, "1.23 of 30 USD spent today") {
		t.Errorf("budget: %s", got)
	}
	if got := budgetLine(nil); !strings.Contains(got, "unknown") {
		t.Errorf("unreadable: %s", got)
	}
	for want, p := range map[string]protocol.CloudPoolStatus{
		"kaji cloud pool enable":                         {},
		"at most 3 USD per hour at aws":                  {Enabled: true, Provider: "aws", HourlyCapUSD: 3},
		"per hour at gcp/work, aws":                      {Enabled: true, Provider: "gcp", Accounts: []string{"gcp/work", "aws"}, HourlyCapUSD: 3},
		"creates no node now: today's budget is used up": {Enabled: true, Blocked: "today's budget is used up"},
	} {
		if got := poolLine(p); !strings.Contains(got, want) {
			t.Errorf("pool: %s, want %q", got, want)
		}
	}
}

func TestCloudFollowUpCommandsIncludeOn(t *testing.T) {
	prev := cmdutil.FlagOn
	t.Cleanup(func() { cmdutil.FlagOn = prev })

	q := protocol.CloudQuote{ID: "abc123", Price: protocol.CloudPrice{Known: true, Hourly: 0.0544, Currency: "USD"}}

	cmdutil.FlagOn = ""
	if got := cloudApproveCommand(q); got != `kaji cloud approve abc123 --price "0.0544 USD"` {
		t.Errorf("approve without --on: %q", got)
	}
	if got := cloudCreatedLine("abc123"); !strings.Contains(got, "`kaji cloud list`") {
		t.Errorf("created without --on: %q", got)
	}
	if got := cloudDestroyLine("abc123", false); !strings.Contains(got, "`kaji cloud list`") {
		t.Errorf("destroy without --on: %q", got)
	}

	cmdutil.FlagOn = "mac-studio"
	if got := cloudApproveCommand(q); got != `kaji cloud approve abc123 --price "0.0544 USD" --on mac-studio` {
		t.Errorf("approve with --on: %q", got)
	}
	if got := cloudCreatedLine("abc123"); !strings.Contains(got, "`kaji cloud list --on mac-studio`") {
		t.Errorf("created with --on: %q", got)
	}
	if got := cloudDestroyLine("abc123", false); !strings.Contains(got, "`kaji cloud list --on mac-studio`") {
		t.Errorf("destroy with --on: %q", got)
	}
	if got := cloudDestroyLine("abc123", true); strings.Contains(got, "--on") {
		t.Errorf("forget should not mention --on: %q", got)
	}
}

// TestCloudAccountsNeedADaemonThatKnowsThem: an older one would take the credentials for its only account.
func TestCloudAccountsNeedADaemonThatKnowsThem(t *testing.T) {
	st := protocol.CloudStatus{Providers: []protocol.CloudProvider{{ID: "gcp", Name: "Google Cloud"}, {ID: "gcp", Account: "work", Name: "Google Cloud"}}}
	if p, err := cloudProvider(st, "gcp/work"); err != nil || p.Account != "work" || cloudTitle(p) != "Google Cloud (work)" {
		t.Errorf("gcp/work = %+v, %v", p, err)
	}
	if p, err := cloudProvider(st, "gcp"); err != nil || p.Account != "" {
		t.Errorf("gcp = %+v, %v", p, err)
	}
	if _, err := cloudProvider(st, "gcp/home"); err == nil || !strings.Contains(err.Error(), "update it first") {
		t.Errorf("an older daemon: %v", err)
	}
	st.Pool.Accounts = []string{"aws"}
	if _, err := cloudProvider(st, "gcp/home"); err == nil || !strings.Contains(err.Error(), "cloud.gcp.accounts.home") {
		t.Errorf("an account that is not configured: %v", err)
	}
	if _, err := cloudProvider(st, "ibm"); err == nil || !strings.Contains(err.Error(), "gcp/work") {
		t.Errorf("an unknown provider: %v", err)
	}
}

// TestPoolApproval: the command that spends money names every account with its limit and types.
func TestPoolApproval(t *testing.T) {
	p, _, err := protocol.CloudPoolConfig{Accounts: []string{"gcp/work", "aws"}}.Resolve(map[string]protocol.CloudProviderConfig{"gcp": {Accounts: map[string]protocol.CloudProviderConfig{"work": {DailyBudgetUSD: new(12.0)}}}})
	if err != nil {
		t.Fatal(err)
	}
	got := poolApproval(p)
	for _, want := range []string{"gcp/work in asia-northeast1, at most 12 USD per day, with e2-medium", "aws in ap-northeast-1, at most 30 USD per day, with c7i.2xlarge, c7i.large", "light:         aws t3.medium, 100 GB disk, 0.073 USD per hour, or 0.073 per session at 1 at once", "heavy:         gcp/work e2-standard-8, 160 GB disk, 0.377 USD per hour, or 0.189 per session at 2 at once", "At most:       42 USD per day and 3 USD per hour"} {
		if !strings.Contains(got, want) {
			t.Errorf("approval lacks %q:\n%s", want, got)
		}
	}
}

// TestCloudListHasALinePerNode: the reason of a node that failed may be a whole HTTP answer.
func TestCloudListHasALinePerNode(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdout
	os.Stdout = w
	printCloudStatus(protocol.CloudStatus{Nodes: []protocol.CloudNode{
		{ID: "one", Phase: protocol.CloudNodeFailed, Error: "refused\n-----\n{\n  \"error\": 1\n}" + strings.Repeat(" x", 900)},
		{ID: "two", Phase: protocol.CloudNodeReady, Missing: "The node is not signed in."},
	}}, time.Now())
	os.Stdout = old
	w.Close()
	raw, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	out := string(raw)
	lines := strings.Split(strings.TrimSpace(out[strings.Index(out, "ID "):]), "\n")
	if len(lines) != 3 || !strings.HasPrefix(lines[1], "one ") || len(lines[1]) > 500 || !strings.Contains(lines[1], `refused ----- { "error": 1 }`) || !strings.HasSuffix(strings.TrimSpace(lines[2]), "The node is not signed in.") {
		t.Errorf("%q", lines)
	}
}
