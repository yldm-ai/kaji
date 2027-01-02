package placement

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// TaskConstraint is the machine locality constraint of protocol.TaskConstraint.
type TaskConstraint = protocol.TaskConstraint

const (
	TaskConstraintNone          = protocol.TaskConstraintNone
	TaskConstraintBWCredentials = protocol.TaskConstraintBWCredentials
	TaskConstraintLocalFiles    = protocol.TaskConstraintLocalFiles
	TaskConstraintWindows       = protocol.TaskConstraintWindows
	TaskConstraintIOSSimulator  = protocol.TaskConstraintIOSSimulator
	TaskConstraintGiteaIntranet = protocol.TaskConstraintGiteaIntranet
)

const (
	jevEveryAPIURL   = "https://api.everyapi.ai/v1/systemone"
	jevDefaultModel  = "jev-latest"
	jevResponseLimit = 64 << 10
	jevInstructions  = "Classify the task into one compute tier: light (tiny text/copy/wording edits, short questions, or single-file tweaks without builds or test runs), standard (typical coding tasks, bug fixes, feature work, refactoring, or normal unit tests), or heavy (full monorepo builds, cross-compilation, large or end-to-end test suites, benchmarks/load tests, emulators, or container/installer builds). Do not decide host, placement, budgets, caps, providers, or spending."

	jevConstraintInstructions = "Identify whether this task requires a local machine capability that cannot run on an ephemeral Linux cloud node. Choose none for pure code/git/test/docs tasks."
	jevHostInstructions       = "Select the single best host for this task using: (1) hard locality constraints first, then (2) real-time CPU%, memory%, and free slots, then (3) compute tier. Never put bw/credentials, local files, Windows, iOS simulator, or Gitea intranet tasks on a cloud node. Put pure code/git/test tasks on the least-loaded cloud node with free slots (unless cloud nodes are marked overflow_only and a local host has room). Among hosts that equally match the constraint, prefer lower CPU%, lower memory%, and more free slots."
)

// jevConstraintCriteria defines the closed set of task locality constraints evaluated by TypeSafe Jev.
var jevConstraintCriteria = map[string]string{
	string(TaskConstraintNone):          "Pure code, git, refactor, unit test, review, or docs task with no local credentials, local files, Windows hardware, iOS simulator, or Gitea intranet requirement. Can run on a Linux cloud node.",
	string(TaskConstraintBWCredentials): "Needs Bitwarden (bw), local secrets, vault credentials, API keys, or local login tokens on the workstation. Cannot run on cloud.",
	string(TaskConstraintLocalFiles):    "Needs local files, folders, desktop/downloads assets, or non-git state on the local computer. Cannot run on cloud.",
	string(TaskConstraintWindows):       "Needs a physical Windows machine, Windows build/installer, PowerShell, Win32, or Windows desktop testing. Cannot run on cloud.",
	string(TaskConstraintIOSSimulator):  "Needs macOS Xcode, iOS Simulator, iPhone/iPad simulator UI testing, or TestFlight. Cannot run on cloud.",
	string(TaskConstraintGiteaIntranet): "Needs internal Gitea server or private intranet/LAN resources unreachable from cloud VMs. Cannot run on cloud.",
}

// jevCriteria tells Jev what each tier means by what the work does to the computer. Without them it took long or important work, such as reviewing or trying out many pull requests, for heavy.
var jevCriteria = map[string]string{
	string(TaskTierLight):    "Needs almost no CPU or memory: reading, answering a question, planning, reviewing or triaging, or editing text, configuration or a few lines without building or running tests.",
	string(TaskTierStandard): "Ordinary development: writing or fixing code, and building and testing the parts that changed. Also anything whose size the task does not tell.",
	string(TaskTierHeavy):    "Keeps many cores or much memory busy for long: building several apps or platforms, whole test suites, emulators or simulators, container images, benchmarks, rendering or compiling large projects.",
}

// Safe, closed-set fallback categories recorded when Jev does not provide an accepted decision.
const (
	JevFallbackNoCredential      = "no_credential"
	JevFallbackTimeout           = "timeout"
	JevFallbackCanceled          = "canceled"
	JevFallbackHTTPStatus        = "http_status"
	JevFallbackRequestError      = "request_error"
	JevFallbackInvalidResponse   = "invalid_response"
	JevFallbackLowConfidence     = "low_confidence"
	JevFallbackInvalidTier       = "invalid_tier"
	JevFallbackInvalidHost       = "invalid_host"
	JevFallbackInvalidConstraint = "invalid_constraint"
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
	Model   string                     `json:"model,omitempty"`
	Answers map[string]json.RawMessage `json:"answers"`
}

