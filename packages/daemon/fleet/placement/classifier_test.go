package placement

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestTierClassifierDeterministicRulesSkipJev(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()

	tc := NewTierClassifier(TierClassifierOptions{
		Client: JevClient{
			Endpoint:    server.URL,
			TokenSource: func() (string, error) { return "sk-everyapi-test-secret", nil },
		},
	})

	cases := []struct {
		name    string
		said    TaskTier
		project TaskTier
		prompt  string
		want    TaskTier
	}{
		{"explicit request", TaskTierHeavy, "", "ambiguous prompt text sentinel-1", TaskTierHeavy},
		{"kaji.yaml project tier", "", TaskTierLight, "ambiguous prompt text sentinel-2", TaskTierLight},
		{"heavy keyword", "", "", "Build the secretalpha image now", TaskTierHeavy},
		{"light keyword", "", "", "Fix a typo in the README for secretbeta", TaskTierLight},
		{"empty prompt", "", "", "   ", TaskTierStandard},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := tc.Classify(context.Background(), c.said, c.project, c.prompt)
			if got.Tier != c.want || got.Source != "rules" || got.Ambiguous {
				t.Fatalf("got %+v, want tier=%s source=rules ambiguous=false", got, c.want)
			}
			reason := got.PlainReason()
			if !strings.Contains(reason, "source rules") {
				t.Errorf("reason %q missing source rules", reason)
			}
			for _, secret := range []string{"sentinel-1", "sentinel-2", "secretalpha", "secretbeta", "sk-everyapi-test-secret"} {
				if strings.Contains(reason, secret) {
					t.Errorf("reason %q leaked %q", reason, secret)
				}
			}
		})
	}
	if calls.Load() != 0 {
		t.Fatalf("deterministic rules must not call Jev; got %d calls", calls.Load())
	}
	stats := tc.Stats()
	if stats.Total != int64(len(cases)) || stats.RulesDirect != int64(len(cases)) || stats.JevAccepted != 0 {
		t.Fatalf("unexpected stats: %+v", stats)
	}
}

func TestTierClassifierJevChangesAndConfirmsTierAndCaches(t *testing.T) {
	const secretKey = "sk-everyapi-secret-key-do-not-leak"
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var req jevRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("decode: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if req.Model != jevDefaultModel {
			t.Errorf("model = %q, want %q", req.Model, jevDefaultModel)
		}
		choice, conf := "standard", 0.91
		switch {
		case strings.Contains(req.State, "changelog blurb"):
			choice, conf = "light", 0.95
		case strings.Contains(req.State, "15 microservices"):
			choice, conf = "heavy", 0.96
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"answers": map[string]any{
				"tier": map[string]any{
					"type":       "choice",
					"choice":     choice,
					"confidence": conf,
				},
			},
		})
	}))
	defer server.Close()

	tc := NewTierClassifier(TierClassifierOptions{
		Client: JevClient{
			Endpoint:    server.URL,
			TokenSource: func() (string, error) { return secretKey, nil },
		},
	})

	lightPrompt := "Draft a brief changelog blurb for the icon tweak secret-prompt-token"
	light := tc.Classify(context.Background(), "", "", lightPrompt)
	if light.Tier != TaskTierLight || light.RuleTier != TaskTierStandard || light.Source != "jev" || light.Cached || light.Confidence != 0.95 {
		t.Fatalf("light = %+v", light)
	}
	if reason := light.PlainReason(); !strings.Contains(reason, "source jev") || !strings.Contains(reason, "tier light") || !strings.Contains(reason, "confidence 0.95") || !strings.Contains(reason, "changed from rules standard") {
		t.Errorf("unexpected light reason: %q", reason)
	} else if strings.Contains(reason, "secret-prompt-token") || strings.Contains(reason, secretKey) {
		t.Errorf("reason leaked secret: %q", reason)
	}

	// Same prompt with different whitespace hits cache.
	cached := tc.Classify(context.Background(), "", "", "  Draft a brief   changelog blurb for the icon tweak secret-prompt-token \n")
	if cached.Tier != TaskTierLight || cached.Source != "jev" || !cached.Cached {
		t.Fatalf("cached = %+v", cached)
	}
	if !strings.Contains(cached.PlainReason(), "source jev, cached") {
		t.Errorf("cached reason = %q", cached.PlainReason())
	}

	heavy := tc.Classify(context.Background(), "", "", "Compile all 15 microservices and verify memory leaks")
	if heavy.Tier != TaskTierHeavy || heavy.Source != "jev" || !strings.Contains(heavy.PlainReason(), "changed from rules standard") {
		t.Fatalf("heavy = %+v, reason = %q", heavy, heavy.PlainReason())
	}

	standard := tc.Classify(context.Background(), "", "", "Add rate limiting middleware to the login endpoint")
	if standard.Tier != TaskTierStandard || standard.Source != "jev" || !strings.Contains(standard.PlainReason(), "confirmed rules standard") {
		t.Fatalf("standard = %+v, reason = %q", standard, standard.PlainReason())
	}

	if calls.Load() != 3 {
		t.Fatalf("expected 3 HTTP calls (4th was cache hit), got %d", calls.Load())
	}
	stats := tc.Stats()
	if stats.Total != 4 || stats.JevAccepted != 4 || stats.JevCacheHits != 1 || stats.JevChangedTier != 3 || stats.JevConfirmedTier != 1 || stats.JevFallbacks != 0 {
		t.Fatalf("unexpected stats: %+v", stats)
	}
}

