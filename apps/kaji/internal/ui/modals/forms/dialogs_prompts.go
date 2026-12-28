package forms

import (
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Saved prompt dialogs: the form sheet that collects a prompt's fields before it is inserted or run, the editor of the daemon's prompts, and the confirmation before one is deleted or reset.

// PromptFieldChoices are the choices of a select field, with an empty one unless the field is required.
func PromptFieldChoices(f protocol.PromptField) []ui.Option[string] {
	opts := make([]ui.Option[string], 0, len(f.Options)+1)
	if !f.Required {
		opts = append(opts, ui.Option[string]{Value: "", Label: "—"})
	}
	for _, o := range f.Options {
		opts = append(opts, ui.Option[string]{Value: o, Label: o})
	}
	return opts
}

// PromptDate is the day in the value of a date field.
func PromptDate(value string) base.DateValue {
	day, err := time.ParseInLocation(time.DateOnly, value, time.Local)
	if err != nil {
		return base.DateValue{}
	}
	return base.DateValue{Start: day}
}

// PromptDay is the value of a date field for a chosen day, "" for none.
func PromptDay(day base.DateValue) string {
	if day.Start.IsZero() {
		return ""
	}
	return day.Start.Format(time.DateOnly)
}

// PromptDateDefaults are the defaults a date field can start with: none, the day the prompt is used on, or the day it has from a file.
func PromptDateDefaults(cx *core.Scope, f protocol.PromptField) []ui.Option[string] {
	opts := []ui.Option[string]{{Value: "", Label: locales.SavedPromptDefaultNone(cx)}, {Value: protocol.PromptDateToday, Label: locales.ChatDayToday(cx)}}
	if f.Default != "" && f.Default != protocol.PromptDateToday {
		opts = append(opts, ui.Option[string]{Value: f.Default, Label: f.Default})
	}
	return opts
}

// SetPromptFieldType gives a field another type. A default does not outlive a change between types that write it differently.
func SetPromptFieldType(f *protocol.PromptField, t protocol.PromptFieldType) {
	own := func(t protocol.PromptFieldType) bool {
		return t == protocol.PromptFieldDate || t == protocol.PromptFieldFile || t == protocol.PromptFieldImage
	}
	if f.Type != t && (own(f.Type) || own(t)) {
		f.Default = ""
	}
	f.Type = t
}

// PromptEditorRow is one field of the prompt being edited, keyed so its inputs keep their focus while it changes.
type PromptEditorRow struct {
	Key   string
	Field protocol.PromptField
}

// SplitChoices reads the choices of a select field from the line they are typed in.
func SplitChoices(line string) []string {
	var opts []string
	for _, o := range strings.Split(line, ",") {
		if o = strings.TrimSpace(o); o != "" {
			opts = append(opts, o)
		}
	}
	return opts
}
