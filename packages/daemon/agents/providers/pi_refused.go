//go:build !js

package providers

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// refusedKey keeps with a session what its last turn was told the agent did not take, so that a refusal that stays so is told once.
const refusedKey = "refused"

// setThinkingLevel sets the thinking level of a turn and returns why the turn runs with another one, "" when it has the level. Pi and OMP answer a level the model does not have with success and take the nearest one, so the level in use is read back.
func (p *PiRPCProvider) setThinkingLevel(call func(string, map[string]any) (piRPCResponse, error), level string) string {
	resp, err := call("set_thinking_level", map[string]any{"level": level})
	if resp.Error != "" {
		return fmt.Sprintf("%s did not take the thinking level %s: %s", p.spec.Label, level, resp.Error)
	}
	if err != nil {
		return ""
	}
	state, err := call("get_state", nil)
	if err != nil {
		return ""
	}
	var st struct {
		ThinkingLevel string `json:"thinkingLevel"`
	}
	if json.Unmarshal(state.Data, &st) != nil || st.ThinkingLevel == "" || st.ThinkingLevel == level {
		return ""
	}
	return fmt.Sprintf("%s has no thinking level %s for this model and uses %s", p.spec.Label, level, st.ThinkingLevel)
}

// tellRefusals notes in the conversation what the agent did not take, unless the turn before told the same.
func tellRefusals(sink EventSink, before, now *protocol.SessionPersistenceHandle, refused []string) {
	said := strings.Join(refused, "\n")
	if now != nil && said != "" {
		if now.Metadata == nil {
			now.Metadata = make(map[string]any)
		}
		now.Metadata[refusedKey] = said
	}
	if before != nil {
		if told, _ := before.Metadata[refusedKey].(string); told == said {
			return
		}
	}
	for _, text := range refused {
		sink.OnNotice("warning", text)
	}
}
