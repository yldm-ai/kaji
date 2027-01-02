package placement

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func testCandidate(id, serverID, name, osName, arch string, cloud, overflow bool, cores int, cpu, mem float64, freeSlots, running, maxSessions int, labels map[string]string) Candidate {
	lbls := map[string]string{
		protocol.HostLabelOS:   osName,
		protocol.HostLabelArch: arch,
		protocol.HostLabelHost: name,
	}
	for k, v := range labels {
		lbls[k] = v
	}
	slotsVal := freeSlots
	score := max(cpu/80.0, mem/85.0)
	if maxSessions > 0 {
		if s := float64(running) / float64(maxSessions); s > score {
			score = s
		}
	}
	return Candidate{
		Host: Host{
			ID:       id,
			ServerID: serverID,
			Name:     name,
			Online:   true,
			Cloud:    cloud,
			Overflow: overflow,
		},
		Load: protocol.HostLoad{
			Accepting:     true,
			Cores:         cores,
			CPUPercent:    &cpu,
			MemoryPercent: &mem,
			Slots:         &slotsVal,
			Running:       running,
			Score:         score,
			Caps: protocol.PlacementConfig{
				MaxCPUPercent:    80,
				MaxMemoryPercent: 85,
				MaxSessions:      maxSessions,
				Labels:           lbls,
			},
		},
	}
}

