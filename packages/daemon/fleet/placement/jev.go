package placement

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	// JevOpenRouterSecretName is the exact internal Kaji secret provisioned by
	// Muse. Its value is never returned in an error, result, or log message.
	JevOpenRouterSecretName = "OpenClaw openrouter API Key"
	jevOpenRouterURL        = "https://openrouter.ai/api/v1/chat/completions"
	jevResponseLimit        = 64 << 10
)

// InternalSecretSource is the daemon-only read path for encrypted internal
// secrets. It intentionally has no list or plaintext-reporting operation.
type InternalSecretSource interface {
	GetInternal(name string) (value string, present bool, err error)
}

// JevClient asks OpenRouter for an advisory task tier. It is never on the
// capacity or budget decision path: callers must provide and retain a rule
// fallback when Decide returns an error.
type JevClient struct {
	Secrets  InternalSecretSource
	HTTP     *http.Client
	Endpoint string
	Model    string
}

// JevResult is safe to pass to placement telemetry. It contains no prompt or
// credential and says whether the result came from Jev or the rule fallback.
type JevResult struct {
	Decision JevDecision
	Source   string // "jev" or "rules"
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
// error and must use fallback; no error includes the secret or response body.
func (c JevClient) Decide(ctx context.Context, task string, fallback TaskTier) (JevResult, error) {
	start := time.Now()
	result := JevResult{Decision: JevDecision{Tier: fallback}, Source: "rules"}
	if c.Secrets == nil {
		return result, errors.New("jev: no secret source")
	}
	key, ok, err := c.Secrets.GetInternal(JevOpenRouterSecretName)
	if err != nil {
		return result, errors.New("jev: could not read OpenRouter credential")
	}
	if !ok || strings.TrimSpace(key) == "" {
		return result, errors.New("jev: OpenRouter credential is not provisioned")
	}
	if strings.TrimSpace(c.Model) == "" {
		return result, errors.New("jev: no model configured")
	}

	ctx, cancel := context.WithTimeout(ctx, JevDecisionTimeout)
	defer cancel()
	body, err := json.Marshal(jevRequest{
		Model: c.Model,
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
		return result, fmt.Errorf("jev: request failed after %s", time.Since(start).Round(time.Millisecond))
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return result, fmt.Errorf("jev: OpenRouter returned status %d", resp.StatusCode)
	}
	limited := io.LimitReader(resp.Body, jevResponseLimit)
	var response jevResponse
	if err := json.NewDecoder(limited).Decode(&response); err != nil || len(response.Choices) == 0 {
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
		return jevOpenRouterURL
	}
	return endpoint
}
