//go:build !js

package toolcmd

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestPrintProviderPoolStatus(t *testing.T) {
	var buf bytes.Buffer
	oldOut := cmdutil.Stdout
	cmdutil.Stdout = &buf
	t.Cleanup(func() { cmdutil.Stdout = oldOut })

	reset := time.Date(2027, 1, 1, 15, 30, 0, 0, time.UTC)
	printProviderPoolStatus(protocol.ProviderPoolStatus{
		Enabled: true,
		Pools: []protocol.AccountPoolSummary{
			{
				Kind:          "claude",
				ActiveAccount: "claude-work",
				Accounts: []protocol.AccountPoolEntry{
					{Provider: "claude", Ready: true, Exhausted: true, HasQuota: true, UsedPercent: 100, ResetAt: &reset},
					{Provider: "claude-work", AccountDir: "~/.claude-work", Ready: true, HasQuota: true, UsedPercent: 25, Selected: true},
				},
				Overflow: &protocol.AccountPoolOverflow{Provider: protocol.EveryAPIClaudeProviderID, Ready: true},
			},
			{
				Kind:           "antigravity",
				ActiveAccount:  protocol.EveryAPIAntigravityProviderID,
				OverflowActive: true,
				Accounts: []protocol.AccountPoolEntry{
					{Provider: "antigravity", Ready: true, Exhausted: true, HasQuota: true, UsedPercent: 100},
				},
				Overflow: &protocol.AccountPoolOverflow{Provider: protocol.EveryAPIAntigravityProviderID, Ready: true},
			},
		},
	})
	out := buf.String()
	for _, want := range []string{
		"Account pool: enabled (credentials local only)",
		"claude-work",
		"ready (next)",
		"25% used",
		"everyapi-claude",
		"overflow (standby)",
		"everyapi-antigravity",
		"overflow (active)",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
}
