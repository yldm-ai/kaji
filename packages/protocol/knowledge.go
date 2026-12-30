package protocol

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// Knowledge entries store reusable experiences, rules and skills. New sessions receive a bounded lightweight index (metadata only) and fetch full bodies on demand via MCP or RPC, with strict optimistic locking on writes.

const (
	MsgKnowledgeListReq      = "knowledge.list.request"
	MsgKnowledgeListResp     = "knowledge.list.response"
	MsgKnowledgeGetReq       = "knowledge.get.request"
	MsgKnowledgeGetResp      = "knowledge.get.response"
	MsgKnowledgeSetReq       = "knowledge.set.request"
	MsgKnowledgeSetResp      = "knowledge.set.response"
	MsgKnowledgeDeleteReq    = "knowledge.delete.request"
	MsgKnowledgeDeleteResp   = "knowledge.delete.response"
	MsgKnowledgeChangedEvent = "knowledge.changed"
)

const (
	KnowledgeKindExperience = "experience"
	KnowledgeKindRule       = "rule"
	KnowledgeKindSkill      = "skill"
)

const (
	KnowledgeScopeProject = "project"
	KnowledgeScopeHost    = "host"
	KnowledgeScopeGlobal  = "global"
)

const (
	// DefaultKnowledgeIndexMaxBytes bounds the lightweight knowledge index injected into a session prompt unless DaemonConfig.KnowledgeIndexMaxBytes overrides it.
	DefaultKnowledgeIndexMaxBytes = 8192
	MaxKnowledgeKeyChars          = 128
	MaxKnowledgeTitleChars        = 160
	MaxKnowledgeSummaryChars      = 320
	MaxKnowledgeBodyChars         = 32000
	MaxKnowledgeTags              = 16
	MaxKnowledgeTagChars          = 48
)

// KnowledgeSummary is the lightweight metadata injected into session indexes and returned by list calls without carrying the full body.
type KnowledgeSummary struct {
	ID        string    `json:"id"`
	Kind      string    `json:"kind"`
	Scope     string    `json:"scope"`
	ProjectID string    `json:"projectId,omitempty"`
	Key       string    `json:"key"`
	Title     string    `json:"title"`
	Summary   string    `json:"summary,omitempty"`
	Tags      []string  `json:"tags,omitempty"`
	Version   int       `json:"version"`
	AuthorID  string    `json:"authorId,omitempty"`
	Author    string    `json:"author,omitempty"`
	UpdatedAt time.Time `json:"updatedAt"`
	Deleted   bool      `json:"deleted,omitempty"`
}

// Applies reports whether the entry belongs in the lightweight index of a session running in projectID.
func (s KnowledgeSummary) Applies(projectID string) bool {
	if s.Deleted {
		return false
	}
	if s.Scope == KnowledgeScopeProject {
		return projectID != "" && s.ProjectID == projectID
	}
	return s.Scope == KnowledgeScopeHost || s.Scope == KnowledgeScopeGlobal
}