type jevChoiceAnswer struct {
	Type          string             `json:"type"`
	Choice        string             `json:"choice"`
	Probabilities map[string]float64 `json:"probabilities"`
	Confidence    float64            `json:"confidence"`
}

// PlacementHostInput describes one eligible candidate host with its real-time
// CPU, memory, free slots, OS, cloud role, and labels for TypeSafe Jev placement.
type PlacementHostInput struct {
	Key              string            `json:"key"`
	Name             string            `json:"name"`
	OS               string            `json:"os,omitempty"`
	Arch             string            `json:"arch,omitempty"`
	Cloud            bool              `json:"cloud"`
	Overflow         bool              `json:"overflow,omitempty"`
	Control          bool              `json:"control,omitempty"`
	AskingHost       bool              `json:"asking_host,omitempty"`
	Cores            int               `json:"cores"`
	CPUPercent       *float64          `json:"cpu_percent,omitempty"`
	MaxCPUPercent    int               `json:"max_cpu_percent,omitempty"`
	MemoryPercent    *float64          `json:"memory_percent,omitempty"`
	MaxMemoryPercent int               `json:"max_memory_percent,omitempty"`
	FreeSlots        int               `json:"free_slots"`
	RunningSessions  int               `json:"running_sessions"`
	ReservedSessions int               `json:"reserved_sessions,omitempty"`
	Queued           int               `json:"queued,omitempty"`
	MaxSessions      int               `json:"max_sessions,omitempty"`
	LoadPercent      int               `json:"load_percent"`
	Labels           map[string]string `json:"labels,omitempty"`
}

// PlacementInput is the sanitized, secret-free input sent to TypeSafe Jev for
// automatic placement (--on auto).
type PlacementInput struct {
	Task              string               `json:"task"`
	ExplicitTier      TaskTier             `json:"explicit_tier,omitempty"`
	Provider          string               `json:"provider,omitempty"`
	RequiredTools     []string             `json:"required_tools,omitempty"`
	RequireKubeconfig bool                 `json:"require_kubeconfig,omitempty"`
	Hosts             []PlacementHostInput `json:"hosts"`
	AskTier           bool                 `json:"-"`
}

// PlacementChoice holds a single typed choice returned by TypeSafe Jev.
type PlacementChoice struct {
	Choice        string
	Confidence    float64
	Probabilities map[string]float64
	Present       bool
}

// PlacementClientResult is the raw typed outcome of a DecidePlacement call.
type PlacementClientResult struct {
	Model          string
	Host           PlacementChoice
	Constraint     PlacementChoice
	Tier           PlacementChoice
	Latency        time.Duration
	FallbackReason string
	FallbackDetail string
}

// postSystemOne sends req to EveryAPI's TypeSafe Jev endpoint using the local
// EveryAPI relay key (never OpenRouter, never preview by default). Errors never
// include the credential or response body.
func (c JevClient) postSystemOne(ctx context.Context, payload jevRequest) (jevResponse, time.Duration, string, string, error) {
	start := time.Now()
	tokenSource := c.TokenSource
	if tokenSource == nil {
		tokenSource = everyAPIRelayKey
	}
	key, err := tokenSource()
	if err != nil || strings.TrimSpace(key) == "" {
		return jevResponse{}, time.Since(start), JevFallbackNoCredential, "EveryAPI credential is unavailable", errors.New("jev: EveryAPI credential is unavailable")
	}
	if strings.TrimSpace(payload.Model) == "" {
		payload.Model = c.effectiveModel()
	}
	timeout := c.effectiveTimeout()
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	body, err := json.Marshal(payload)
	if err != nil {
		return jevResponse{}, time.Since(start), JevFallbackRequestError, "could not encode request", errors.New("jev: could not encode request")
	}
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, endpointOrDefault(c.Endpoint), bytes.NewReader(body))
	if err != nil {
		return jevResponse{}, time.Since(start), JevFallbackRequestError, "could not create request", errors.New("jev: could not create request")
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	client := c.HTTP
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		elapsed := time.Since(start)
		reason := JevFallbackRequestError
		detail := fmt.Sprintf("EveryAPI request failed after %s", elapsed.Round(time.Millisecond))
		switch {
		case errors.Is(err, context.DeadlineExceeded) || errors.Is(reqCtx.Err(), context.DeadlineExceeded):
			reason = JevFallbackTimeout
			detail = fmt.Sprintf("EveryAPI request timed out after %s", elapsed.Round(time.Millisecond))
		case errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled):
			reason = JevFallbackCanceled
			detail = "request was canceled"
		}
		return jevResponse{}, elapsed, reason, detail, fmt.Errorf("jev: %s", detail)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		detail := fmt.Sprintf("EveryAPI returned HTTP %d", resp.StatusCode)
		return jevResponse{}, time.Since(start), JevFallbackHTTPStatus, detail, fmt.Errorf("jev: %s", detail)
	}
	var response jevResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, jevResponseLimit)).Decode(&response); err != nil {
		return jevResponse{}, time.Since(start), JevFallbackInvalidResponse, "invalid JSON response from EveryAPI", errors.New("jev: invalid decision response")
	}
	return response, time.Since(start), "", "", nil
}

