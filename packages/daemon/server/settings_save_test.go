//go:build !js

package server

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestSavingSettingsKeepsWhatClientsDoNotSee has a client save the settings it was given. A setting that no client sees must be added here, with a value, and to what the daemon keeps.
func TestSavingSettingsKeepsWhatClientsDoNotSee(t *testing.T) {
	d := startTestDaemon(t, t.TempDir())
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cl := dialTestClient(t, ctx, client.Options{URL: d.WSURL()}, client.EventHandlers{})
	off := false
	want, err := d.cfgMgr.UpdateConfig(func(c *protocol.DaemonConfig) {
		c.GC.TempHours = 7
		c.AutoApprove = "off"
		c.EventWebhook.URL = "http://127.0.0.1:1/events"
		c.ControlCenter.WebhookURL = "http://127.0.0.1:1/center"
		c.PullRequestEvents.Enabled = &off
		c.CloudPool.Types = map[string]float64{"t3.small": 0.02}
		c.NodeCredentials.GitHub = "off"
		c.Rollout.Platforms = []string{"linux/arm64"}
		c.Cloud = map[string]protocol.CloudProviderConfig{"aws": {Region: "ap-northeast-1"}}
		c.PrivateHosts, c.TailnetEntry = true, &off
		c.WebUI.Enabled = true
		c.ComputerUseApps = []protocol.ComputerApp{{ID: "com.example.notes", Name: "Notes"}}
		c.ToolHooks = []protocol.ToolHook{{ID: "hook-1", When: protocol.ToolHookAfter, Command: "gofmt -w ."}}
		c.WakeHosts = map[string]string{"box": "provider wake box"}
	})
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := cl.GetDaemonConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cl.SetDaemonConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	before, after := reflect.ValueOf(want), reflect.ValueOf(d.cfgMgr.Config())
	for i := range before.NumField() {
		f := before.Type().Field(i)
		if f.Tag.Get("json") != "-" {
			continue
		}
		// A password would change who may connect to this test's daemon.
		if before.Field(i).IsZero() && f.Name != "PasswordHash" {
			t.Errorf("%s has no value in this test", f.Name)
		}
		if !reflect.DeepEqual(before.Field(i).Interface(), after.Field(i).Interface()) {
			t.Errorf("%s changed from %+v to %+v", f.Name, before.Field(i), after.Field(i))
		}
	}
}
