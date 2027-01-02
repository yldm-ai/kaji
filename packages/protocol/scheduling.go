package protocol

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode"
)

// Scheduling of placed work, after Kubernetes: hosts carry labels and taints, work names the labels it needs and the taints it tolerates, and a swarm keeps a log of why each of its tasks waits, runs or was tried again.

const (
	// MsgSwarmStatusReq lists the swarms of the daemon that are at work, with the state of every task.
	MsgSwarmStatusReq  = "swarm.status.request"
	MsgSwarmStatusResp = "swarm.status.response"
	// MsgSwarmEventsReq reads the log of what the swarm scheduler did, newest first.
	MsgSwarmEventsReq  = "swarm.events.request"
	MsgSwarmEventsResp = "swarm.events.response"
	// MsgSwarmEndReq ends a swarm as a whole: what waits is dropped and its workers are stopped.
	MsgSwarmEndReq  = "swarm.end.request"
	MsgSwarmEndResp = "swarm.end.response"
	// MsgSwarmMessageReq gives the workers of a swarm a message of the user.
	MsgSwarmMessageReq  = "swarm.message.request"
	MsgSwarmMessageResp = "swarm.message.response"
	// MsgSwarmsChangedEvent tells clients to read the status again.
	MsgSwarmsChangedEvent = "swarms.changed"
)

// Labels every host has without being configured.
const (
	HostLabelOS   = "os"   // GOOS of the daemon, such as linux
	HostLabelArch = "arch" // GOARCH of the daemon, such as arm64
	// HostLabelHost is the serverId of the daemon, by which work is sent to this one host. The prefix keeps it apart from a label "host" that users give their machines.
	HostLabelHost = "kaji/host"
)

// OnlyOn are the rules of work whose user chose the host with this serverId, whatever its taints say to work without a choice.
func OnlyOn(serverID string) HostRules {
	return HostRules{NodeSelector: map[string]string{HostLabelHost: serverID}, Tolerations: []string{TolerateAll}}
}

// TolerateAll is the toleration that accepts every taint.
const TolerateAll = "*"

// HostRules say which hosts a piece of work may be placed on. The zero value accepts every host without taints.
type HostRules struct {
	// NodeSelector lists labels the host must have with exactly these values.
	NodeSelector map[string]string `json:"nodeSelector,omitempty"`
	// Tolerations accept taints: "key" any taint with that key, "key=value" that one only, and "*" all of them.
	Tolerations []string `json:"tolerations,omitempty"`
	// AvoidHosts has the serverIds of hosts that may not take the work, such as the one that could not do it. A daemon from before this ignores it.
	AvoidHosts []string `json:"avoidHosts,omitempty"`
}

// Mismatch returns why a host with these labels and taints may not take the work, as PlacementLabels or PlacementTaint with the label or taint concerned. The reason is empty when it may.
func (r HostRules) Mismatch(labels map[string]string, taints []string) (reason, detail string) {
	for _, k := range slices.Sorted(maps.Keys(r.NodeSelector)) {
		if v, ok := labels[k]; !ok || v != r.NodeSelector[k] {
			return PlacementLabels, k + "=" + r.NodeSelector[k]
		}
	}
	if id := labels[HostLabelHost]; id != "" && slices.Contains(r.AvoidHosts, id) {
		return PlacementLabels, "another host than this one"
	}
	for _, t := range taints {
		if !r.tolerates(t) {
			return PlacementTaint, t
		}
	}
	return "", ""
}

func (r HostRules) tolerates(taint string) bool {
	key, _, _ := strings.Cut(taint, "=")
	return slices.ContainsFunc(r.Tolerations, func(t string) bool { return t == TolerateAll || t == taint || t == key })
}

// Validate rejects selectors and tolerations no host could match.
func (r HostRules) Validate() error {
	if err := ValidateHostLabels(r.NodeSelector); err != nil {
		return fmt.Errorf("nodeSelector: %w", err)
	}
	for _, t := range r.Tolerations {
		if t == TolerateAll {
			continue
		}
		if err := validateTaint(t); err != nil {
			return fmt.Errorf("tolerations: %w", err)
		}
	}
	return nil
}

// ValidateHostLabels checks labels, whose keys and values are written as key=value in a comma-separated list.
func ValidateHostLabels(labels map[string]string) error {
	for k, v := range labels {
		if err := validateLabelPart(k, false); err != nil {
			return fmt.Errorf("label %q: %w", k, err)
		}
		if err := validateLabelPart(v, true); err != nil {
			return fmt.Errorf("value of label %q: %w", k, err)
		}
	}
	return nil
}