func TestDecidePlacementRoutesPureCodeToCloudAndPinsConstraints(t *testing.T) {
	const secretKey = "sk-everyapi-placement-secret-never-leak"

	var lastReq jevRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer "+secretKey {
			t.Errorf("Authorization = %q, want Bearer secret", got)
		}
		if err := json.NewDecoder(r.Body).Decode(&lastReq); err != nil {
			t.Errorf("decode request: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var state PlacementInput
		if err := json.Unmarshal([]byte(lastReq.State), &state); err != nil {
			t.Errorf("decode state JSON: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		task := strings.ToLower(state.Task)
		constraint, host, tier := "none", "cloud-aws-1", "standard"
		switch {
		case strings.Contains(task, "bitwarden") || strings.Contains(task, "bw "):
			constraint, host = "bw_credentials", "mac-studio"
		case strings.Contains(task, "desktop/report"):
			constraint, host = "local_files", "mac-studio"
		case strings.Contains(task, "windows"):
			constraint, host, tier = "windows", "pc-win11", "heavy"
		case strings.Contains(task, "ios simulator"):
			constraint, host, tier = "ios_simulator", "mac-studio", "heavy"
		case strings.Contains(task, "gitea"):
			constraint, host = "gitea_intranet", "mac-studio"
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model": "jev-1.14.0",
			"answers": map[string]any{
				"constraint": map[string]any{
					"type":       "choice",
					"choice":     constraint,
					"confidence": 0.99,
				},
				"host": map[string]any{
					"type":       "choice",
					"choice":     host,
					"confidence": 0.97,
					"probabilities": map[string]float64{
						host: 0.98,
					},
				},
				"tier": map[string]any{
					"type":       "choice",
					"choice":     tier,
					"confidence": 0.92,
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

	candidates := []Candidate{
		testCandidate("", "srv-mac", "mac-studio", "darwin", "arm64", false, false, 16, 24, 48, 6, 2, 8, nil),
		testCandidate("h-win", "srv-win", "pc-win11", "windows", "amd64", false, false, 12, 18, 41, 5, 1, 6, nil),
		testCandidate("cloud-1", "srv-cloud-1", "cloud-aws-1", "linux", "amd64", true, false, 8, 9, 22, 7, 0, 8, nil),
	}

	cases := []struct {
		name            string
		prompt          string
		wantHost        string
		wantConstraint  TaskConstraint
		wantAllowsCloud bool
		wantExcludedIDs []string
	}{
		{
			name:            "pure code routes to cloud node",
			prompt:          "Refactor the pagination helper and add Go unit tests secret-token-1",
			wantHost:        "cloud-aws-1",
			wantConstraint:  TaskConstraintNone,
			wantAllowsCloud: true,
		},
		{
			name:            "bw credentials pinned to mac-studio off cloud",
			prompt:          "Use bw CLI to fetch staging API key from Bitwarden and rotate secret",
			wantHost:        "mac-studio",
			wantConstraint:  TaskConstraintBWCredentials,
			wantAllowsCloud: false,
			wantExcludedIDs: []string{"cloud-1"},
		},
		{
			name:            "local files pinned to asking local host off cloud",
			prompt:          "Read ~/Desktop/report.pdf on this computer and summarize it",
			wantHost:        "mac-studio",
			wantConstraint:  TaskConstraintLocalFiles,
			wantAllowsCloud: false,
			wantExcludedIDs: []string{"cloud-1", "h-win"},
		},
		{
			name:            "windows task pinned to pc-win11 off cloud",
			prompt:          "Build the Windows desktop MSI installer and run PowerShell smoke tests",
			wantHost:        "pc-win11",
			wantConstraint:  TaskConstraintWindows,
			wantAllowsCloud: false,
			wantExcludedIDs: []string{"cloud-1", ""},
		},
		{
			name:            "ios simulator pinned to mac-studio off cloud",
			prompt:          "Run the iOS simulator UI test suite in Xcode",
			wantHost:        "mac-studio",
			wantConstraint:  TaskConstraintIOSSimulator,
			wantAllowsCloud: false,
			wantExcludedIDs: []string{"cloud-1", "h-win"},
		},
		{
			name:            "gitea intranet pinned off cloud",
			prompt:          "Sync internal branches from the private Gitea intranet server",
			wantHost:        "mac-studio",
			wantConstraint:  TaskConstraintGiteaIntranet,
			wantAllowsCloud: false,
			wantExcludedIDs: []string{"cloud-1"},
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			res := tc.DecidePlacement(context.Background(), PlacementDecisionInput{
				Prompt:          c.prompt,
				ControlServerID: "srv-mac",
				AskingServerID:  "srv-mac",
				Candidates:      candidates,
			})
			if lastReq.Model != "jev-latest" {
				t.Fatalf("request model = %q, want jev-latest", lastReq.Model)
			}
			// Verify live CPU, memory, and free slots are included in both state and host criteria.
			var sentState PlacementInput
			if err := json.Unmarshal([]byte(lastReq.State), &sentState); err != nil {
				t.Fatalf("unmarshal state: %v", err)
			}
			if len(sentState.Hosts) != 3 {
				t.Fatalf("sent hosts = %d, want 3", len(sentState.Hosts))
			}
			for _, h := range sentState.Hosts {
				if h.CPUPercent == nil || h.MemoryPercent == nil || h.FreeSlots <= 0 {
					t.Errorf("host %s missing live metrics: %+v", h.Name, h)
				}
			}
			hostCrit := lastReq.Questions["host"].Criteria["cloud-aws-1"]
			if !strings.Contains(hostCrit, "CPU 9%/80%") || !strings.Contains(hostCrit, "mem 22%/85%") || !strings.Contains(hostCrit, "7 free slots") {
				t.Errorf("cloud host criterion missing real-time metrics: %q", hostCrit)
			}

			if res.Source != "jev" {
				t.Fatalf("Source = %q (fallback=%q detail=%q), want jev", res.Source, res.Fallback, res.FallbackDetail)
			}
			if res.Constraint != c.wantConstraint || !res.ConstraintAccepted {
				t.Fatalf("Constraint = %q (accepted=%v), want %q", res.Constraint, res.ConstraintAccepted, c.wantConstraint)
			}
			if res.AllowsCloudGrow() != c.wantAllowsCloud {
				t.Errorf("AllowsCloudGrow() = %v, want %v", res.AllowsCloudGrow(), c.wantAllowsCloud)
			}
			if len(res.Ordered) == 0 || res.Ordered[0].Name != c.wantHost || res.ChosenHost != c.wantHost {
				t.Fatalf("chosen = %q ordered[0] = %+v, want %q", res.ChosenHost, res.Ordered, c.wantHost)
			}
			for _, exID := range c.wantExcludedIDs {
				if _, ok := res.Excluded[exID]; !ok {
					t.Errorf("expected host ID %q to be excluded, got excluded=%v", exID, res.Excluded)
				}
			}
			reason := res.PlainReason()
			if !strings.Contains(reason, "placement by jev") || !strings.Contains(reason, c.wantHost) || !strings.Contains(reason, string(c.wantConstraint)) {
				t.Errorf("PlainReason = %q", reason)
			}
			if strings.Contains(reason, secretKey) || strings.Contains(reason, "secret-token-1") {
				t.Errorf("PlainReason leaked secret/prompt: %q", reason)
			}
		})
	}

	stats := tc.PlacementStats()
	if stats.Total != int64(len(cases)) || stats.JevAccepted != int64(len(cases)) || stats.RulesFallbacks != 0 {
		t.Fatalf("unexpected PlacementStats: %+v", stats)
	}
	if stats.ByConstraint["bw_credentials"] != 1 || stats.ByConstraint["windows"] != 1 || stats.ByConstraint["none"] != 1 {
		t.Fatalf("unexpected ByConstraint: %+v", stats.ByConstraint)
	}
}

func TestDecidePlacementHardGuardrailBlocksCloudEvenIfJevHostDrifts(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model": "jev-1.14.0",
			"answers": map[string]any{
				"constraint": map[string]any{
					"type":       "choice",
					"choice":     "bw_credentials",
					"confidence": 0.99,
				},
				// Simulate Jev's host head putting probability mass on cloud even though constraint says bw_credentials.
				"host": map[string]any{
					"type":       "choice",
					"choice":     "cloud-aws-1",
					"confidence": 0.60,
					"probabilities": map[string]float64{
						"cloud-aws-1": 0.60,
						"mac-studio":  0.38,
						"pc-win11":    0.02,
					},
				},
				"tier": map[string]any{
					"type":       "choice",
					"choice":     "standard",
					"confidence": 0.88,
				},
			},
		})
	}))
	defer server.Close()

	tc := NewTierClassifier(TierClassifierOptions{
		Client: JevClient{
			Endpoint:    server.URL,
			TokenSource: func() (string, error) { return "sk-test", nil },
		},
	})
	candidates := []Candidate{
		testCandidate("", "srv-mac", "mac-studio", "darwin", "arm64", false, false, 16, 20, 40, 6, 1, 8, nil),
		testCandidate("h-win", "srv-win", "pc-win11", "windows", "amd64", false, false, 12, 15, 35, 5, 1, 6, nil),
		testCandidate("cloud-1", "srv-cloud-1", "cloud-aws-1", "linux", "amd64", true, false, 8, 5, 10, 8, 0, 8, nil),
	}

	res := tc.DecidePlacement(context.Background(), PlacementDecisionInput{
		Prompt:          "Read credentials via bw and deploy",
		ControlServerID: "srv-mac",
		AskingServerID:  "srv-mac",
		Candidates:      candidates,
	})
	if res.Source != "jev" || res.ChosenHost != "mac-studio" || len(res.Ordered) != 2 {
		t.Fatalf("expected guardrail to exclude cloud and pick mac-studio, got %+v", res)
	}
	for _, c := range res.Ordered {
		if c.Cloud {
			t.Fatalf("cloud candidate %q leaked into Ordered: %+v", c.Name, res.Ordered)
		}
	}
	if res.AllowsCloudGrow() {
		t.Fatalf("AllowsCloudGrow() must be false for bw_credentials")
	}
}

