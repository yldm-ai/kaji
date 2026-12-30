//go:build !js

package server

import (
	"reflect"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// The reply with the usage history is written by hand, so a field of a row that is forgotten there never reaches the usage page.
func TestUsageHistoryReplyKeepsEveryField(t *testing.T) {
	start := time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC)
	row := protocol.UsageHistoryRow{
		Start: start, Provider: "codex", Model: "gpt-5", ProjectID: "p-1", Project: "app <one>", Workdir: "/work/app/wt-a",
		ServerID: "srv-1", ServerName: "build", Turns: 3, InputTokens: 900, CachedInputTokens: 40, OutputTokens: 100, CostUSD: 0.25, CostUnknown: true,
	}
	for v, i := reflect.ValueOf(row), 0; i < v.NumField(); i++ {
		if v.Field(i).IsZero() {
			t.Fatalf("the row of this test has no %s", v.Type().Field(i).Name)
		}
	}
	history := protocol.UsageHistory{Rows: []protocol.UsageHistoryRow{row, {Start: start, Provider: "claude"}}, Since: &start}
	data, err := marshalWireJSON(history)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"type":"session","payload":{"type":"` + protocol.MsgUsageHistoryResp + `","requestId":"r-1","data":` + string(data) + `}}`
	got, err := marshalSessionReply(protocol.MsgUsageHistoryResp, "r-1", "", "", true, history)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Fatalf("the reply is\n%s\nnot\n%s", got, want)
	}
}