// KnowledgeEntry is a full knowledge record including its body.
type KnowledgeEntry struct {
	ID        string    `json:"id"`
	Kind      string    `json:"kind"`
	Scope     string    `json:"scope"`
	ProjectID string    `json:"projectId,omitempty"`
	Key       string    `json:"key"`
	Title     string    `json:"title"`
	Summary   string    `json:"summary,omitempty"`
	Body      string    `json:"body"`
	Tags      []string  `json:"tags,omitempty"`
	Version   int       `json:"version"`
	AuthorID  string    `json:"authorId,omitempty"`
	Author    string    `json:"author,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
	Deleted   bool      `json:"deleted,omitempty"`
}

// SummaryView strips Body and CreatedAt to produce a lightweight index summary.
func (e KnowledgeEntry) SummaryView() KnowledgeSummary {
	return KnowledgeSummary{
		ID:        e.ID,
		Kind:      e.Kind,
		Scope:     e.Scope,
		ProjectID: e.ProjectID,
		Key:       e.Key,
		Title:     e.Title,
		Summary:   e.Summary,
		Tags:      slices.Clone(e.Tags),
		Version:   e.Version,
		AuthorID:  e.AuthorID,
		Author:    e.Author,
		UpdatedAt: e.UpdatedAt,
		Deleted:   e.Deleted,
	}
}

// Normalize trims whitespace and deduplicates tags in place.
func (e *KnowledgeEntry) Normalize() {
	e.ID = strings.TrimSpace(e.ID)
	e.Kind = strings.ToLower(strings.TrimSpace(e.Kind))
	e.Scope = strings.ToLower(strings.TrimSpace(e.Scope))
	e.ProjectID = strings.TrimSpace(e.ProjectID)
	e.Key = strings.TrimSpace(e.Key)
	e.Title = strings.TrimSpace(e.Title)
	e.Summary = strings.TrimSpace(e.Summary)
	e.Body = strings.TrimSpace(e.Body)
	if len(e.Tags) > 0 {
		out := make([]string, 0, len(e.Tags))
		for _, raw := range e.Tags {
			t := strings.ToLower(strings.TrimSpace(raw))
			if t == "" || slices.Contains(out, t) {
				continue
			}
			out = append(out, t)
		}
		e.Tags = out
	}
	if e.Title == "" && e.Key != "" {
		e.Title = e.Key
	}
	if e.Summary == "" && e.Body != "" {
		e.Summary = firstLineSummary(e.Body, MaxKnowledgeSummaryChars)
	}
}

// Validate checks kind, scope, key, title, summary, tags and body limits.
func (e KnowledgeEntry) Validate() error {
	switch e.Kind {
	case KnowledgeKindExperience, KnowledgeKindRule, KnowledgeKindSkill:
	default:
		return fmt.Errorf("unknown knowledge kind %q (want experience, rule or skill)", e.Kind)
	}
	switch e.Scope {
	case KnowledgeScopeProject:
		if e.ProjectID == "" {
			return errors.New("project-scoped knowledge requires a projectId")
		}
	case KnowledgeScopeHost, KnowledgeScopeGlobal:
		if e.ProjectID != "" {
			return errors.New("only project-scoped knowledge may carry a projectId")
		}
	default:
		return fmt.Errorf("unknown knowledge scope %q (want project, host or global)", e.Scope)
	}
	if e.Key == "" {
		return errors.New("knowledge key is required")
	}
	if utf8.RuneCountInString(e.Key) > MaxKnowledgeKeyChars {
		return fmt.Errorf("knowledge key exceeds %d characters", MaxKnowledgeKeyChars)
	}
	if e.Title == "" {
		return errors.New("knowledge title is required")
	}
	if utf8.RuneCountInString(e.Title) > MaxKnowledgeTitleChars {
		return fmt.Errorf("knowledge title exceeds %d characters", MaxKnowledgeTitleChars)
	}
	if utf8.RuneCountInString(e.Summary) > MaxKnowledgeSummaryChars {
		return fmt.Errorf("knowledge summary exceeds %d characters", MaxKnowledgeSummaryChars)
	}
	if len(e.Tags) > MaxKnowledgeTags {
		return fmt.Errorf("knowledge entry has more than %d tags", MaxKnowledgeTags)
	}
	for _, t := range e.Tags {
		if utf8.RuneCountInString(t) > MaxKnowledgeTagChars {
			return fmt.Errorf("knowledge tag %q exceeds %d characters", t, MaxKnowledgeTagChars)
		}
	}
	if e.Deleted {
		return nil
	}
	if e.Body == "" {
		return errors.New("knowledge body is required")
	}
	if utf8.RuneCountInString(e.Body) > MaxKnowledgeBodyChars {
		return fmt.Errorf("knowledge body exceeds %d characters", MaxKnowledgeBodyChars)
	}
	return nil
}

func firstLineSummary(body string, maxRunes int) string {
	line := strings.TrimSpace(body)
	if i := strings.IndexAny(line, "\r\n"); i >= 0 {
		line = strings.TrimSpace(line[:i])
	}
	line = strings.TrimLeft(line, "#-*• ")
	line = strings.TrimSpace(line)
	if utf8.RuneCountInString(line) <= maxRunes {
		return line
	}
	runes := []rune(line)
	return strings.TrimSpace(string(runes[:maxRunes-1])) + "…"
}

// KnowledgeListRequest filters lightweight knowledge summaries.
type KnowledgeListRequest struct {
	Kind           string `json:"kind,omitempty"`
	Scope          string `json:"scope,omitempty"`
	ProjectID      string `json:"projectId,omitempty"`
	Query          string `json:"query,omitempty"`
	Tag            string `json:"tag,omitempty"`
	IncludeDeleted bool   `json:"includeDeleted,omitempty"`
}

// KnowledgeListResponse returns lightweight summaries matching the filter.
type KnowledgeListResponse struct {
	Entries []KnowledgeSummary `json:"entries"`
}

// KnowledgeGetRequest fetches one entry by ID or by (Kind, Scope, ProjectID, Key).
type KnowledgeGetRequest struct {
	ID        string `json:"id,omitempty"`
	Kind      string `json:"kind,omitempty"`
	Scope     string `json:"scope,omitempty"`
	ProjectID string `json:"projectId,omitempty"`
	Key       string `json:"key,omitempty"`
}

// KnowledgeGetResponse returns the requested knowledge entry.
type KnowledgeGetResponse struct {
	Entry KnowledgeEntry `json:"entry"`
}

// KnowledgeSetRequest creates or updates a knowledge entry under optimistic concurrency control.
// ExpectedVersion == 0 requires creating a new entry; ExpectedVersion > 0 requires the stored version to match.
type KnowledgeSetRequest struct {
	Entry           KnowledgeEntry `json:"entry"`
	ExpectedVersion *int           `json:"expectedVersion,omitempty"`
}

// KnowledgeSetResponse returns the stored knowledge entry with its incremented version.
type KnowledgeSetResponse struct {
	Entry KnowledgeEntry `json:"entry"`
}

// KnowledgeDeleteRequest tombstones a knowledge entry under optional optimistic concurrency control.
type KnowledgeDeleteRequest struct {
	ID              string `json:"id,omitempty"`
	Kind            string `json:"kind,omitempty"`
	Scope           string `json:"scope,omitempty"`
	ProjectID       string `json:"projectId,omitempty"`
	Key             string `json:"key,omitempty"`
	ExpectedVersion *int   `json:"expectedVersion,omitempty"`
}

// KnowledgeDeleteResponse reports the tombstone version after deletion.
type KnowledgeDeleteResponse struct {
	Deleted bool `json:"deleted"`
	Version int  `json:"version"`
}