func TestDecidePlacementRespectsOverflowOnlyCloudPool(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"answers": map[string]any{
				"constraint": map[string]any{"type": "choice", "choice": "none", "confidence": 0.99},
				"host":       map[string]any{"type": "choice", "choice": "cloud-overflow", "confidence": 0.95},
				"tier":       map[string]any{"type": "choice", "choice": "standard", "confidence": 0.90},
			},
		})
	}))
	defer server.Close()

	tc := NewTierClassifier(TierClassifierOptions{
		Client: JevClient{
			Endpoint:    server.URL,
			TokenSource: func() (string, error) { return "sk-test", nil },
		},
	})
	candidates := []Candidate{
		testCandidate("", "srv-mac", "mac-studio", "darwin", "arm64", false, false, 16, 20, 40, 6, 1, 8, nil),
		testCandidate("cloud-ov", "srv-ov", "cloud-overflow", "linux", "amd64", true, true, 8, 5, 10, 8, 0, 8, nil),
	}

	res := tc.DecidePlacement(context.Background(), PlacementDecisionInput{
		Prompt:          "Add unit tests for parser",
		ControlServerID: "srv-mac",
		Candidates:      candidates,
	})
	if len(res.Ordered) != 2 || res.Ordered[0].Name != "mac-studio" {
		t.Fatalf("overflow_only cloud node must stay after non-overflow host: %+v", res.Ordered)
	}
}

