//go:build !js

package session

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/agents/providers"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// ownAgentService is a model service whose every answer reads 100,000 tokens and writes 10,000, at 2 and 8 USD for a million 0.28 USD. Told to work it runs a command five times before it is done.
func ownAgentService(t *testing.T, listed string) (url string, asked *atomic.Int32) {
	t.Helper()
	asked = new(atomic.Int32)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			if r.URL.Path != "/v1/models" {
				http.NotFound(w, r)
				return
			}
			fmt.Fprint(w, listed)
			return
		}
		var req struct {
			Messages []struct {
				Role    string `json:"role"`
				Content any    `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		asked.Add(1)
		steps, work := 0, false
		for _, m := range req.Messages {
			switch m.Role {
			case "user":
				// The agent adds messages of its own, which are neither.
				if text := fmt.Sprint(m.Content); strings.Contains(text, "work") || strings.Contains(text, "talk") {
					steps, work = 0, strings.Contains(text, "work")
				}
			case "tool":
				steps++
			}
		}
		w.Header().Set("Content-Type", "text/event-stream")
		reason := "stop"
		if work && steps < 5 {
			reason = "tool_calls"
			fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"call_%d\",\"type\":\"function\",\"function\":{\"name\":\"bash\",\"arguments\":\"{\\\"command\\\":\\\"sleep 0.1\\\",\\\"description\\\":\\\"Work\\\"}\"}}]}}]}\n\n", asked.Load())
		} else {
			fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"Done.\"}}]}\n\n")
		}
		fmt.Fprintf(w, "data: {\"choices\":[{\"finish_reason\":%q}],\"usage\":{\"prompt_tokens\":100000,\"completion_tokens\":10000}}\n\ndata: [DONE]\n\n", reason)
	}))
	t.Cleanup(srv.Close)
	return srv.URL + "/v1", asked
}

func newOwnAgentManager(t *testing.T, url string, limits protocol.DaemonConfig, facts map[string]protocol.ModelFacts) *Manager {
	t.Helper()
	t.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	reg := providers.NewRegistryWithSessions(protocol.DaemonConfig{Providers: map[string]protocol.ProviderUserConf{protocol.KajiAgentProviderID: {
		Env:        map[string]string{protocol.KajiAgentAPIKeyEnv: "test"},
		Options:    map[string]any{protocol.KajiAgentOptionBaseURL: url},
		ModelFacts: facts,
	}}}, t.TempDir(), nil)
	t.Cleanup(reg.Close)
	mgr, err := NewManager(st, reg)
	if err != nil {
		t.Fatal(err)
	}
	mgr.limits.settle = 20 * time.Millisecond
	mgr.SetLimitConfig(func() protocol.DaemonConfig { return limits })
	return mgr
}

func costUnknownRows(t *testing.T, mgr *Manager, sessionID string) (texts []string) {
	t.Helper()
	for _, r := range activeRows(t, mgr, sessionID) {
		if r.Item.ErrorCode == protocol.ErrorCodeCostUnpriced || r.Item.ErrorCode == protocol.ErrorCodeCostUnreported {
			texts = append(texts, r.Item.ErrorCode+" "+r.Item.TurnModel)
		}
	}
	return texts
}

// Kaji's own agent stops at the cost limit of a turn when the price of its model is known, whoever knows it, and otherwise the session says that the limit does not hold.
func TestOwnAgentKeepsToTheCostLimit(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the test's commands are for a POSIX shell")
	}
	price := func(in, out float64) map[string]protocol.ModelFacts {
		return map[string]protocol.ModelFacts{"house-model": {Price: &protocol.ModelPrice{Input: in, Output: out}}}
	}
	for name, tc := range map[string]struct {
		model, listed string
		entered       map[string]protocol.ModelFacts
		stops, tells  bool
	}{
		"a model of the catalog":        {model: "gpt-4.1", stops: true},
		"a price the user entered":      {model: "house-model", entered: price(2, 8), stops: true},
		"a price the service tells":     {model: "house-model", listed: `{"id":"house-model","pricing":{"prompt":"0.000002","completion":"0.000008"}}`, stops: true},
		"a model without a price":       {model: "house-model", listed: `{"id":"house-model"}`, tells: true},
		"a model the user calls free":   {model: "house-model", entered: price(0, 0)},
		"a price that is under a limit": {model: "house-model", entered: price(0.1, 0.1)},
	} {
		t.Run(name, func(t *testing.T) {
			url, asked := ownAgentService(t, `{"data":[`+tc.listed+`]}`)
			mgr := newOwnAgentManager(t, url, protocol.DaemonConfig{TurnMaxCostUSD: 0.5}, tc.entered)
			ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: protocol.KajiAgentProviderID, Model: tc.model, Mode: "full-access"}})
			if err != nil {
				t.Fatal(err)
			}
			for range 2 {
				send(t, mgr, protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "work"})
				waitTurnFinished(t, mgr, ag.ID)
				if tc.stops {
					break
				}
			}
			snap, _ := mgr.Get(ag.ID)
			_, stops := limitRows(t, mgr, ag.ID)
			told := costUnknownRows(t, mgr, ag.ID)
			if tc.stops != (len(stops) == 1 && stops[0].Kind == protocol.LimitTurnCost) || tc.stops != (asked.Load() < 6) {
				t.Errorf("stops = %+v after %d requests, error %q", stops, asked.Load(), snap.LastError)
			}
			if tc.tells != (len(told) == 1 && told[0] == protocol.ErrorCodeCostUnpriced+" house-model") {
				t.Errorf("told %q", told)
			}
			if tc.tells != (snap.Limits != nil && snap.Limits.CostUnknown) {
				t.Errorf("limits = %+v", snap.Limits)
			}
		})
	}
}

// A turn of the own agent knows only what it cost itself, and the counter of the session still goes on with each one, also after a restart.
func TestOwnAgentsTurnsAddUp(t *testing.T) {
	url, _ := ownAgentService(t, `{"data":[]}`)
	mgr := newOwnAgentManager(t, url, protocol.DaemonConfig{}, nil)
	ag, err := mgr.Create(protocol.CreateSessionRequest{Cwd: t.TempDir(), Config: protocol.SessionConfig{Provider: protocol.KajiAgentProviderID, Model: "gpt-4.1", Mode: "full-access"}})
	if err != nil {
		t.Fatal(err)
	}
	for turn := 1; turn <= 3; turn++ {
		if turn == 3 {
			reg := mgr.getRegistry()
			if mgr, err = NewManager(mgr.store, reg); err != nil {
				t.Fatal(err)
			}
		}
		send(t, mgr, protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "talk"})
		waitTurnFinished(t, mgr, ag.ID)
		snap, _ := mgr.Get(ag.ID)
		want := 0.28 * float64(turn)
		if snap.Limits == nil || math.Abs(snap.Limits.CostUsedUSD-want) > 1e-9 || snap.Usage == nil || math.Abs(snap.Usage.TotalCostUSD-want) > 1e-9 {
			t.Fatalf("after turn %d: limits = %+v, usage = %+v, want %v USD", turn, snap.Limits, snap.Usage, want)
		}
	}
	h, err := mgr.store.UsageHistory([]time.Time{time.Now().Add(-time.Hour)})
	if err != nil || len(h.Rows) != 1 || h.Rows[0].Turns != 3 || math.Abs(h.Rows[0].CostUSD-0.84) > 1e-9 {
		t.Fatalf("history = %+v, %v", h, err)
	}
}
