//go:build !js && !windows

package providers

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// modelLevels is an ACP agent whose thinking levels belong to the model: a and b can be told not to think, b thinks until it is, and c always does.
const modelLevels = `#!/bin/sh
model=a level=off
options() {
  levels='{"value":"off","name":"Off"},{"value":"high","name":"High"}'
  [ $model = c ] && levels='{"value":"low","name":"Low"},{"value":"high","name":"High"}'
  printf '"configOptions":[{"id":"model","name":"Model","category":"model","type":"select","currentValue":"%s","options":[{"value":"a","name":"A"},{"value":"b","name":"B"},{"value":"c","name":"C"}]},{"id":"effort","name":"Effort","category":"thought_level","type":"select","currentValue":"%s","options":[%s]}]' $model $level "$levels"
}
while read -r line; do
  id=$(printf '%s' "$line" | sed 's/.*"id":\([0-9]*\).*/\1/')
  answer() { printf '{"jsonrpc":"2.0","id":%s,"result":{%s}}\n' "$id" "$1"; }
  value=$(printf '%s' "$line" | sed 's/.*"value":"\([a-z]*\)".*/\1/')
  case "$line" in
  *'"initialize"'*) answer '"protocolVersion":1' ;;
  *'"session/new"'*) answer '"sessionId":"s1",'"$(options)" ;;
  *'"session/set_config_option"'*'"model"'*) model=$value level=high; echo "model=$value" >> "$CALLS"; answer "$(options)" ;;
  *'"session/set_config_option"'*) level=$value; echo "effort=$value" >> "$CALLS"; answer "$(options)" ;;
  *'"session/prompt"'*) echo "asked $model $level" >> "$CALLS"; answer '"stopReason":"end_turn"' ;;
  esac
done
`

// The chosen level holds for the chosen model, although that one starts with a level of its own.
func TestACPThinkingLevelFollowsTheModel(t *testing.T) {
	dir := t.TempDir()
	bin, calls := filepath.Join(dir, "agent"), filepath.Join(dir, "calls")
	if err := os.WriteFile(bin, []byte(modelLevels), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CALLS", calls)
	p := NewACPProvider(ACPProviderSpec{ID: "levels", Label: "Levels", Command: bin, Args: []string{"acp"}}, protocol.ProviderUserConf{})
	var last *protocol.SessionPersistenceHandle
	for _, step := range []struct {
		model, level, calls string
		notices             []string
	}{
		{"a", "off", "asked a off", nil},
		{"b", "off", "model=b effort=off asked b off", nil},
		{"b", "high", "model=b asked b high", nil},
		{"c", "off", "model=c asked c high", []string{"warning:Levels has no thinking level off for this model and uses high"}},
	} {
		_ = os.Remove(calls)
		sink := newRecordingSink()
		res, err := p.RunTurn(context.Background(), TurnRequest{Cwd: t.TempDir(), Prompt: "go", Model: step.model, ThinkingOption: step.level}, sink)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := os.ReadFile(calls)
		if got := strings.Join(strings.Fields(string(raw)), " "); got != step.calls || !slices.Equal(sink.notices, step.notices) {
			t.Errorf("%s with %s: %q and notices %q, want %q and %q", step.model, step.level, got, sink.notices, step.calls, step.notices)
		}
		last = res.Persistence
	}
	if last.Metadata[refusedKey] == nil {
		t.Error("the session does not know that it told of the refused level")
	}
}