func decodeChoiceAnswer(answers map[string]json.RawMessage, name string) (PlacementChoice, bool) {
	raw, ok := answers[name]
	if !ok {
		return PlacementChoice{}, false
	}
	var ans jevChoiceAnswer
	if err := json.Unmarshal(raw, &ans); err != nil || ans.Type != "choice" {
		return PlacementChoice{}, false
	}
	return PlacementChoice{
		Choice:        ans.Choice,
		Confidence:    ans.Confidence,
		Probabilities: ans.Probabilities,
		Present:       true,
	}, true
}

// DecidePlacement asks TypeSafe Jev (jev-latest via EveryAPI /v1/systemone) to
// evaluate task locality constraints, candidate host selection (incorporating
// real-time CPU, memory, and free slots), and optionally compute tier in a
// single bounded request.
func (c JevClient) DecidePlacement(ctx context.Context, in PlacementInput) (PlacementClientResult, error) {
	model := c.effectiveModel()
	stateTask := strings.TrimSpace(in.Task)
	if stateTask == "" {
		stateTask = "(no task prompt provided)"
	}
	statePayload := in
	statePayload.Task = stateTask
	stateBytes, err := json.Marshal(statePayload)
	if err != nil {
		return PlacementClientResult{
			Model:          model,
			FallbackReason: JevFallbackRequestError,
			FallbackDetail: "could not encode placement state",
		}, errors.New("jev: could not encode placement state")
	}

	questions := map[string]jevQuestion{
		"constraint": {
			Type:         "choice",
			Instructions: jevConstraintInstructions,
			Criteria:     jevConstraintCriteria,
		},
	}
	if len(in.Hosts) >= 2 {
		criteria := make(map[string]string, len(in.Hosts))
		for _, h := range in.Hosts {
			criteria[h.Key] = buildHostCriterion(h)
		}
		questions["host"] = jevQuestion{
			Type:         "choice",
			Instructions: jevHostInstructions,
			Criteria:     criteria,
		}
	}
	if in.AskTier {
		questions["tier"] = jevQuestion{
			Type:         "choice",
			Instructions: jevInstructions,
			Criteria:     jevCriteria,
		}
	}

	response, latency, fbReason, fbDetail, err := c.postSystemOne(ctx, jevRequest{
		Model:     model,
		State:     string(stateBytes),
		Questions: questions,
	})
	if err != nil {
		return PlacementClientResult{
			Model:          model,
			Latency:        latency,
			FallbackReason: fbReason,
			FallbackDetail: fbDetail,
		}, err
	}
	resolvedModel := strings.TrimSpace(response.Model)
	if resolvedModel == "" {
		resolvedModel = model
	}
	res := PlacementClientResult{
		Model:   resolvedModel,
		Latency: latency,
	}
	if ch, ok := decodeChoiceAnswer(response.Answers, "constraint"); ok {
		res.Constraint = ch
	}
	if ch, ok := decodeChoiceAnswer(response.Answers, "host"); ok {
		res.Host = ch
	}
	if ch, ok := decodeChoiceAnswer(response.Answers, "tier"); ok {
		res.Tier = ch
	}
	if !res.Constraint.Present && !res.Host.Present && !res.Tier.Present {
		res.FallbackReason = JevFallbackInvalidResponse
		res.FallbackDetail = "response omitted placement answers"
		return res, errors.New("jev: decision response omitted placement answers")
	}
	return res, nil
}

