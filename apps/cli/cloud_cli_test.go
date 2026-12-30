//go:build !js

package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/fleet/cloud"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/sshtunnel"
)

// bootingCloud sells one machine that never finishes booting.
type bootingCloud struct {
	created, destroyed atomic.Int32
}

func (c *bootingCloud) Offer(_ context.Context, s protocol.CloudNodeSpec) (cloud.Offer, error) {
	return cloud.Offer{Spec: s, Arch: "amd64", Image: "ubuntu", Price: protocol.CloudPrice{Known: true, Hourly: 0.0832, Currency: "USD"}}, nil
}

func (c *bootingCloud) Create(context.Context, cloud.Request) error {
	c.created.Add(1)
	c.destroyed.Store(0)
	return nil
}

func (c *bootingCloud) Destroy(context.Context, cloud.Request) error { c.destroyed.Add(1); return nil }

func (c *bootingCloud) Find(context.Context, cloud.Request) (*cloud.Machine, error) {
	if c.created.Load() == 0 || c.destroyed.Load() > 0 {
		return nil, nil
	}
	return &cloud.Machine{Address: "203.0.113.7"}, nil
}

func TestCLICloudCreatesNothingWithoutAnAcceptedPrice(t *testing.T) {
	t.Setenv("KAJI_HOST", "")
	t.Setenv("KAJI_HOME", "")
	t.Setenv("KAJI_SESSION_ID", "")
	provider := &bootingCloud{}
	home := t.TempDir()
	d, err := server.Start(server.Options{HomeDir: home, ListenAddr: "127.0.0.1:0", Cloud: &server.CloudOptions{
		PollInterval: 50 * time.Millisecond,
		Open:         func(string, map[string]string) (cloud.Provider, error) { return provider, nil },
		Installable:  func(string) error { return nil },
		Install:      func(context.Context, sshtunnel.Target, func(string)) error { return nil },
		Run: func(context.Context, sshtunnel.Target, string) (string, error) {
			return "", errors.New("connection refused")
		},
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	run := func(args ...string) (string, error) {
		return runCLI(t, append([]string{"--host", d.WSURL(), "-o", "json"}, args...)...)
	}
	fails := func(want string, args ...string) {
		t.Helper()
		if out, err := run(args...); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("%v: %v %s, want %q", args, err, out, want)
		}
	}

	fails("kaji cloud login aws", "cloud", "quote", "aws")
	t.Setenv("AWS_ACCESS_KEY_ID", "id")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "cloud-s3cret")
	if out, err := run("cloud", "login", "aws", "--from-env"); err != nil || strings.Contains(out, "cloud-s3cret") {
		t.Fatalf("login: %v %s", err, out)
	}
	if out, err := run("cloud", "list"); err != nil || strings.Contains(out, "cloud-s3cret") {
		t.Fatalf("list: %v %s", err, out)
	}
	if err := filepath.WalkDir(home, func(path string, e os.DirEntry, err error) error {
		if err != nil || !e.Type().IsRegular() {
			return nil
		}
		if b, _ := os.ReadFile(path); strings.Contains(string(b), "cloud-s3cret") {
			t.Errorf("%s holds the secret in plain text", path)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	stdin := os.Stdin
	os.Stdin, err = os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Stdin.Close(); os.Stdin = stdin })
	fails("nobody can be asked", "cloud", "create", "aws")
	fails("above --max-hourly", "cloud", "create", "aws", "--max-hourly", "0.08 USD")
	fails("is in USD", "cloud", "create", "aws", "--max-hourly", "5 CNY")
	fails("was not accepted", "cloud", "create", "aws", "--accept-unknown-price")

	out, err := run("cloud", "quote", "aws", "--name", "builder")
	var q protocol.CloudQuote
	if err != nil || json.Unmarshal([]byte(out), &q) != nil || q.ID == "" {
		t.Fatalf("quote: %v %s", err, out)
	}
	fails("has to name the price", "cloud", "approve", q.ID, "--price", "0.08 USD")
	fails("has to name the price", "cloud", "approve", q.ID, "--accept-unknown-price")
	t.Setenv("KAJI_SESSION_ID", "agent")
	fails("ask the user", "cloud", "approve", q.ID, "--price", "0.0832 USD")
	fails("ask the user", "cloud", "create", "aws", "--max-hourly", "1 USD")
	t.Setenv("KAJI_SESSION_ID", "")
	if n := provider.created.Load(); n != 0 {
		t.Fatalf("%d machines were created without an accepted price", n)
	}

	if out, err := run("cloud", "approve", q.ID, "--price", "0.0832 USD"); err != nil {
		t.Fatalf("approve: %v %s", err, out)
	}
	fails("no such quote", "cloud", "approve", q.ID, "--price", "0.0832 USD")
	fails("still needs", "cloud", "logout", "aws")
	wait := func(what string, done func(protocol.CloudStatus) bool) {
		t.Helper()
		for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(50 * time.Millisecond) {
			out, err := run("cloud", "list")
			var st protocol.CloudStatus
			if err != nil || json.Unmarshal([]byte(out), &st) != nil {
				t.Fatalf("list: %v %s", err, out)
			}
			if done(st) {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s: %s", what, out)
			}
		}
	}
	// Until the provider has listed a machine once, one that is destroyed keeps its node: the machine may still show up.
	boots := func(st protocol.CloudStatus) bool {
		return len(st.Nodes) == 1 && st.Nodes[0].Phase == protocol.CloudNodeBooting && st.Nodes[0].Address != ""
	}
	wait("the node does not boot", boots)
	if out, err := run("cloud", "destroy", "builder"); err != nil {
		t.Fatalf("destroy: %v %s", err, out)
	}
	wait("the node stays", func(st protocol.CloudStatus) bool { return len(st.Nodes) == 0 })
	if c, d := provider.created.Load(), provider.destroyed.Load(); c != 1 || d == 0 {
		t.Fatalf("%d machines created, %d destroy requests", c, d)
	}

	// Once the user approved the pool, a session may create what it covers and nobody is asked.
	t.Setenv("KAJI_SESSION_ID", "agent")
	fails("ask the user", "cloud", "pool", "enable")
	t.Setenv("KAJI_SESSION_ID", "")
	// The settings file is the one of this computer, which --on does not name.
	for _, action := range []string{"enable", "disable"} {
		if out, err := runCLI(t, "--home", home, "-o", "json", "cloud", "pool", action, "--on", "Build Server"); err == nil || !strings.Contains(err.Error(), "--on") {
			t.Fatalf("pool %s for another computer: %v %s", action, err, out)
		}
	}
	if out, err := runCLI(t, "--home", home, "-o", "json", "cloud", "pool", "enable"); err != nil || !strings.Contains(out, `"applied": true`) && !strings.Contains(out, `"applied":true`) {
		t.Fatalf("enable: %v %s", err, out)
	}
	t.Setenv("KAJI_SESSION_ID", "agent")
	fails("ask the user", "cloud", "create", "--type", "m7i.large", "--max-hourly", "1 USD")
	if out, err := run("cloud", "create", "--name", "pooled", "--image", "go"); err != nil || !strings.Contains(out, `"image": "go"`) && !strings.Contains(out, `"image":"go"`) {
		t.Fatalf("create within the budget: %v %s", err, out)
	}
	t.Setenv("KAJI_SESSION_ID", "")
	out, err = run("cloud", "pool")
	var pool struct {
		protocol.CloudPoolStatus
		Budget protocol.CloudBudget
	}
	if err != nil || json.Unmarshal([]byte(out), &pool) != nil || !pool.Enabled || pool.Budget.HourlyUSD < 0.0832 || len(pool.Settings) == 0 {
		t.Fatalf("pool: %v %s", err, out)
	}
	wait("the pooled node does not boot", boots)
	if out, err := run("cloud", "destroy", "pooled"); err != nil {
		t.Fatalf("destroy: %v %s", err, out)
	}
	wait("the node stays", func(st protocol.CloudStatus) bool { return len(st.Nodes) == 0 })
	if out, err := run("cloud", "logout", "aws"); err != nil {
		t.Fatalf("logout: %v %s", err, out)
	}
}

// TestCLICloudAccounts adds a named account, signs in to it and buys a node there, apart from the default account.
func TestCLICloudAccounts(t *testing.T) {
	t.Setenv("KAJI_HOST", "")
	t.Setenv("KAJI_HOME", "")
	t.Setenv("KAJI_SESSION_ID", "")
	provider := &bootingCloud{}
	home := t.TempDir()
	config := "cloud:\n  aws:\n    accounts:\n      work: {region: eu-west-1, daily_budget_usd: 5}\n"
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	d, err := server.Start(server.Options{HomeDir: home, ListenAddr: "127.0.0.1:0", Cloud: &server.CloudOptions{
		PollInterval: 50 * time.Millisecond,
		Open: func(_ string, credentials map[string]string) (cloud.Provider, error) {
			if credentials["accessKeyId"] != "work-id" {
				return nil, errors.New("the credentials of another account")
			}
			return provider, nil
		},
		Installable: func(string) error { return nil },
		Install:     func(context.Context, sshtunnel.Target, func(string)) error { return nil },
		Run: func(context.Context, sshtunnel.Target, string) (string, error) {
			return "", errors.New("connection refused")
		},
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	run := func(args ...string) (string, error) {
		return runCLI(t, append([]string{"--host", d.WSURL()}, args...)...)
	}
	t.Setenv("AWS_ACCESS_KEY_ID", "work-id")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "s3cret")
	if out, err := run("cloud", "login", "aws/home", "--from-env"); err == nil || !strings.Contains(err.Error(), "cloud.aws.accounts.home.daily_budget_usd") {
		t.Fatalf("login to an unknown account: %v %s", err, out)
	}
	if out, err := run("cloud", "login", "aws/work", "--from-env"); err != nil {
		t.Fatalf("login: %v %s", err, out)
	}
	if out, err := run("cloud", "quote", "aws"); err == nil || !strings.Contains(err.Error(), "kaji cloud login aws") {
		t.Fatalf("the default account has the credentials of another: %v %s", err, out)
	}
	if out, err := run("cloud", "create", "aws/work", "--name", "builder", "--max-hourly", "0.1 USD"); err != nil {
		t.Fatalf("create: %v %s", err, out)
	}
	out, err := run("-o", "json", "cloud", "list")
	var st protocol.CloudStatus
	if err != nil || json.Unmarshal([]byte(out), &st) != nil || len(st.Nodes) != 1 || st.Nodes[0].Spec.AccountRef() != "aws/work" || st.Nodes[0].Spec.Region != "eu-west-1" {
		t.Fatalf("list: %v %s", err, out)
	}
	for _, p := range st.Providers {
		if hourly := p.Budget.HourlyUSD; (p.Ref() == "aws/work") != (hourly > 0) || p.Ref() == "aws/work" && p.Budget.DailyUSD != 5 {
			t.Errorf("budget of %s = %+v", p.Ref(), p.Budget)
		}
	}
	if out, err := run("cloud", "list"); err != nil || strings.Count(out, "aws/work") != 2 {
		t.Errorf("the table names the account of %v %s", err, out)
	}
	if out, err := run("cloud", "logout", "aws/work"); err == nil || !strings.Contains(err.Error(), "still needs") {
		t.Errorf("logout with a node: %v %s", err, out)
	}
	if out, err := run("cloud", "destroy", "builder", "--force"); err != nil {
		t.Fatalf("destroy: %v %s", err, out)
	}
}
