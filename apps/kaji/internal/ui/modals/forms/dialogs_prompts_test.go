package forms

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/base"
)

// TestPromptDateIsACalendarDay: a calendar marks a day only when it is the same midnight in UTC, whatever the time zone of the computer.
func TestPromptDateIsACalendarDay(t *testing.T) {
	day := PromptDate("2026-12-28")
	if want := base.NewDate(2026, time.December, 28, base.TimeOfDay{}); day.Start != want {
		t.Fatalf("day = %v, want %v", day.Start, want)
	}
	if got := PromptDay(day); got != "2026-12-28" {
		t.Fatalf("value = %q", got)
	}
	if PromptDate("").IsSet() || PromptDay(base.DateValue{}) != "" {
		t.Fatal("no day has a value")
	}
}
