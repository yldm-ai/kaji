package protocol

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// The brain of the fleet acts on what the control center sees, so that the work goes on without a person who asks after it.

const (
	// MsgControlBrainReq reads what the brain follows and did, and can have it look around now.
	MsgControlBrainReq  = "control.brain.request"
	MsgControlBrainResp = "control.brain.response"

	// SentForBrain is SendSessionMessageRequest.SentFor of what the brain writes to a session. It answers what the session asked, but is not the word of the user, and wakes no session that somebody stopped.
	SentForBrain = "brain"
	// TaskByBrain is a session that the brain started to repair or to check something. The brain follows it itself, so it is not on the task board.
	TaskByBrain = "brain"

	// HookBrainPerson is the event of the control center that the brain leaves something to a person. HookEvent.Brain says what.
	HookBrainPerson = "brain.person"
)

const (
	DefaultBrainInterval = 2 * time.Minute
	MinBrainInterval     = 30 * time.Second
	DefaultBrainWorkers  = 3
	MaxBrainWorkers      = 20
	// MaxBrainRules bounds BrainConfig.Rules, which goes into every prompt.
	MaxBrainRules = 8000
)

// BrainConfig lets the control center act by itself. It rests on every computer that is not the control computer.
type BrainConfig struct {
	Enabled bool `yaml:"enabled,omitempty"`
	// DryRun only writes down what the brain would do.
	DryRun bool `yaml:"dry_run,omitempty"`
	// Interval is the time between two looks; empty means DefaultBrainInterval.
	Interval string `yaml:"interval,omitempty"`
	// Repos are the GitHub repositories, as owner/name, in which the brain starts sessions that repair and check. Without any it only answers sessions. Work that names no repository is done in the first one.
	Repos []string `yaml:"repos,omitempty"`
	// Merge has the control computer merge a pull request that passed its check on a real machine, at the commit that was checked. Without it the pull request is left to a person.
	Merge bool `yaml:"merge,omitempty"`
	// Rules are what the owner wants kept everywhere, such as "Do not start CI". The model that answers and the sessions of the brain get them.
	Rules []string `yaml:"rules,omitempty"`
	// MaxWorkers bounds the sessions of the brain that are at work at a time; 0 means DefaultBrainWorkers. Those that wait for a person do not count, up to as many again.
	MaxWorkers int `yaml:"max_workers,omitempty"`
	// Provider and Model are for these sessions; empty means the default of the daemon.
	Provider string `yaml:"provider,omitempty"`
	Model    string `yaml:"model,omitempty"`
	// Judges are the models that decide what a session is answered, the first that works; empty means those of metadata_generation.
	Judges []MetadataGenerationProvider `yaml:"judges,omitempty"`
}

// Every is the time between two looks.
func (c BrainConfig) Every() (time.Duration, error) {
	if strings.TrimSpace(c.Interval) == "" {
		return DefaultBrainInterval, nil
	}
	d, err := ParseDuration(c.Interval)
	if err != nil {
		return 0, fmt.Errorf("control_center.brain.interval: %w", err)
	}
	if d < MinBrainInterval {
		return 0, fmt.Errorf("control_center.brain.interval must be at least %s", MinBrainInterval)
	}
	return d, nil
}

// Workers is how many sessions of the brain may be open at a time.
func (c BrainConfig) Workers() int {
	if c.MaxWorkers == 0 {
		return DefaultBrainWorkers
	}
	return c.MaxWorkers
}

// Covers reports whether the brain starts sessions in repository.
func (c BrainConfig) Covers(repository string) bool {
	return repository != "" && slices.ContainsFunc(c.Repos, func(r string) bool { return strings.EqualFold(r, repository) })
}

// Validate rejects what the brain cannot work with.
func (c BrainConfig) Validate() error {
	if _, err := c.Every(); err != nil {
		return err
	}
	if c.MaxWorkers < 0 || c.MaxWorkers > MaxBrainWorkers {
		return fmt.Errorf("control_center.brain.max_workers must be between 1 and %d, or 0 for the default", MaxBrainWorkers)
	}
	for _, r := range c.Repos {
		if owner, name, ok := strings.Cut(r, "/"); !ok || owner == "" || name == "" || strings.ContainsAny(r, " \t") || strings.Contains(name, "/") {
			return fmt.Errorf("control_center.brain.repos: %q is not owner/name", r)
		}
	}
	size := 0
	for _, r := range c.Rules {
		if strings.TrimSpace(r) == "" {
			return errors.New("control_center.brain.rules has an empty rule")
		}
		size += len(r)
	}
	if size > MaxBrainRules {
		return fmt.Errorf("control_center.brain.rules is longer than %d bytes", MaxBrainRules)
	}
	if c.Merge && len(c.Repos) == 0 {
		return errors.New("control_center.brain.merge needs control_center.brain.repos")
	}
	return nil
}

// What the brain did, in BrainEntry.Did.
const (
	BrainAnswered = "answered" // it answered the session that asked
	BrainTold     = "told"     // it told a session what to do about its work
	BrainWaits    = "waits"    // it leaves a session alone for now
	BrainRepair   = "repair"   // it started a session that repairs something
	BrainCheck    = "check"    // it started a session that checks what is In Review
	BrainSettled  = "settled"  // it put on the task board what a session of its own found or repaired
	BrainMerged   = "merged"   // it merged a pull request that passed its check
	BrainArchived = "archived" // it put a duplicate or a finished session of its own away
	BrainGrew     = "grew"     // it asked the cloud pool for a node
	BrainPerson   = "person"   // it leaves something to a person
	BrainFailed   = "failed"   // what it tried did not work
)

// BrainEntry is one thing that the brain did, or would have done.
type BrainEntry struct {
	At   time.Time `json:"at"`
	Did  string    `json:"did"`
	Case string    `json:"case"`
	// Subject names the session, pull request, task or host in words.
	Subject string `json:"subject,omitempty"`
	Why     string `json:"why,omitempty"`
	// Text is what it wrote to a session.
	Text   string `json:"text,omitempty"`
	DryRun bool   `json:"dryRun,omitempty"`
}

// BrainCase is something that the brain leaves to a person, until it is settled.
type BrainCase struct {
	Case    string    `json:"case"`
	Subject string    `json:"subject"`
	Why     string    `json:"why"`
	Since   time.Time `json:"since"`
}

// BrainWorker is an open session of the brain.
type BrainWorker struct {
	Key   string `json:"key"`
	Title string `json:"title"`
	// SessionID is empty while the session waits for a host.
	SessionID string    `json:"sessionId,omitempty"`
	HostName  string    `json:"hostName,omitempty"`
	StartedAt time.Time `json:"startedAt"`
}

// ControlBrainRequest reads the state of the brain.
type ControlBrainRequest struct {
	// Look has it look around at once, after it answered.
	Look bool `json:"look,omitempty"`
	// Retry is a case (BrainCase.Case) that the brain takes up again as if it had not tried anything yet. It looks around at once.
	Retry string `json:"retry,omitempty"`
}

// ControlBrainStatus is what the brain follows and what it did, the newest first.
type ControlBrainStatus struct {
	Enabled bool          `json:"enabled"`
	DryRun  bool          `json:"dryRun,omitempty"`
	LastAt  *time.Time    `json:"lastAt,omitempty"`
	Error   string        `json:"error,omitempty"`
	Persons []BrainCase   `json:"persons"`
	Workers []BrainWorker `json:"workers"`
	Log     []BrainEntry  `json:"log"`
}