// buildHostCriterion builds a concise, deterministic description of one host's
// machine capabilities and live CPU/memory/slot metrics for Jev's host choice.
func buildHostCriterion(h PlacementHostInput) string {
	var role string
	isWin := h.OS == "windows" || hasTrueLabel(h.Labels, "windows")
	isMac := h.OS == "darwin" || hasTrueLabel(h.Labels, "ios") || hasTrueLabel(h.Labels, "ios-simulator")
	switch {
	case h.Cloud && h.Overflow:
		role = "Overflow ephemeral cloud node for pure code/git/test/docs tasks ONLY when local hosts have no room. NEVER use for bw credentials, local files, Windows physical machine, iOS simulator, or Gitea intranet."
	case h.Cloud:
		role = "REQUIRED for pure code/git/test/docs tasks with no local credentials, local files, Windows, iOS simulator, or Gitea intranet needs. Ephemeral cloud node."
	case isWin:
		role = "REQUIRED when task needs Windows physical machine, Windows build/installer, PowerShell, Win32, or Windows desktop UI. Local Windows physical host."
	case isMac && (h.Control || h.AskingHost):
		role = "REQUIRED when task needs bw/Bitwarden credentials, local files on this computer, iOS simulator/Xcode, or Gitea intranet/LAN. Local macOS control workstation."
	case isMac:
		role = "REQUIRED when task needs macOS Xcode or iOS simulator; local macOS workstation for local/intranet tasks."
	case h.Control || h.AskingHost:
		role = "REQUIRED when task needs bw/Bitwarden credentials, local files on this computer, or Gitea intranet/LAN. Local control workstation."
	default:
		role = "Local physical/LAN host for local or intranet tasks."
	}

	var metrics []string
	if h.OS != "" {
		osArch := "os=" + h.OS
		if h.Arch != "" {
			osArch += "/" + h.Arch
		}
		metrics = append(metrics, osArch)
	}
	if h.Cores > 0 {
		metrics = append(metrics, fmt.Sprintf("%d cores", h.Cores))
	}
	if h.CPUPercent != nil {
		if h.MaxCPUPercent > 0 {
			metrics = append(metrics, fmt.Sprintf("CPU %.0f%%/%d%%", math.Round(*h.CPUPercent), h.MaxCPUPercent))
		} else {
			metrics = append(metrics, fmt.Sprintf("CPU %.0f%%", math.Round(*h.CPUPercent)))
		}
	}
	if h.MemoryPercent != nil {
		if h.MaxMemoryPercent > 0 {
			metrics = append(metrics, fmt.Sprintf("mem %.0f%%/%d%%", math.Round(*h.MemoryPercent), h.MaxMemoryPercent))
		} else {
			metrics = append(metrics, fmt.Sprintf("mem %.0f%%", math.Round(*h.MemoryPercent)))
		}
	}
	metrics = append(metrics, fmt.Sprintf("%d free slots", h.FreeSlots))
	if h.MaxSessions > 0 {
		metrics = append(metrics, fmt.Sprintf("%d/%d sessions", h.RunningSessions+h.ReservedSessions, h.MaxSessions))
	}
	metrics = append(metrics, fmt.Sprintf("load %d%%", h.LoadPercent))

	if len(h.Labels) > 0 {
		keys := make([]string, 0, len(h.Labels))
		for k := range h.Labels {
			if k == protocol.HostLabelOS || k == protocol.HostLabelArch || k == protocol.HostLabelHost {
				continue
			}
			keys = append(keys, k)
		}
		slices.Sort(keys)
		if len(keys) > 0 {
			pairs := make([]string, len(keys))
			for i, k := range keys {
				pairs[i] = k + "=" + h.Labels[k]
			}
			metrics = append(metrics, "labels: "+strings.Join(pairs, ","))
		}
	}
	return role + " (" + strings.Join(metrics, ", ") + ")"
}

func hasTrueLabel(labels map[string]string, key string) bool {
	if len(labels) == 0 {
		return false
	}
	v := strings.ToLower(strings.TrimSpace(labels[key]))
	return v == "true" || v == "yes" || v == "1"
}

// Decide asks Jev within the hard deadline. On any failure the caller gets an
// error and must use fallback; no error includes the credential or response.
func (c JevClient) Decide(ctx context.Context, task string, fallback TaskTier) (JevResult, error) {
	fail := func(reason string, confidence float64, latency time.Duration, err error) (JevResult, error) {
		return JevResult{
			Decision:       JevDecision{Tier: fallback, Confidence: confidence, Latency: latency},
			Source:         "rules",
			FallbackReason: reason,
		}, err
	}
	response, latency, fbReason, _, err := c.postSystemOne(ctx, jevRequest{
		Model: c.effectiveModel(),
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
		return fail(fbReason, 0, latency, err)
	}
	answer, ok := decodeChoiceAnswer(response.Answers, "tier")
	if !ok {
		return fail(JevFallbackInvalidResponse, 0, latency, errors.New("jev: decision answer was missing or not a choice"))
	}
	d := JevDecision{Tier: TaskTier(answer.Choice), Confidence: answer.Confidence, Latency: latency}
	if !AcceptJevDecision(d) {
		reason := classifyRejection(d)
		conf := 0.0
		if d.Confidence >= 0 && d.Confidence <= 1 {
			conf = d.Confidence
		}
		return fail(reason, conf, latency, errors.New("jev: decision was low-confidence, invalid, or too slow"))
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
