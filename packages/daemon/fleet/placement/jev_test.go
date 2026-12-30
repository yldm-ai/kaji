package placement

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type jevSecrets map[string]string

func (s jevSecrets) GetInternal(name string) (string, bool, error) {
	v, ok := s[name]
	return v, ok, nil
}

func TestJevClientUsesNamedSecretAndNeverReturnsIt(t *testing.T) {
	const key = "sk-or-test-never-report-this"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer "+key {
			t.Fatalf("authorization header = %q", got)
		}
		var req struct {
			ResponseFormat jevFormat   `json:"response_format"`
			Provider       jevProvider `json:"provider"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.ResponseFormat.JSONSchema.Strict != true || !req.Provider.RequireParameters {
			t.Fatalf("request did not require strict parameters: %+v, %v", req, err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"tier\":\"heavy\",\"confidence\":0.91}"}}]}`))
	}))
	defer server.Close()

	res, err := (JevClient{Secrets: jevSecrets{JevOpenRouterSecretName: key}, Endpoint: server.URL, Model: "test/model"}).Decide(context.Background(), "compile and test a large repository", TaskTierStandard)
	if err != nil || res.Source != "jev" || res.Decision.Tier != TaskTierHeavy {
		t.Fatalf("result = %+v, err = %v", res, err)
	}
	if strings.Contains(errString(err), key) {
		t.Fatal("credential appeared in the error")
	}
}

func TestJevClientFallsBackWithoutSecretOrOnInvalidDecision(t *testing.T) {
	for name, secrets := range map[string]jevSecrets{"missing": {}, "wrong name": {"OpenClaw OpenRouter API Key": "sk-wrong-name"}} {
		t.Run(name, func(t *testing.T) {
			res, err := (JevClient{Secrets: secrets, Model: "test/model"}).Decide(context.Background(), "task", TaskTierLight)
			if err == nil || res.Source != "rules" || res.Decision.Tier != TaskTierLight {
				t.Fatalf("result = %+v, err = %v", res, err)
			}
		})
	}
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
