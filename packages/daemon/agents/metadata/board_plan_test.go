//go:build !js

package metadata

import (
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestBoardPlanLimits(t *testing.T) {
	task := protocol.PlannedTask{Title: "Release build", Prompt: "Run a clean build"}
	for _, list := range [][]protocol.PlannedTask{
		nil, make([]protocol.PlannedTask, 9), {task, {Title: " RELEASE  BUILD ", Prompt: "other"}},
		{{Title: " ", Prompt: "test"}}, {{Title: "code", Prompt: " "}},
		{{Title: strings.Repeat("字", 101), Prompt: "test"}}, {{Title: "code", Prompt: strings.Repeat("x", 6001)}},
	} {
		if len(validateBoardPlan(&protocol.BoardPlan{Tasks: list})) == 0 {
			t.Fatal("invalid plan accepted")
		}
	}
	p := protocol.BoardPlan{Tasks: []protocol.PlannedTask{{Title: "  发布\n 测试 ", Prompt: "  构建\n验收 "}}}
	if len(validateBoardPlan(&p)) != 0 || p.Tasks[0].Title != "发布 测试" || p.Tasks[0].Prompt != "构建\n验收" {
		t.Fatalf("normalized plan: %+v", p)
	}
}
