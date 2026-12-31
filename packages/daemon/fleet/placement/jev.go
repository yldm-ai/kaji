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
	jevEveryAPIURL   = "https://api.everyapi.ai/v1/systemone"
	jevDefaultModel  = "jev-latest"
	jevResponseLimit = 64 << 10
	jevInstructions  = "Classify the task into one compute tier: light (tiny text/copy/wording edits, short questions, or single-file tweaks without builds or test runs), standard (typical coding tasks, bug fixes, feature work, refactoring, or normal unit tests), or heavy (full monorepo builds, cross-compilation, large or end-to-end test suites, benchmarks/load tests, emulators, or container/installer builds). Do not decide host, placement, budgets, caps, providers, or spending."
)

// jevCriteria tells Jev what each tier means by what the work does to the computer. Without them it took long or important work, such as reviewing or trying out many pull requests, for heavy.
var jevCriteria = map[string]string{
	string(TaskTierLight):    "Needs almost no CPU or memory: reading, answering a question, planning, reviewing or triaging, or editing text, configuration or a few lines without building or running tests.",
	string(TaskTierStandard): "Ordinary development: writing or fixing code, and building and testing the parts that changed. Also anything whose size the task does not tell.",
	string(TaskTierHeavy):    "Keeps many cores or much memory busy for long: building several apps or platforms, whole test suites, emulators or simulators, container images, benchmarks, rendering or compiling large projects.",
}

// Safe, closed-set fallback categories recorded when Jev does not provide an accepted tier.
const (
	JevFallbackNoCredential    = "no_credential"
	JevFallbackTimeout         = "timeout"
	JevFallbackCanceled        = "canceled"
	JevFallbackHTTPStatus      = "http_status"
	JevFallbackRequestError    = "request_error"
	JevFallbackInvalidResponse = "invalid_response"
	JevFallbackLowConfidence   = "low_confidence"
	JevFallbackInvalidTier     = "invalid_tier"
)

// JevClient asks EveryAPI Jev for an advisory task tier. It is never on the
// capacity or budget decision path: callers must provide and retain a rule
// fallback when Decide returns an error.
type JevClient struct {
	HTTP        *http.Client
	Endpoint    string
	Model       string
	Timeout     time.Duration
	TokenSource func() (string, error)
}

// JevResult is safe to pass to placement telemetry. It contains no prompt or
// credential and says whether the result came from Jev or the rule fallback.
type JevResult struct {
	Decision       JevDecision
	Source         string // "jev" or "rules"
	FallbackReason string // empty when Source == "jev"
}

type jevCredentials struct {
	RelayKey string `json:"relay_key"`
}

type jevRequest struct {
	Model     string                 `json:"model"`
	State     string                 `json:"state"`
	Questions map[string]jevQuestion `json:"questions"`
}

type jevQuestion struct {
	Type         string            `json:"type"`
	Instructions string            `json:"instructions"`
	Criteria     map[string]string `json:"criteria"`
}

type jevResponse struct {
	Answers map[string]json.RawMessage `json:"answers"`
}

type jevChoiceAnswer struct {
	Type          string             `json:"type"`
	Choice        string             `json:"choice"`
	Probabilities map[string]float64 `json:"probabilities"`
	Confidence    float64            `json:"confidence"`
}

