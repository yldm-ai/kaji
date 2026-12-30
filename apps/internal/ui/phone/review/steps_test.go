//go:build !js

package review

import (
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/internal/content/chatview"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestStepNamesTheFileOfAWindowsComputer reads files whose paths come from a session on Windows.
func TestStepNamesTheFileOfAWindowsComputer(t *testing.T) {
	read := func(file string) protocol.TimelineRow {
		return protocol.TimelineRow{Item: protocol.TimelineItem{Type: protocol.TimelineToolCall, Detail: &protocol.ToolCallDetail{Type: protocol.ToolDetailRead, FilePath: file}}}
	}
	one := chatview.Step{Rows: []protocol.TimelineRow{read(`C:\work\shop\main.go`)}}
	two := chatview.Step{Rows: []protocol.TimelineRow{read(`C:\work\shop\main.go`), read("/work/shop/cart.go")}}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return core.Text{TestID: "title", ContentFunc: func() string { return StepTitle(cx, one) }}
	}, nsgotest.Environment(core.Environment{Locale: "en"}))
	if got := app.Find("id:title").Text; got != "Read main.go" {
		t.Errorf("the step is called %q", got)
	}
	if got, _ := StepDetail(two); got != "main.go, cart.go" {
		t.Errorf("the step names the files %q", got)
	}
}

func TestTailLinesAgreesWithSplitAndJoin(t *testing.T) {
	refTail := func(s string, n int) string {
		all := strings.Split(s, "\n")
		return strings.Join(all[max(0, len(all)-n):], "\n")
	}
	for _, s := range []string{"", "one", "a\nb", "a\nb\nc\nd\ne", "a\nb\nc\nd\n", strings.Repeat("line\n", 15)} {
		for _, n := range []int{1, 2, 3, 5, 12} {
			if gotT, wantT := TailLines(s, n), refTail(s, n); gotT != wantT {
				t.Errorf("tailLines(%q, %d) = %q, want %q", s, n, gotT, wantT)
			}
		}
	}
}
