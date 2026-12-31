package placement

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestJevClientUsesEveryAPISystemOneAndTypedDecision(t *testing.T) {
	const key = "sk-everyapi-test-never-report-this"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer "+key {
			t.Fatalf("authorization header = %q", got)
		}
		var req struct {
			Model     string                 `json:"model"`
			State     string                 `json:"state"`
			Questions map[string]jevQuestion `json:"questions"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Model != jevDefaultModel || req.State == "" || req.Questions["tier"].Type != "choice" || len(req.Questions["tier"].Criteria) != 3 {
			t.Fatalf("request did not use EveryAPI System One schema: %+v, %v", req, err)
		}
		for _, tier := range []TaskTier{TaskTierLight, TaskTierStandard, TaskTierHeavy} {
			if req.Questions["tier"].Criteria[string(tier)] == "" {
				t.Errorf("Jev is not told what %s means", tier)
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"model":"jev-1.14.0","answers":{"tier":{"type":"choice","choice":"heavy","probabilities":{"light":0.01,"standard":0.08,"heavy":0.91},"confidence":0.91}},"usage":{"input_tokens":42,"output_tokens":0}}`))
	}))
	defer server.Close()

	res, err := (JevClient{TokenSource: func() (string, error) { return key, nil }, Endpoint: server.URL}).Decide(context.Background(), "compile and test a large repository", TaskTierStandard)
	if err != nil || res.Source != "jev" || res.Decision.Tier != TaskTierHeavy {
		t.Fatalf("result = %+v, err = %v", res, err)
	}
	if strings.Contains(errString(err), key) {
		t.Fatal("credential appeared in the error")
	}
}

func TestJevClientFallsBackWithoutEveryAPICredential(t *testing.T) {
	res, err := (JevClient{TokenSource: func() (string, error) { return "", errMissingCredential{} }}).Decide(context.Background(), "task", TaskTierLight)
	if err == nil || res.Source != "rules" || res.Decision.Tier != TaskTierLight {
		t.Fatalf("result = %+v, err = %v", res, err)
	}
}

func TestJevAcceptanceComparesPreviewWithLatest(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Model string `json:"model"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatal(err)
		}
		confidence := 0.68
		if req.Model == "jev-latest" {
			confidence = 0.98
		}
		_, _ = w.Write([]byte(`{"answers":{"tier":{"type":"choice","choice":"standard","confidence":` +
			fmt.Sprintf("%.2f", confidence) + `}}}`))
	}))
	defer server.Close()
	token := func() (string, error) { return "test-token", nil }
	preview, previewErr := (JevClient{Endpoint: server.URL, Model: "jev-preview", Timeout: 2 * time.Second, TokenSource: token}).Decide(context.Background(), "task", TaskTierLight)
	latest, latestErr := (JevClient{Endpoint: server.URL, Model: "jev-latest", Timeout: 2 * time.Second, TokenSource: token}).Decide(context.Background(), "task", TaskTierLight)
	if previewErr == nil || preview.Source != "rules" || preview.Decision.Tier != TaskTierLight {
		t.Fatalf("preview should fall back on confidence: %+v, %v", preview, previewErr)
	}
	if latestErr != nil || latest.Source != "jev" || latest.Decision.Tier != TaskTierStandard || latest.Decision.Confidence != 0.98 {
		t.Fatalf("latest should be accepted: %+v, %v", latest, latestErr)
	}
}

type errMissingCredential struct{}

func (errMissingCredential) Error() string { return "missing credential" }

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