// Decide asks Jev within the hard deadline. On any failure the caller gets an
// error and must use fallback; no error includes the credential or response.
func (c JevClient) Decide(ctx context.Context, task string, fallback TaskTier) (JevResult, error) {
	start := time.Now()
	fail := func(reason string, confidence float64, err error) (JevResult, error) {
		return JevResult{
			Decision:       JevDecision{Tier: fallback, Confidence: confidence, Latency: time.Since(start)},
			Source:         "rules",
			FallbackReason: reason,
		}, err
	}
	tokenSource := c.TokenSource
	if tokenSource == nil {
		tokenSource = everyAPIRelayKey
	}
	key, err := tokenSource()
	if err != nil || strings.TrimSpace(key) == "" {
		return fail(JevFallbackNoCredential, 0, errors.New("jev: EveryAPI credential is unavailable"))
	}
	model := c.effectiveModel()

	timeout := c.effectiveTimeout()
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	body, err := json.Marshal(jevRequest{
		Model: model,
		State: task,
		Questions: map[string]jevQuestion{
			"tier": {
				Type:         "choice",
				Instructions: jevInstructions,
				Criteria:     jevCriteria,
			},
		},
	})
	if err != nil {
		return fail(JevFallbackRequestError, 0, errors.New("jev: could not encode request"))
	}
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, endpointOrDefault(c.Endpoint), bytes.NewReader(body))
	if err != nil {
		return fail(JevFallbackRequestError, 0, errors.New("jev: could not create request"))
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	client := c.HTTP
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		reason := JevFallbackRequestError
		switch {
		case errors.Is(err, context.DeadlineExceeded) || errors.Is(reqCtx.Err(), context.DeadlineExceeded):
			reason = JevFallbackTimeout
		case errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled):
			reason = JevFallbackCanceled
		}
		return fail(reason, 0, fmt.Errorf("jev: EveryAPI request failed after %s", time.Since(start).Round(time.Millisecond)))
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fail(JevFallbackHTTPStatus, 0, fmt.Errorf("jev: EveryAPI returned status %d", resp.StatusCode))
	}
	var response jevResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, jevResponseLimit)).Decode(&response); err != nil {
		return fail(JevFallbackInvalidResponse, 0, errors.New("jev: invalid decision response"))
	}
	raw, ok := response.Answers["tier"]
	if !ok {
		return fail(JevFallbackInvalidResponse, 0, errors.New("jev: decision response omitted tier"))
	}
	var answer jevChoiceAnswer
	if err := json.Unmarshal(raw, &answer); err != nil || answer.Type != "choice" {
		return fail(JevFallbackInvalidResponse, 0, errors.New("jev: decision answer was not a choice"))
	}
	d := JevDecision{Tier: TaskTier(answer.Choice), Confidence: answer.Confidence, Latency: time.Since(start)}
	if !AcceptJevDecision(d) {
		reason := classifyRejection(d)
		conf := 0.0
		if d.Confidence >= 0 && d.Confidence <= 1 {
			conf = d.Confidence
		}
		return fail(reason, conf, errors.New("jev: decision was low-confidence, invalid, or too slow"))
	}
	return JevResult{Decision: d, Source: "jev"}, nil
}

func (c JevClient) effectiveModel() string {
	if m := strings.TrimSpace(c.Model); m != "" {
		return m
	}
	return jevDefaultModel
}

func (c JevClient) effectiveTimeout() time.Duration {
	if c.Timeout <= 0 || c.Timeout > JevDecisionTimeout {
		return JevDecisionTimeout
	}
	return c.Timeout
}

func classifyRejection(d JevDecision) string {
	if d.Latency < 0 || d.Latency > JevDecisionTimeout {
		return JevFallbackTimeout
	}
	switch d.Tier {
	case TaskTierLight, TaskTierStandard, TaskTierHeavy:
	default:
		return JevFallbackInvalidTier
	}
	return JevFallbackLowConfidence
}

func endpointOrDefault(endpoint string) string {
	if strings.TrimSpace(endpoint) == "" {
		return jevEveryAPIURL
	}
	return endpoint
}

// everyAPIRelayKey reads only the relay key from the CLI's local credential
// file. It checks EVERYAPI_CREDENTIALS first, then XDG/HOME .config (matching
// the everyapi CLI on both macOS and Linux), then os.UserConfigDir. It never
// logs or returns the key as an error.
func everyAPIRelayKey() (string, error) {
	if path := strings.TrimSpace(os.Getenv("EVERYAPI_CREDENTIALS")); path != "" {
		return readRelayKeyFile(path)
	}
	for _, path := range everyAPICredentialPaths() {
		key, err := readRelayKeyFile(path)
		if err == nil {
			return key, nil
		}
	}
	return "", errors.New("everyapi credentials unavailable")
}

func everyAPICredentialPaths() []string {
	var paths []string
	add := func(dir string) {
		if strings.TrimSpace(dir) == "" {
			return
		}
		p := filepath.Join(dir, "everyapi", "credentials.json")
		for _, existing := range paths {
			if existing == p {
				return
			}
		}
		paths = append(paths, p)
	}
	if xdg := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); xdg != "" {
		add(xdg)
	} else if home, err := os.UserHomeDir(); err == nil && home != "" {
		add(filepath.Join(home, ".config"))
	}
	if configDir, err := os.UserConfigDir(); err == nil && configDir != "" {
		add(configDir)
	}
	return paths
}

func readRelayKeyFile(path string) (string, error) {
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
