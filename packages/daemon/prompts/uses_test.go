//go:build !js

package prompts

import (
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestKeepUse(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	l := NewLibrary(st, nil, nil, nil)
	for _, fields := range []map[string]string{nil, {}, {"who": strings.Repeat("x", protocol.PromptUseMaxBytes)}, {"who": "Ada"}} {
		if err := l.KeepUse(protocol.PromptUse{Prompt: "greet", Fields: fields}); err != nil {
			t.Fatal(err)
		}
	}
	uses, err := st.PromptUses("greet", "", "")
	if err != nil || len(uses) != 1 || uses[0].Fields["who"] != "Ada" {
		t.Fatalf("kept %+v, %v", uses, err)
	}
}
