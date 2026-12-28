//go:build !js

package providers

import (
	"context"
	"reflect"
	"testing"
	"testing/synctest"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// An extension of Pi can guard a command with a choice. The user sees all choices and picks one, and without a pick nothing is granted.
func TestPiShowsItsChoices(t *testing.T) {
	const text = "Dangerous command\n\nrm -r build"
	options := []any{"Allow for the session", "Allow once", map[string]any{"label": "Deny", "description": "Keep it"}}
	pick := func(answer string, approved bool) func(context.Context, protocol.SessionQuestionRequest) (protocol.QuestionAnswerRequest, error) {
		return func(_ context.Context, q protocol.SessionQuestionRequest) (protocol.QuestionAnswerRequest, error) {
			want := []protocol.SessionQuestionOption{{Label: "Allow for the session"}, {Label: "Allow once"}, {Label: "Deny", Description: "Keep it"}}
			if q.Kind != "question" || q.Open || len(q.Questions) != 1 || q.Questions[0].Question != text || !q.Questions[0].OptionsOnly || !reflect.DeepEqual(q.Questions[0].Options, want) {
				t.Errorf("asked %+v", q)
			}
			return protocol.QuestionAnswerRequest{Approved: approved, Answers: map[string]string{text: answer}}, nil
		}
	}
	waits := func(ctx context.Context, _ protocol.SessionQuestionRequest) (protocol.QuestionAnswerRequest, error) {
		<-ctx.Done()
		return protocol.QuestionAnswerRequest{}, ctx.Err()
	}
	for _, c := range []struct {
		name    string
		ask     func(context.Context, protocol.SessionQuestionRequest) (protocol.QuestionAnswerRequest, error)
		options []any
		want    any
	}{
		{"the second one", pick("Allow once", true), options, "Allow once"},
		{"the last one", pick("Deny", true), options, "Deny"},
		{"dismissed", pick("", false), options, nil},
		{"no pick", pick("", true), options, nil},
		{"own words", pick("Allow all", true), options, nil},
		{"nobody answers in time", waits, options, nil},
		{"nobody to ask", nil, options, nil},
		{"no choices", waits, nil, nil},
		{"a choice without a name", waits, []any{"Allow", 7.0}, nil},
	} {
		var got map[string]any
		(&PiRPCProvider{}).handleExtensionUIRequest(t.Context(), map[string]any{"id": "1", "method": "select", "title": "Dangerous command", "message": "rm -r build", "options": c.options, "timeout": 50.0}, TurnRequest{
			AskQuestion: c.ask,
			AskPermission: func(context.Context, protocol.SessionPermissionRequest) (protocol.PermissionDecision, error) {
				return protocol.PermissionAllowOnce, nil
			},
		}, func(v any) error { got, _ = v.(map[string]any); return nil })
		if got["value"] != c.want || (got["cancelled"] == true) != (c.want == nil) || got["confirmed"] != nil {
			t.Errorf("%s: Pi hears %v, want %v", c.name, got, c.want)
		}
	}
}

func TestPiGoesOnWithoutAnAnswer(t *testing.T) {
	var got map[string]any
	start := time.Now()
	(&PiRPCProvider{}).handleExtensionUIRequest(t.Context(), map[string]any{"id": "1", "method": "confirm", "title": "Bash", "timeout": 50.0}, TurnRequest{
		AskPermission: func(ctx context.Context, _ protocol.SessionPermissionRequest) (protocol.PermissionDecision, error) {
			<-ctx.Done()
			return protocol.PermissionDeny, ctx.Err()
		},
	}, func(v any) error { got, _ = v.(map[string]any); return nil })
	if got["cancelled"] != true || time.Since(start) > 10*time.Second {
		t.Errorf("Pi hears %v after %s", got, time.Since(start))
	}
}

// Nobody sits in front of a session in full access that a schedule started. A choice waits for a while there, and the work goes on without it. In every other mode it waits as a permission does.
func TestAChoiceNobodyMakes(t *testing.T) {
	for mode, want := range map[string]time.Duration{protocol.SessionModeFullAccess: piChoiceWait, protocol.SessionModeDefault: 24 * time.Hour} {
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 24*time.Hour)
			defer cancel()
			var got map[string]any
			start := time.Now()
			(&PiRPCProvider{}).handleExtensionUIRequest(ctx, map[string]any{"id": "1", "method": "select", "title": "Which one?", "options": []any{"Allow", "Deny"}}, TurnRequest{
				Mode: mode,
				AskQuestion: func(ctx context.Context, _ protocol.SessionQuestionRequest) (protocol.QuestionAnswerRequest, error) {
					<-ctx.Done()
					return protocol.QuestionAnswerRequest{}, ctx.Err()
				},
			}, func(v any) error { got, _ = v.(map[string]any); return nil })
			if got["cancelled"] != true || got["value"] != nil || time.Since(start) != want {
				t.Errorf("%s: Pi hears %v after %s, want none after %s", mode, got, time.Since(start), want)
			}
		})
	}
}

// The whole turn of a Pi in full access ends when nobody answers.
func TestPiTurnGoesOnWithoutAChoice(t *testing.T) {
	bin := writeHelperWrapper(t, "pi")
	p := NewPiRPCProvider(PiRPCProviderSpec{ID: "pi", Label: "Pi", Command: bin, Args: []string{"--mode", "rpc"}}, protocol.ProviderUserConf{BinaryPath: bin})
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	asked := false
	sink := newRecordingSink()
	_, err := p.RunTurn(ctx, TurnRequest{
		Cwd: t.TempDir(), Prompt: "let me choose", Mode: protocol.SessionModeFullAccess,
		AskPermission: func(context.Context, protocol.SessionPermissionRequest) (protocol.PermissionDecision, error) {
			return protocol.PermissionAllowOnce, nil
		},
		AskQuestion: func(ctx context.Context, _ protocol.SessionQuestionRequest) (protocol.QuestionAnswerRequest, error) {
			asked = true
			<-ctx.Done()
			return protocol.QuestionAnswerRequest{}, ctx.Err()
		},
	}, sink)
	if err != nil || !asked || sink.assistant != "picked <nil>, cancelled true" {
		t.Errorf("asked %v, answer %q, %v", asked, sink.assistant, err)
	}
}
