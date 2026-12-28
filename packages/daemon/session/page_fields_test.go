//go:build !js

package session

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/internal/fieldtest"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// A field that the quick bound does not count could let a page grow past its budget. The texts are made of characters that take the most room in JSON, so one missing field is enough to fail.
func TestRowBoundCountsEveryText(t *testing.T) {
	fieldtest.Each(t, func(t *testing.T, item *protocol.TimelineItem) {
		raw, err := json.Marshal(item)
		if err != nil {
			t.Fatal(err)
		}
		row := protocol.TimelineRow{SessionID: "s"}
		long := strings.ReplaceAll(string(raw), `a \"b\" \u003cc\u003e`, strings.Repeat(`\u0001`, 3000))
		if err := json.Unmarshal([]byte(long), &row.Item); err != nil {
			t.Fatal(err)
		}
		bound, ok := timelineRowMaxJSONBytes(&row)
		if !ok {
			return // measured exactly
		}
		if raw, err = json.Marshal(&row); err != nil {
			t.Fatal(err)
		}
		if len(raw)+1 > bound {
			t.Errorf("a row of %d bytes counts as at most %d", len(raw)+1, bound)
		}
	})
}
