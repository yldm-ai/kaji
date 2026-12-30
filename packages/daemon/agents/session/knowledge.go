//go:build !js

package session

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

var knowledgeIndexEnd = regexp.MustCompile(`(?i)</(\s*kaji-knowledge-index)`)

// knowledgeIndexFor returns a bounded lightweight index block of knowledge entries (experiences, rules and skills)
// applicable to req's project and host. Only metadata (id, kind, scope, key, version, title, summary, tags) is
// included; full entry bodies are never injected and are fetched on demand via knowledge_get.
func (m *Manager) knowledgeIndexFor(req protocol.CreateSessionRequest) (string, error) {
	projectID := ""
	if req.WorkspaceID != "" {
		ws, _, err := m.store.GetWorkspace(req.WorkspaceID)
		if err != nil {
			return "", err
		}
		projectID = ws.ProjectID
	}
	entries, err := m.store.ListKnowledge(protocol.KnowledgeListRequest{ProjectID: projectID})
	if err != nil || len(entries) == 0 {
		return "", err
	}
	applicable := make([]protocol.KnowledgeSummary, 0, len(entries))
	for _, e := range entries {
		if e.Applies(projectID) {
			applicable = append(applicable, e)
		}
	}
	if len(applicable) == 0 {
		return "", nil
	}
	maxBytes := m.limitConfig().KnowledgeIndexMaxBytes
	if maxBytes <= 0 {
		maxBytes = protocol.DefaultKnowledgeIndexMaxBytes
	}
	return buildKnowledgeIndexBlock(applicable, maxBytes), nil
}

// buildKnowledgeIndexBlock formats lightweight metadata lines within maxBytes.
func buildKnowledgeIndexBlock(entries []protocol.KnowledgeSummary, maxBytes int) string {
	if len(entries) == 0 {
		return ""
	}
	if maxBytes <= 0 {
		maxBytes = protocol.DefaultKnowledgeIndexMaxBytes
	}
	const (
		header = "<kaji-knowledge-index>\nReference knowledge index (experiences, rules, skills). Full bodies are omitted; call knowledge_get with id or key when relevant, and pass expectedVersion when updating with knowledge_set or knowledge_delete.\n"
		footer = "</kaji-knowledge-index>"
	)
	var b strings.Builder
	b.WriteString(header)
	included := 0
	// Reserve room for the overflow notice and closing tag.
	const overflowReserve = 96
	for i, e := range entries {
		line := formatKnowledgeIndexLine(e)
		remaining := len(entries) - i - 1
		need := len(line) + len(footer)
		if remaining > 0 {
			need += overflowReserve
		}
		if b.Len()+need > maxBytes {
			if included == 0 {
				// Always include at least a truncated summary of the first entry if maxBytes is very small.
				avail := maxBytes - b.Len() - len(footer) - overflowReserve
				if avail > 16 && len(line) > avail {
					line = strings.ToValidUTF8(line[:avail-2], "") + "…\n"
					b.WriteString(line)
					included++
				}
			}
			break
		}
		b.WriteString(line)
		included++
	}
	if omitted := len(entries) - included; omitted > 0 {
		fmt.Fprintf(&b, "...and %d more entries (use knowledge_list to browse).\n", omitted)
	}
	b.WriteString(footer)
	return b.String()
}

func formatKnowledgeIndexLine(e protocol.KnowledgeSummary) string {
	sanitize := func(s string) string {
		s = strings.ReplaceAll(s, "\r", " ")
		s = strings.ReplaceAll(s, "\n", " ")
		return knowledgeIndexEnd.ReplaceAllString(strings.TrimSpace(s), "&lt;/$1")
	}
	var b strings.Builder
	fmt.Fprintf(&b, "- [%s/%s] %s (id=%s v%d): %s", sanitize(e.Kind), sanitize(e.Scope), sanitize(e.Key), sanitize(e.ID), e.Version, sanitize(e.Title))
	if sum := sanitize(e.Summary); sum != "" && !strings.EqualFold(sum, sanitize(e.Title)) {
		b.WriteString(" — ")
		b.WriteString(sum)
	}
	if len(e.Tags) > 0 {
		b.WriteString(" [")
		for i, tag := range e.Tags {
			if i > 0 {
				b.WriteString(", ")
			}
			b.WriteString(sanitize(tag))
		}
		b.WriteByte(']')
	}
	b.WriteByte('\n')
	return b.String()
}

// RedactForSession masks known workspace secrets from text for the caller session.
func (m *Manager) RedactForSession(sessionID, text string) string {
	if text == "" {
		return ""
	}
	snap, ok := m.Get(sessionID)
	if !ok {
		return text
	}
	return m.redactorFor(snap).Redact(text)
}