func TestTierClassifierFallbacksOnFailure(t *testing.T) {
	t.Run("timeout", func(t *testing.T) {
		block := make(chan struct{})
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-block:
			case <-r.Context().Done():
			}
		}))
		defer func() {
			close(block)
			server.Close()
		}()
		tc := NewTierClassifier(TierClassifierOptions{
			Timeout: 60 * time.Millisecond,
			Client: JevClient{
				Endpoint:    server.URL,
				TokenSource: func() (string, error) { return "sk-test", nil },
			},
		})
		res := tc.Classify(context.Background(), "", "", "Ambiguous request that times out")
		if res.Tier != TaskTierStandard || res.Source != "rules" || res.Fallback != JevFallbackTimeout {
			t.Fatalf("got %+v", res)
		}
		if !strings.Contains(res.PlainReason(), "source rules, fallback timeout") {
			t.Errorf("reason = %q", res.PlainReason())
		}
	})

	t.Run("low confidence", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"answers":{"tier":{"type":"choice","choice":"heavy","confidence":0.62}}}`))
		}))
		defer server.Close()
		tc := NewTierClassifier(TierClassifierOptions{
			Client: JevClient{
				Endpoint:    server.URL,
				TokenSource: func() (string, error) { return "sk-test", nil },
			},
		})
		res := tc.Classify(context.Background(), "", "", "Ambiguous low-confidence task")
		if res.Tier != TaskTierStandard || res.Source != "rules" || res.Fallback != JevFallbackLowConfidence || res.Confidence != 0.62 {
			t.Fatalf("got %+v", res)
		}
		if reason := res.PlainReason(); !strings.Contains(reason, "fallback low_confidence, confidence 0.62") {
			t.Errorf("reason = %q", reason)
		}
	})

	t.Run("http 500 not cached", func(t *testing.T) {
		var fail atomic.Bool
		fail.Store(true)
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if fail.Load() {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			_, _ = w.Write([]byte(`{"answers":{"tier":{"type":"choice","choice":"heavy","confidence":0.94}}}`))
		}))
		defer server.Close()
		tc := NewTierClassifier(TierClassifierOptions{
			Client: JevClient{
				Endpoint:    server.URL,
				TokenSource: func() (string, error) { return "sk-test", nil },
			},
		})
		first := tc.Classify(context.Background(), "", "", "Transient failure ambiguous task")
		if first.Tier != TaskTierStandard || first.Source != "rules" || first.Fallback != JevFallbackHTTPStatus {
			t.Fatalf("first = %+v", first)
		}
		fail.Store(false)
		second := tc.Classify(context.Background(), "", "", "Transient failure ambiguous task")
		if second.Tier != TaskTierHeavy || second.Source != "jev" {
			t.Fatalf("second after recovery = %+v", second)
		}
	})

	t.Run("invalid tier", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"answers":{"tier":{"type":"choice","choice":"extreme","confidence":0.99}}}`))
		}))
		defer server.Close()
		tc := NewTierClassifier(TierClassifierOptions{
			Client: JevClient{
				Endpoint:    server.URL,
				TokenSource: func() (string, error) { return "sk-test", nil },
			},
		})
		res := tc.Classify(context.Background(), "", "", "Ambiguous invalid tier task")
		if res.Tier != TaskTierStandard || res.Source != "rules" || res.Fallback != JevFallbackInvalidTier {
			t.Fatalf("got %+v", res)
		}
	})

	t.Run("missing credential", func(t *testing.T) {
		tc := NewTierClassifier(TierClassifierOptions{
			Client: JevClient{
				TokenSource: func() (string, error) { return "", errMissingCredential{} },
			},
		})
		res := tc.Classify(context.Background(), "", "", "Ambiguous no-cred task")
		if res.Tier != TaskTierStandard || res.Source != "rules" || res.Fallback != JevFallbackNoCredential {
			t.Fatalf("got %+v", res)
		}
	})
}

func TestTierClassifierDeduplicatesConcurrentCalls(t *testing.T) {
	var calls atomic.Int32
	started := make(chan struct{})
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			close(started)
		}
		<-release
		_, _ = w.Write([]byte(`{"answers":{"tier":{"type":"choice","choice":"light","confidence":0.93}}}`))
	}))
	defer server.Close()

	tc := NewTierClassifier(TierClassifierOptions{
		Client: JevClient{
			Endpoint:    server.URL,
			TokenSource: func() (string, error) { return "sk-test", nil },
		},
	})

	const n = 4
	results := make([]TierClassification, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			results[idx] = tc.Classify(context.Background(), "", "", "Concurrent ambiguous phrasing")
		}(i)
	}
	<-started
	time.Sleep(25 * time.Millisecond)
	close(release)
	wg.Wait()

	if calls.Load() != 1 {
		t.Fatalf("expected singleflight to send 1 request, got %d", calls.Load())
	}
	for i, r := range results {
		if r.Tier != TaskTierLight || r.Source != "jev" {
			t.Errorf("result[%d] = %+v", i, r)
		}
	}
}

func TestEveryAPIRelayKeyReadsXDGConfigAndOverride(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("EVERYAPI_CREDENTIALS", "")

	dotConfig := filepath.Join(dir, ".config", "everyapi", "credentials.json")
	if err := os.MkdirAll(filepath.Dir(dotConfig), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dotConfig, []byte(`{"relay_key":"sk-home-config"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := everyAPIRelayKey(); err != nil || got != "sk-home-config" {
		t.Fatalf("home .config lookup: got %q, %v", got, err)
	}

	override := filepath.Join(dir, "custom.json")
	if err := os.WriteFile(override, []byte(`{"relay_key":"sk-override"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("EVERYAPI_CREDENTIALS", override)
	if got, err := everyAPIRelayKey(); err != nil || got != "sk-override" {
		t.Fatalf("override lookup: got %q, %v", got, err)
	}
}
