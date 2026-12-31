//go:build !js

package main

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestUsageHistoryAsksForThePeriodsItNames(t *testing.T) {
	var asked []time.Time
	addr := startScriptedDaemon(t, "", map[string]any{
		protocol.MsgUsageHistoryReq: scriptedReply(func(raw json.RawMessage) (any, error) {
			var req protocol.UsageHistoryRequest
			err := json.Unmarshal(raw, &req)
			asked = req.Starts
			return protocol.UsageHistory{}, err
		}),
	})
	// The rows of a day or a month begin at midnight, so its whole use stood under 00:00.
	cliFails(t, addr, "--by hour needs --hours", "usage", "history", "--by", "hour")
	cliFails(t, addr, "--by hour needs --hours", "usage", "history", "--by", "hour", "--from", "2026-03-01", "--to", "2026-03-02")
	cliFails(t, addr, "--by hour needs --hours", "usage", "history", "--by", "hour", "--all")
	// These showed 30 days.
	cliFails(t, addr, "--hours takes 1 to 400", "usage", "history", "--hours", "-3")
	cliFails(t, addr, "--hours takes 1 to 400", "usage", "history", "--hours", "0")
	if asked != nil {
		t.Fatalf("a refused command asked for %d periods", len(asked))
	}

	runCLICapture(t, addr, "usage", "history", "--hours", "3")
	if len(asked) != 3 || asked[1].Sub(asked[0]) != time.Hour {
		t.Errorf("the last three hours = %v", asked)
	}
	// Without --from the range began 29 days before today, which is after an end further back.
	runCLICapture(t, addr, "usage", "history", "--to", "2026-01-31")
	if len(asked) < 30 || !asked[0].Equal(time.Date(2026, 1, 2, 0, 0, 0, 0, time.Local)) || !asked[29].Equal(time.Date(2026, 1, 31, 0, 0, 0, 0, time.Local)) {
		t.Errorf("the 30 days to January 31 = %v", asked)
	}
}
