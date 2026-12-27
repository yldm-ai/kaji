//go:build !js

package providers

import (
	"reflect"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestClaudeFindsTheAnswersOfAForm(t *testing.T) {
	items := []protocol.SessionQuestionItem{{Header: "Database", Question: "Which database?"}, {Question: "Which port?"}}
	for _, c := range []struct {
		name  string
		given map[string]string
		want  map[string]string
		notes map[string]any
	}{
		{"by header", map[string]string{"Database": "SQLite", "Which port?": "80"}, map[string]string{"Which database?": "SQLite", "Which port?": "80"}, nil},
		{"by question", map[string]string{"Which database?": "SQLite"}, map[string]string{"Which database?": "SQLite"}, nil},
		{"with a note", map[string]string{"Database": "SQLite", protocol.QuestionNotes: "for now"}, map[string]string{"Which database?": "SQLite"}, map[string]any{"Which database?": map[string]any{"notes": "for now"}}},
		{"only a note", map[string]string{protocol.QuestionNotes: "you choose"}, map[string]string{"Which database?": "you choose"}, nil},
		{"declined", nil, map[string]string{}, nil},
	} {
		if got, notes := claudeAnswers(items, c.given); !reflect.DeepEqual(got, c.want) || !reflect.DeepEqual(notes, c.notes) {
			t.Errorf("%s: %v %v, want %v %v", c.name, got, notes, c.want, c.notes)
		}
	}
}
