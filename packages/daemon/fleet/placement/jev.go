package placement

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	jevEveryAPIURL   = "https://api.everyapi.ai/v1/chat/completions"
	jevDefaultModel  = "jev-latest"
	jevResponseLimit = 64 << 10
)

// JevClient asks EveryAPI Jev for an advisory task tier. It is never on the
// capacity or budget decision path: callers must provide and retain a rule
// fallback when Decide returns an error.
type JevClient struct {
	HTTP        *http.Client
	Endpoint    string
	Model       string
	TokenSource func() (string, error)
}

// JevResult is safe to pass to placement telemetry. It contains no prompt or
// credential and says whether the result came from Jev or the rule fallback.
type JevResult struct {
	Decision JevDecision
	Source   string // "jev" or "rules"
}

type jevCredentials struct {
	RelayKey string `json:"relay_key"`
}

type jevRequest struct {
	Model          string       `json:"model"`
	Messages       []jevMessage `json:"messages"`
	Temperature    float64      `json:"temperature"`
	MaxTokens      int          `json:"max_tokens"`
	ResponseFormat jevFormat    `json:"response_format"`
	Provider       jevProvider  `json:"provider"`
}

type jevMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type jevFormat struct {
	Type       string        `json:"type"`
	JSONSchema jevJSONSchema `json:"json_schema"`
}

type jevJSONSchema struct {
	Name   string         `json:"name"`
	Strict bool           `json:"strict"`
	Schema map[string]any `json:"schema"`
}

type jevProvider struct {
	RequireParameters bool `json:"require_parameters"`
}

type jevResponse struct {
	Choices []struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	} `json:"choices"`
}

// Decide asks Jev within the hard deadline. On any failure the caller gets an
// error and must use fallback; no error includes the credential or response.
func (c JevClient) Decide(ctx context.Context, task string, fallback TaskTier) (JevResult, error) {
	start := time.Now()
	result := JevResult{Decision: JevDecision{Tier: fallback}, Source: "rules"}
	tokenSource := c.TokenSource
	if tokenSource == nil {
		tokenSource = everyAPIRelayKey
	}
	key, err := tokenSource()
	if err != nil || strings.TrimSpace(key) == "" {
		return result, errors.New("jev: EveryAPI credential is unavailable")
	}
	model := strings.TrimSpace(c.Model)
	if model == "" {
		model = jevDefaultModel
	}

	ctx, cancel := context.WithTimeout(ctx, JevDecisionTimeout)
	defer cancel()
	body, err := json.Marshal(jevRequest{
		Model: model,
		Messages: []jevMessage{
			{Role: "system", Content: "Classify the task as light, standard, or heavy. Return only the requested JSON. Do not decide placement, budgets, caps, or providers."},
			{Role: "user", Content: task},
		},
		Temperature: 0,
		MaxTokens:   32,
		ResponseFormat: jevFormat{Type: "json_schema", JSONSchema: jevJSONSchema{
			Name: "jev_task_tier", Strict: true,
			Schema: map[string]any{
				"type":                 "object",
				"additionalProperties": false,
				"properties": map[string]any{
					"tier":       map[string]any{"type": "string", "enum": []string{"light", "standard", "heavy"}},
					"confidence": map[string]any{"type": "number", "minimum": 0, "maximum": 1},
				},
				"required": []string{"tier", "confidence"},
			},
		}},
		Provider: jevProvider{RequireParameters: true},
	})
	if err != nil {
		return result, errors.New("jev: could not encode request")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpointOrDefault(c.Endpoint), bytes.NewReader(body))
	if err != nil {
		return result, errors.New("jev: could not create request")
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	client := c.HTTP
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return result, fmt.Errorf("jev: EveryAPI request failed after %s", time.Since(start).Round(time.Millisecond))
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return result, fmt.Errorf("jev: EveryAPI returned status %d", resp.StatusCode)
	}
	var response jevResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, jevResponseLimit)).Decode(&response); err != nil || len(response.Choices) == 0 {
		return result, errors.New("jev: invalid decision response")
	}
	var decision struct {
		Tier       TaskTier `json:"tier"`
		Confidence float64  `json:"confidence"`
	}
	if err := json.Unmarshal([]byte(response.Choices[0].Message.Content), &decision); err != nil {
		return result, errors.New("jev: decision was not valid JSON")
	}
	d := JevDecision{Tier: decision.Tier, Confidence: decision.Confidence, Latency: time.Since(start)}
	if !AcceptJevDecision(d) {
		return result, errors.New("jev: decision was low-confidence, invalid, or too slow")
	}
	return JevResult{Decision: d, Source: "jev"}, nil
}

func endpointOrDefault(endpoint string) string {
	if strings.TrimSpace(endpoint) == "" {
		return jevEveryAPIURL
	}
	return endpoint
}

// everyAPIRelayKey reads only the relay key from the CLI's local credential
// file. It never logs or returns the key as an error.
func everyAPIRelayKey() (string, error) {
	path := os.Getenv("EVERYAPI_CREDENTIALS")
	if path == "" {
		configDir, err := os.UserConfigDir()
		if err != nil {
			return "", err
		}
		path = filepath.Join(configDir, "everyapi", "credentials.json")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	var credentials jevCredentials
	if err := json.Unmarshal(data, &credentials); err != nil {
		return "", err
	}
	if strings.TrimSpace(credentials.RelayKey) == "" {
		return "", errors.New("relay key missing")
	}
	return credentials.RelayKey, nil
}
