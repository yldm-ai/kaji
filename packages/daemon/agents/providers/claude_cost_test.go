//go:build !js

package providers

import (
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// A resumed conversation's process tells the cost that the last one saved together with its own, and the session has the saved part already.
func TestClaudeCountsAResumedCostOnce(t *testing.T) {
	state := func(cost string) string {
		return `{"type":"cost-state","sessionId":"s-1","totalCostUSD":` + cost + `,"modelUsage":{}}` + "\n"
	}
	said := `{"type":"user","message":{"content":"{\"type\":\"cost-state\",\"totalCostUSD\":9}"}}` + "\n"
	far := strings.Repeat(said, 2*(256<<10)/len(said))
	for name, c := range map[string]struct {
		transcript  string
		soFar, told float64
		want        float64
	}{
		"saved by the last process":      {said + state("0.5") + said + state("2") + said, 2, 2.25, 2.25},
		"saved long ago":                 {state("2") + far, 3, 2.25, 3.25},
		"forked from another session":    {state("2"), 0, 2.25, 0.25},
		"saved, but counted from zero":   {state("2"), 2, 0.25, 2.25},
		"never saved":                    {said, 2, 0.25, 2.25},
		"a turn that cost nothing":       {state("2"), 2, 2, 2},
		"ended before its line was full": {state("2") + `{"type":"cost-state",`, 2, 0.25, 2.25},
	} {
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			dir := filepath.Join(home, "projects", "-work")
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "s-1.jsonl"), []byte(c.transcript), 0o600); err != nil {
				t.Fatal(err)
			}
			req := TurnRequest{CostSoFar: c.soFar, Resume: &protocol.SessionPersistenceHandle{Provider: "claude", ProviderSessionID: "s-1"}, Launch: LaunchOverride{Env: map[string]string{"CLAUDE_CONFIG_DIR": home}}}
			counter := newClaudeCost(req)
			if got := counter.total(c.told); math.Abs(got-c.want) > 1e-9 {
				t.Fatalf("the session cost %v so far, want %v", got, c.want)
			}
			if got := counter.total(c.told + 3); math.Abs(got-c.want-3) > 1e-9 {
				t.Fatalf("after another turn the session cost %v so far, want %v", got, c.want+3)
			}
		})
	}
}

// The mark of a saved cost can lie on the border of two parts of the transcript.
func TestLastClaudeCostStateAtEveryPlace(t *testing.T) {
	line := `{"type":"cost-state","totalCostUSD":1.5}` + "\n"
	const step = 256 << 10
	for after := step - len(line) - 2; after <= step+2; after++ {
		text := strings.Repeat(" ", 100) + line + strings.Repeat(" ", after)
		if got := lastClaudeCostState(strings.NewReader(text), int64(len(text))); got != 1.5 {
			t.Fatalf("%d bytes before the end: %v", after, got)
		}
	}
}
