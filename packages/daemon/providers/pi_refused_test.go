//go:build !js && !windows

package providers

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// strictPi knows one model and the levels off to high, and as Pi does it answers a level the model does not have with success and takes the nearest one.
const strictPi = `#!/bin/sh
level=medium
while read -r line; do
  id=$(printf '%s' "$line" | sed 's/.*"id":"\([^"]*\)".*/\1/')
  answer() { printf '{"id":"%s","type":"response",%s}\n' "$id" "$1"; }
  case "$line" in
  *'"get_state"'*) answer '"command":"get_state","success":true,"data":{"sessionId":"s1","sessionFile":"","thinkingLevel":"'$level'"}' ;;
  *known-model*'"set_model"'*) answer '"command":"set_model","success":true' ;;
  *'"set_model"'*) answer '"command":"set_model","success":false,"error":"Model not found"' ;;
  *'"level":"broken"'*) answer '"command":"set_thinking_level","success":false,"error":"Unknown level"' ;;
  *'"level":"max"'*) level=high; answer '"command":"set_thinking_level","success":true' ;;
  *'"level":"off"'*) level=off; answer '"command":"set_thinking_level","success":true' ;;
  *'"prompt"'*) answer '"command":"prompt","success":true'; echo '{"type":"agent_end","willRetry":false}' ;;
  *) answer '"success":true,"data":{}' ;;
  esac
done
`

func TestPiSaysWhatItDidNotTake(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "pi")
	if err := os.WriteFile(bin, []byte(strictPi), 0o755); err != nil {
		t.Fatal(err)
	}
	p := fakePiProvider(bin)
	req := TurnRequest{Cwd: t.TempDir(), Prompt: "hello"}
	noHigher := "warning:Pi has no thinking level max for this model and uses high"
	for _, step := range []struct {
		model, level string
		want         []string
	}{
		{"acme/known-model", "off", nil},
		{"acme/known-model", "max", []string{noHigher}},
		{"acme/known-model", "max", nil}, // told in the turn before
		{"acme/known-model", "off", nil},
		{"acme/known-model", "max", []string{noHigher}},
		{"acme/known-model", "broken", []string{"warning:Pi did not take the thinking level broken: Unknown level"}},
		{"acme/gone", "off", []string{"warning:Pi did not take the model acme/gone: Model not found"}},
	} {
		sink := newRecordingSink()
		req.Model, req.ThinkingOption = step.model, step.level
		res, err := p.RunTurn(context.Background(), req, sink)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(sink.notices, step.want) {
			t.Errorf("%s with %s: notices %q, want %q", step.model, step.level, sink.notices, step.want)
		}
		if res.Persistence == nil {
			t.Fatal("the session is not kept")
		}
		req.Resume = res.Persistence
	}
}