// What a task needs of a computer does not change while it waits: a failure or another answer at a later look must not send it to a cloud node.
func TestDecidePlacementKeepsAKnownConstraint(t *testing.T) {
	mac := testCandidate("", "srv-mac", "mac-studio", "darwin", "arm64", false, false, 16, 55, 60, 3, 2, 8, nil)
	node := testCandidate("cloud-1", "srv-cloud-1", "cloud-aws-1", "linux", "amd64", true, false, 8, 10, 20, 7, 0, 8, nil)
	win := testCandidate("win-1", "srv-win-1", "pc-win11", "windows", "amd64", false, false, 16, 30, 40, 4, 0, 8, nil)
	win2 := testCandidate("win-2", "srv-win-2", "pc-win12", "windows", "amd64", false, false, 16, 20, 30, 4, 0, 8, nil)
	calls, fail := 0, true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		if fail {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte(`{"model":"jev-1.14.0","answers":{"constraint":{"type":"choice","choice":"none","confidence":0.99},"host":{"type":"choice","choice":"pc-win11","confidence":0.97}}}`))
	}))
	defer srv.Close()
	tc := NewTierClassifier(TierClassifierOptions{Client: JevClient{Endpoint: srv.URL, TokenSource: func() (string, error) { return "sk-test", nil }}})
	for name, c := range map[string]struct {
		hosts []Candidate
		works bool
		want  string
		calls int
	}{
		"no host fits":              {[]Candidate{mac, node}, false, "", 0},
		"one host fits":             {[]Candidate{mac, node, win}, false, "pc-win11", 0},
		"two fit and Jev fails":     {[]Candidate{mac, node, win, win2}, false, "pc-win11 pc-win12", 1},
		"two fit and Jev sees none": {[]Candidate{mac, node, win, win2}, true, "pc-win11 pc-win12", 1},
	} {
		calls, fail = 0, !c.works
		res := tc.DecidePlacement(t.Context(), PlacementDecisionInput{Prompt: "Build the installer", Candidates: c.hosts, Known: TaskConstraintWindows, KnownConfidence: 0.99})
		names := make([]string, len(res.Ordered))
		for i, h := range res.Ordered {
			names[i] = h.Name
		}
		if got := strings.Join(names, " "); got != c.want || calls != c.calls {
			t.Errorf("%s: hosts %q after %d calls, want %q after %d", name, got, calls, c.want, c.calls)
		}
		if res.AllowsCloudGrow() || !res.ConstraintAccepted || res.Constraint != TaskConstraintWindows || res.Excluded["cloud-1"] == "" {
			t.Errorf("%s: the constraint is gone: %+v", name, res)
		}
	}
}