// ValidateHostTaints checks taints, each written as key or key=value.
func ValidateHostTaints(taints []string) error {
	for _, t := range taints {
		if err := validateTaint(t); err != nil {
			return err
		}
	}
	return nil
}

func validateTaint(t string) error {
	key, value, _ := strings.Cut(t, "=")
	if err := errors.Join(validateLabelPart(key, false), validateLabelPart(value, true)); err != nil {
		return fmt.Errorf("taint %q: %w", t, err)
	}
	return nil
}

func validateLabelPart(s string, mayBeEmpty bool) error {
	switch {
	case s == "" && !mayBeEmpty:
		return errors.New("it needs a key")
	case len(s) > 63:
		return errors.New("it is longer than 63 bytes")
	case strings.ContainsFunc(s, func(r rune) bool { return unicode.IsSpace(r) || !unicode.IsPrint(r) || strings.ContainsRune("=,*", r) }):
		return errors.New("it must not contain spaces, =, * or commas")
	}
	return nil
}

// WorkRequests is the room a worker is expected to need. The scheduler sets it aside on the host; nothing stops a worker that uses more. A zero value means the default.
type WorkRequests struct {
	// CPU is in cores.
	CPU      float64 `json:"cpu,omitempty"`
	MemoryGB float64 `json:"memoryGb,omitempty"`
}

const (
	// MaxWorkRequestCPU and MaxWorkRequestMemoryGB catch requests in the wrong unit, such as millicores or megabytes.
	MaxWorkRequestCPU      = 256
	MaxWorkRequestMemoryGB = 1024
	// MaxSwarmPriority bounds a task's priority in both directions.
	MaxSwarmPriority = 100
	// DefaultSwarmRetries is how often a worker that failed goes on, unless its swarm says otherwise.
	DefaultSwarmRetries = 2
	MaxSwarmRetries     = 5
)

// Validate rejects requests outside the range of real machines.
func (r WorkRequests) Validate() error {
	// Written so that NaN fails too.
	if !(r.CPU >= 0 && r.CPU <= MaxWorkRequestCPU) {
		return fmt.Errorf("cpu must be 0 to %d cores", MaxWorkRequestCPU)
	}
	if !(r.MemoryGB >= 0 && r.MemoryGB <= MaxWorkRequestMemoryGB) {
		return fmt.Errorf("memoryGb must be 0 to %d", MaxWorkRequestMemoryGB)
	}
	return nil
}

// SwarmEventKind is what happened to a task of a swarm.
type SwarmEventKind string

const (
	SwarmTaskQueued    SwarmEventKind = "queued"
	SwarmTaskWaiting   SwarmEventKind = "waiting" // no host has room or matches; noted when the reason changes
	SwarmTaskStarted   SwarmEventKind = "started"
	SwarmTaskRetry     SwarmEventKind = "retry"     // its worker failed and goes on after a pause
	SwarmTaskPreempted SwarmEventKind = "preempted" // its worker was paused for a task of higher priority
	SwarmTaskResumed   SwarmEventKind = "resumed"   // its worker goes on after a retry or a pause
	SwarmTaskFinished  SwarmEventKind = "finished"
	SwarmTaskFailed    SwarmEventKind = "failed"
	SwarmTaskCanceled  SwarmEventKind = "canceled"
	SwarmTaskStopped   SwarmEventKind = "stopped" // its swarm used up its budget or was ended by the user
	SwarmTaskMessage   SwarmEventKind = "message" // somebody in the swarm, or the user, told others something
)

// SwarmEvent is one entry of the swarm log.
type SwarmEvent struct {
	ID              int64          `json:"id"`
	At              time.Time      `json:"at"`
	SwarmID         string         `json:"swarmId"`
	CallerSessionID string         `json:"callerSessionId"`
	TaskID          string         `json:"taskId"`
	Title           string         `json:"title"`
	Kind            SwarmEventKind `json:"kind"`
	// SessionID is the worker, as <serverId>/<sessionId> on a connected host.
	SessionID string `json:"sessionId,omitempty"`
	// Host is the name of the worker's host; empty for the daemon's own.
	Host string `json:"host,omitempty"`
	// Detail says why, in one sentence.
	Detail string `json:"detail,omitempty"`
}

