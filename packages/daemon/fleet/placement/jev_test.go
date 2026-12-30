package placement

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestJevClientUsesEveryAPIAndStrictDecisionSchema(t *testing.T) {
	const key = "sk-everyapi-test-never-report-this"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer "+key {
			t.Fatalf("authorization header = %q", got)
		}
		var req struct {
			Model          string      `json:"model"`
			ResponseFormat jevFormat   `json:"response_format"`
			Provider       jevProvider `json:"provider"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Model != jevDefaultModel || !req.ResponseFormat.JSONSchema.Strict || !req.Provider.RequireParameters {
			t.Fatalf("request did not use strict EveryAPI schema: %+v, %v", req, err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"tier\":\"heavy\",\"confidence\":0.91}"}}]}`))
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

type errMissingCredential struct{}

func (errMissingCredential) Error() string { return "missing credential" }

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
