package reviewdata

import (
	jsonv2 "github.com/go-json-experiment/json"
	"github.com/go-json-experiment/json/jsontext"
	jsonv1 "github.com/go-json-experiment/json/v1"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// ToolEdit is the text of an edit before and after; a written file is new as a whole. ok is false for a call that shows neither.
func ToolEdit(d *protocol.ToolCallDetail) (before, after string, ok bool) {
	switch {
	case d == nil:
		return "", "", false
	case d.OldString != "" || d.NewString != "":
		return d.OldString, d.NewString, true
	case d.Type == protocol.ToolDetailWrite && d.Content != "":
		return "", d.Content, true
	}
	return "", "", false
}

// BesidesEdit is what a call that ToolEdit shows left otherwise.
func BesidesEdit(d *protocol.ToolCallDetail) string {
	if _, _, ok := ToolEdit(d); !ok {
		return ToolOutput(d)
	}
	rest := *d
	rest.OldString, rest.NewString, rest.Content, rest.RawInput = "", "", "", nil
	return ToolOutput(&rest)
}

// ToolInput is what a tool was given, for one that shows nothing else.
func ToolInput(d *protocol.ToolCallDetail) string {
	if len(d.RawInput) == 0 {
		return ""
	}
	b, err := jsonv2.Marshal(d.RawInput, jsonv1.DefaultOptionsV1(), jsontext.EscapeForHTML(false), jsontext.WithIndent("  "))
	if err != nil {
		return ""
	}
	return string(b)
}