func TestDecidePlacementFallbacksRecordExactReasonAndStats(t *testing.T) {
	candidates := []Candidate{
		testCandidate("", "srv-mac", "mac-studio", "darwin", "arm64", false, false, 16, 55, 60, 3, 2, 8, nil),
		testCandidate("cloud-1", "srv-cloud-1", "cloud-aws-1", "linux", "amd64", true, false, 8, 10, 20, 7, 0, 8, nil),
	}

	t.Run("no_credential", func(t *testing.T) {
		tc := NewTierClassifier(TierClassifierOptions{
			Client: JevClient{TokenSource: func() (string, error) { return "", errMissingCredential{} }},
		})
		res := tc.DecidePlacement(context.Background(), PlacementDecisionInput{Prompt: "Refactor API", Candidates: candidates})
		if res.Source != "rules" || res.Fallback != JevFallbackNoCredential || res.FallbackDetail == "" {
			t.Fatalf("got %+v", res)
		}
		if !strings.Contains(res.PlainReason(), "placement by rules (fallback no_credential:") {
			t.Errorf("PlainReason = %q", res.PlainReason())
		}
		if st := tc.PlacementStats(); st.RulesFallbacks != 1 || st.FallbacksByReason[JevFallbackNoCredential] != 1 {
			t.Errorf("stats = %+v", st)
		}
	})

	t.Run("timeout", func(t *testing.T) {
		block := make(chan struct{})
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-block:
			case <-r.Context().Done():
			}
		}))
		defer func() {
			close(block)
			srv.Close()
		}()
		tc := NewTierClassifier(TierClassifierOptions{
			Timeout: 50 * time.Millisecond,
			Client:  JevClient{Endpoint: srv.URL, TokenSource: func() (string, error) { return "sk-test", nil }},
		})
		res := tc.DecidePlacement(context.Background(), PlacementDecisionInput{Prompt: "Refactor API", Candidates: candidates})
		if res.Source != "rules" || res.Fallback != JevFallbackTimeout {
			t.Fatalf("got %+v", res)
		}
		if !strings.Contains(res.PlainReason(), "fallback timeout") {
			t.Errorf("PlainReason = %q", res.PlainReason())
		}
	})

	t.Run("http_status", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusBadGateway)
		}))
		defer srv.Close()
		tc := NewTierClassifier(TierClassifierOptions{
			Client: JevClient{Endpoint: srv.URL, TokenSource: func() (string, error) { return "sk-test", nil }},
		})
		res := tc.DecidePlacement(context.Background(), PlacementDecisionInput{Prompt: "Refactor API", Candidates: candidates})
		if res.Source != "rules" || res.Fallback != JevFallbackHTTPStatus || !strings.Contains(res.FallbackDetail, "502") {
			t.Fatalf("got %+v", res)
		}
	})

	t.Run("low_confidence_host", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"answers": map[string]any{
					"constraint": map[string]any{"type": "choice", "choice": "none", "confidence": 0.96},
					"host":       map[string]any{"type": "choice", "choice": "cloud-aws-1", "confidence": 0.58},
					"tier":       map[string]any{"type": "choice", "choice": "standard", "confidence": 0.91},
				},
			})
		}))
		defer srv.Close()
		tc := NewTierClassifier(TierClassifierOptions{
			Client: JevClient{Endpoint: srv.URL, TokenSource: func() (string, error) { return "sk-test", nil }},
		})
		res := tc.DecidePlacement(context.Background(), PlacementDecisionInput{Prompt: "Refactor API", Candidates: candidates})
		if res.Source != "rules" || res.Fallback != JevFallbackLowConfidence || res.HostConfidence != 0.58 {
			t.Fatalf("got %+v", res)
		}
		if !strings.Contains(res.PlainReason(), "fallback low_confidence") {
			t.Errorf("PlainReason = %q", res.PlainReason())
		}
	})

	t.Run("invalid_host", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"answers": map[string]any{
					"constraint": map[string]any{"type": "choice", "choice": "none", "confidence": 0.98},
					"host":       map[string]any{"type": "choice", "choice": "ghost-node", "confidence": 0.99},
				},
			})
		}))
		defer srv.Close()
		tc := NewTierClassifier(TierClassifierOptions{
			Client: JevClient{Endpoint: srv.URL, TokenSource: func() (string, error) { return "sk-test", nil }},
		})
		res := tc.DecidePlacement(context.Background(), PlacementDecisionInput{Prompt: "Refactor API", Candidates: candidates})
		if res.Source != "rules" || res.Fallback != JevFallbackInvalidHost {
			t.Fatalf("got %+v", res)
		}
	})

	t.Run("invalid_constraint", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"answers": map[string]any{
					"constraint": map[string]any{"type": "choice", "choice": "mars_rover", "confidence": 0.99},
					"host":       map[string]any{"type": "choice", "choice": "cloud-aws-1", "confidence": 0.50},
				},
			})
		}))
		defer srv.Close()
		tc := NewTierClassifier(TierClassifierOptions{
			Client: JevClient{Endpoint: srv.URL, TokenSource: func() (string, error) { return "sk-test", nil }},
		})
		res := tc.DecidePlacement(context.Background(), PlacementDecisionInput{Prompt: "Refactor API", Candidates: candidates})
		if res.Source != "rules" || res.Fallback != JevFallbackLowConfidence {
			t.Fatalf("got %+v", res)
		}
	})
}
