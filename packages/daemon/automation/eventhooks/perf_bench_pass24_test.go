//go:build !js

package eventhooks

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"

	jsonv2 "github.com/go-json-experiment/json"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestPass24ParseReceivedLineParity(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Millisecond)
	cases := []struct {
		name string
		line string
	}{
		{
			name: "normal",
			line: func() string {
				b, _ := json.Marshal(protocol.HookEvent{ID: "ev-1", Type: protocol.HookSessionFinished, Time: now, ServerID: "srv-1", Stream: "s1", HostSequence: 42})
				l, _ := json.Marshal(receivedLine{TS: 1700000000.5, Body: string(b)})
				return string(l)
			}(),
		},
		{
			name: "with_backlog",
			line: func() string {
				b, _ := json.Marshal(protocol.HookEvent{ID: "ev-2", Type: protocol.HookSessionFinished, Time: now, ServerID: "srv-1", Backlog: &protocol.HookBacklog{Count: 3}})
				l, _ := json.Marshal(receivedLine{TS: 1700000001, Body: string(b)})
				return string(l)
			}(),
		},
		{
			name: "case_insensitive_keys",
			line: `{"TS":1,"BODY":"{\"ID\":\"ev-3\",\"TYPE\":\"session.finished\",\"ServerId\":\"srv-2\"}"}`,
		},
		{
			name: "duplicate_keys",
			line: `{"body":"{\"id\":\"old\",\"id\":\"ev-4\",\"type\":\"session.finished\",\"hostSequence\":1,\"hostSequence\":9}"}`,
		},
		{
			name: "null_fields",
			line: `{"body":"{\"id\":\"ev-5\",\"type\":null,\"serverId\":null,\"backlog\":null}"}`,
		},
		{
			name: "missing_id",
			line: `{"body":"{\"type\":\"session.finished\"}"}`,
		},
		{
			name: "invalid_json",
			line: `{"body":"{broken"}`,
		},
		{
			name: "invalid_outer",
			line: `{broken`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var wantL receivedLine
			var wantHead eventHead
			wantOK := jsonv2.Unmarshal([]byte(tc.line), &wantL, eventJSONUnmarshalOpts) == nil &&
				jsonv2.Unmarshal([]byte(wantL.Body), &wantHead, eventJSONUnmarshalOpts) == nil &&
				wantHead.ID != ""

			gotBody, gotHead, gotOK := parseReceivedLine([]byte(tc.line))
			if gotOK != wantOK {
				t.Fatalf("ok mismatch: got=%v want=%v", gotOK, wantOK)
			}
			if !wantOK {
				return
			}
			if string(gotBody) != wantL.Body {
				t.Fatalf("body mismatch: got=%q want=%q", string(gotBody), wantL.Body)
			}
			if !reflect.DeepEqual(gotHead, wantHead) {
				t.Fatalf("head mismatch:\n got=%+v\nwant=%+v", gotHead, wantHead)
			}
		})
	}
}