// SwarmEventsRequest filters the log; empty fields match everything.
type SwarmEventsRequest struct {
	SwarmID         string `json:"swarmId,omitempty"`
	CallerSessionID string `json:"callerSessionId,omitempty"`
	// Before is the ID of the oldest event already read, 0 to start with the newest.
	Before int64 `json:"before,omitempty"`
	Limit  int   `json:"limit,omitempty"`
}

type SwarmEventsResponse struct {
	Events []SwarmEvent `json:"events"`
}

// SwarmEndRequest names the swarm to end.
type SwarmEndRequest struct {
	SwarmID string `json:"swarmId"`
}

// Names in a SwarmMessage beside the titles of tasks.
const (
	SwarmLead = "lead"
	SwarmUser = "user"
	// SwarmAll means every worker but the sender.
	SwarmAll = "all"
)

// SwarmMessage is what one member of a swarm, or the user, told others.
type SwarmMessage struct {
	ID int64     `json:"id"`
	At time.Time `json:"at"`
	// From is SwarmLead, SwarmUser or the title of the sender's task, and To the same of those who got it.
	From string   `json:"from,omitempty"`
	To   []string `json:"to"`
	Text string   `json:"text"`
}

// SwarmMessageRequest tells workers of a swarm something in the name of the user. To has titles or IDs of tasks, SwarmLead or SwarmAll; empty means SwarmAll.
type SwarmMessageRequest struct {
	SwarmID string   `json:"swarmId"`
	To      []string `json:"to,omitempty"`
	Text    string   `json:"text"`
}

// SwarmMessageResponse says who got it: Told have it, Later get it when they begin, and Missed names the others with the reason.
type SwarmMessageResponse struct {
	Told   []string `json:"told,omitempty"`
	Later  []string `json:"later,omitempty"`
	Missed []string `json:"missed,omitempty"`
}

// SwarmTaskState is a task of a swarm at work.
type SwarmTaskState struct {
	TaskID    string `json:"taskId"`
	Title     string `json:"title"`
	SessionID string `json:"sessionId,omitempty"`
	Host      string `json:"host,omitempty"`
	Priority  int    `json:"priority,omitempty"`
	// State is waiting, running or done.
	State string `json:"state"`
	// Reason says why a waiting task has no worker at work.
	Reason string `json:"reason,omitempty"`
	// Cause is one of the SwarmWait causes, for clients that say it in their own language.
	Cause string `json:"cause,omitempty"`
	// Retries counts how often its worker failed and went on, and NotBefore is when it does so next.
	Retries   int        `json:"retries,omitempty"`
	NotBefore *time.Time `json:"notBefore,omitempty"`
}

const (
	SwarmStateWaiting = "waiting"
	SwarmStateRunning = "running"
	SwarmStateDone    = "done"
)

// Why a task waits.
const (
	SwarmWaitLimit = "limit" // as many workers run as the swarm may have
	SwarmWaitRoom  = "room"  // the hosts that can take it are busy
	SwarmWaitHost  = "host"  // no host can take it, or the one it needs cannot
	SwarmWaitRetry = "retry" // its worker failed and goes on after a pause
)

// SwarmInfo is a swarm at work.
type SwarmInfo struct {
	ID              string           `json:"id"`
	CallerSessionID string           `json:"callerSessionId"`
	MaxWorkers      int              `json:"maxWorkers,omitempty"`
	Tasks           []SwarmTaskState `json:"tasks"`
	Budget          SwarmBudget      `json:"budget"`
	// Messages are the last ones sent in the swarm, oldest first.
	Messages []SwarmMessage `json:"messages,omitempty"`
}

// SwarmBudget is what a swarm used of what it may use.
type SwarmBudget struct {
	// CostUSD is what its workers cost so far, as far as their providers report it.
	CostUSD    float64 `json:"costUsd"`
	MaxCostUSD float64 `json:"maxCostUsd"`
	// CostUnknown says that the cost of some of its work is not known, so that CostUSD leaves it out and MaxCostUSD does not hold for it.
	CostUnknown bool `json:"costUnknown,omitempty"`
	// Minutes counts the time in which a worker was at work.
	Minutes    float64 `json:"minutes"`
	MaxMinutes int     `json:"maxMinutes"`
	// Stop is the limit that ended the swarm, or that the user did; its workers are being stopped.
	Stop *TurnLimit `json:"stop,omitempty"`
}

type SwarmStatusResponse struct {
	Swarms []SwarmInfo `json:"swarms"`
}
