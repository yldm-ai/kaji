package protocol

import (
	"strings"
	"testing"
)

func TestBrainConfigIsChecked(t *testing.T) {
	for wrong, c := range map[string]BrainConfig{
		"":            {Enabled: true, Interval: "1m", Repos: []string{"acme/app"}, Merge: true, MaxWorkers: 5},
		"interval":    {Interval: "5s"},
		"max_workers": {MaxWorkers: MaxBrainWorkers + 1},
		"repos":       {Repos: []string{"https://github.com/acme/app"}},
		"merge":       {Merge: true},
	} {
		if err := c.Validate(); (err == nil) != (wrong == "") || err != nil && !strings.Contains(err.Error(), "control_center.brain."+wrong) {
			t.Errorf("%+v: %v", c, err)
		}
	}
	var c BrainConfig
	if every, err := c.Every(); err != nil || every != DefaultBrainInterval || c.Workers() != DefaultBrainWorkers || c.Covers("acme/app") {
		t.Errorf("without a setting: every %s, %d workers, %v", every, c.Workers(), err)
	}
}

// What a session of the brain starts is no card of the task board either, at any depth.
func TestHelpersOfTheBrainAreItsOwn(t *testing.T) {
	plain := TaskBySessionOf(SessionSnapshot{ID: "se-1"})
	if plain.Kind != TaskBySession || plain.SessionID != "se-1" {
		t.Errorf("another session: %+v", plain)
	}
	by := TaskDispatcher{Kind: TaskByBrain}
	for range 2 {
		if by = TaskBySessionOf(SessionSnapshot{ID: "se-2", Labels: map[string]string{LabelDispatchedBy: by.Label()}}); by.Kind != TaskByBrain || by.SessionID != "se-2" {
			t.Errorf("a helper: %+v", by)
		}
	}
}
