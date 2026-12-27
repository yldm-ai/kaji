//go:build !js

package server

import (
	"cmp"
	"encoding/json"
	"maps"

	"github.com/yldm-ai/kaji/packages/daemon/session/autoreview"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// maxAskedText bounds one text of a request in an event, and maxAskedInput all of its input: a file to write can have any size.
	maxAskedText  = 8000
	maxAskedInput = 32000
)

// asked prepares the texts of requests for the events: secrets are masked, and what is too long is cut.
type asked struct {
	redact func(string) string
	cut    bool
}

func (d *Daemon) asked(snap protocol.SessionSnapshot) *asked {
	red := d.secretRedactor(snap.WorkspaceID)
	return &asked{redact: func(s string) string { return redactDiagnostic(red.Redact(s)) }}
}

func (a *asked) text(s string) string {
	s = a.redact(s)
	if len(s) <= maxAskedText {
		return s
	}
	if r := []rune(s); len(r) > maxAskedText {
		a.cut = true
		return string(r[:maxAskedText]) + "…"
	}
	return s
}

func (a *asked) value(v any) any {
	switch v := v.(type) {
	case string:
		return a.text(v)
	case map[string]any:
		out := make(map[string]any, len(v))
		for k, e := range v {
			out[k] = a.value(e)
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, e := range v {
			out[i] = a.value(e)
		}
		return out
	}
	return v
}

// permissionAsked is the whole of a permission request, and reports whether it is destructive.
func (d *Daemon) permissionAsked(snap protocol.SessionSnapshot, p protocol.SessionPermissionRequest) (*protocol.ControlRequest, bool) {
	a := d.asked(snap)
	out := &protocol.ControlRequest{Tool: cmp.Or(p.ToolName, "unknown"), Description: a.text(cmp.Or(p.Description, p.Title)), Command: a.text(p.Command), File: a.text(p.FilePath), Directory: snap.Cwd}
	if p.AutoReview != nil {
		out.Reason = a.text(p.AutoReview.Reason)
	}
	reason, destructive := autoreview.Destructive(p, snap.Cwd)
	if destructive && out.Reason == "" {
		out.Reason = reason
	}
	input := maps.Clone(p.Input)
	maps.DeleteFunc(input, func(_ string, v any) bool {
		s, ok := v.(string)
		return ok && s != "" && (s == p.Command || s == p.FilePath || s == p.Description)
	})
	if len(input) > 0 {
		out.Input, _ = a.value(input).(map[string]any)
		if b, err := json.Marshal(out.Input); err != nil || len(b) > maxAskedInput {
			out.Input, a.cut = nil, true
		}
	}
	out.Shortened = a.cut
	return out, destructive
}

// questionAsked is the whole of a form of questions or a plan.
func (d *Daemon) questionAsked(snap protocol.SessionSnapshot, q protocol.SessionQuestionRequest) *protocol.ControlRequest {
	a := d.asked(snap)
	out := &protocol.ControlRequest{Directory: snap.Cwd}
	if q.Kind == "plan" {
		out.Plan = a.text(cmp.Or(q.PlanText, q.Title, "a plan"))
	}
	for _, item := range q.Questions {
		item.Header, item.Question = a.text(item.Header), a.text(item.Question)
		options := make([]protocol.SessionQuestionOption, len(item.Options))
		for i, o := range item.Options {
			options[i] = protocol.SessionQuestionOption{Label: a.text(o.Label), Description: a.text(o.Description)}
		}
		item.Options = options
		out.Questions = append(out.Questions, item)
	}
	out.Shortened = a.cut
	return out
}
