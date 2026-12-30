//go:build !js

package session

import (
	"strings"

	"github.com/yldm-ai/kaji/packages/daemon/system/secrets"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// SecretSource supplies the values a provider process gets in its environment, which are a workspace's secrets, and the redactor that masks what a session can come across in everything its turn records (Amp's secret redaction).
type SecretSource interface {
	SecretEnv(workspaceID string) map[string]string
	SecretRedactor(snap protocol.SessionSnapshot) *secrets.Redactor
}

// SetSecretSource installs the secrets sessions get and have masked; without one sessions get none.
func (m *Manager) SetSecretSource(src SecretSource) { m.secrets.Store(&src) }

func (m *Manager) secretSource() SecretSource {
	if p := m.secrets.Load(); p != nil {
		return *p
	}
	return nil
}

// redactorFor is the redactor of the secrets that a session can come across, nil when there are none.
func (m *Manager) redactorFor(snap protocol.SessionSnapshot) *secrets.Redactor {
	if src := m.secretSource(); src != nil {
		return src.SecretRedactor(snap)
	}
	return nil
}

// withSecretEnv layers the workspace's secrets over the session's configured environment: a configured variable cannot override a secret of the same name.
func (m *Manager) withSecretEnv(workspaceID string, configured map[string]string) map[string]string {
	src := m.secretSource()
	if src == nil {
		return configured
	}
	sec := src.SecretEnv(workspaceID)
	if len(sec) == 0 {
		return configured
	}
	out := make(map[string]string, len(configured)+len(sec))
	for k, v := range configured {
		out[k] = v
	}
	for k, v := range sec {
		out[k] = v
	}
	return out
}

// reasoning and assistant are the sink's streams over the turn's reasoning and reply text, created on first use.
func (s *managerSink) reasoning() *secrets.Stream {
	if s.reasoningStream == nil {
		s.reasoningStream = s.red.NewStream()
	}
	return s.reasoningStream
}

func (s *managerSink) assistant() *secrets.Stream {
	if s.assistantStream == nil {
		s.assistantStream = s.red.NewStream()
	}
	return s.assistantStream
}

// flushStreamsLocked writes the reasoning and reply text the streams held back, and passes everything on, at a tool call and when the turn ends.
func (s *managerSink) flushStreamsLocked() {
	s.flushSecretBuffersLocked()
	s.passOnTextLocked(true)
}

func (s *managerSink) flushSecretBuffersLocked() {
	if s.reasoningStream != nil {
		s.appendReasoningLocked(s.reasoningStream.Flush())
	}
	if s.assistantStream != nil {
		s.appendAssistantLocked(s.assistantStream.Flush())
	}
}

func maskTodos(red *secrets.Redactor, todos []protocol.TodoItem) []protocol.TodoItem {
	if red == nil || len(todos) == 0 {
		return todos
	}
	out := make([]protocol.TodoItem, len(todos))
	for i, t := range todos {
		t.Content = red.Redact(t.Content)
		out[i] = t
	}
	return out
}

// redactPermission masks secrets in a permission request's texts and tool input.
func (s *managerSink) redactPermission(req protocol.SessionPermissionRequest) protocol.SessionPermissionRequest {
	if s == nil || s.red == nil {
		return req
	}
	req.ToolName = s.red.Redact(req.ToolName)
	req.Title = s.red.Redact(req.Title)
	req.Description = s.red.Redact(req.Description)
	req.Command = s.red.Redact(req.Command)
	req.FilePath = s.red.Redact(req.FilePath)
	req.Input = s.red.RedactMap(req.Input)
	return req
}

// maxCallName is how many bytes of a call's name are kept when its command says the rest.
const maxCallName = 1000

// callName is the name a call is recorded under. Agents that speak ACP name a call by its title, which can be the whole command, so it is masked like the command. A long one is cut after that, since half a secret would not be recognized; detail is masked already.
func callName(red *secrets.Redactor, name string, detail *protocol.ToolCallDetail) string {
	return shortCallName(red.Redact(name), detail)
}

// shortCallName cuts a masked name that repeats a long command, which would otherwise be stored, sent and drawn twice.
func shortCallName(name string, detail *protocol.ToolCallDetail) string {
	if len(name) <= maxCallName || detail == nil || detail.Command == "" {
		return name
	}
	if !strings.Contains(detail.Command, strings.Trim(name, "` \n")) && !strings.Contains(name, detail.Command) {
		return name
	}
	return strings.ToValidUTF8(name[:maxCallName], "") + "…"
}

// maskItem masks what an agent's own record or a subagent says in item.
func maskItem(red *secrets.Redactor, item protocol.TimelineItem) protocol.TimelineItem {
	if red != nil {
		item.Text, item.Title = red.Redact(item.Text), red.Redact(item.Title)
		item.Detail = red.RedactDetail(item.Detail)
		item.Todos = maskTodos(red, item.Todos)
	}
	item.ToolName = callName(red, item.ToolName, item.Detail)
	return item
}

// maskHistory masks an agent's record of a conversation as if its turns had run here; what the user wrote stays as it is.
func maskHistory(red *secrets.Redactor, items []protocol.TimelineItem) []protocol.TimelineItem {
	for i, item := range items {
		if item.Type != protocol.TimelineUserMessage {
			items[i] = maskItem(red, item)
		}
	}
	return items
}
