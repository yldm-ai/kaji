package protocol

import (
	"cmp"
	"slices"
	"time"
)

// The automations of a host share a budget for each day: what its schedules, workflows, boards, bots and brain start by themselves. What the user starts or asks for counts as the user's own work and is neither counted nor held.

// LabelAutomation names what started the work that a session does now without the user, one of the Automation* values below. Sessions that it starts inherit it, and a message of the user takes it away.
const LabelAutomation = "kaji.automation"

// Values of LabelAutomation and SendSessionMessageRequest.Automation.
const (
	AutomationBySchedule = "schedule"
	// AutomationByWorkflow is a workflow run that a time, a webhook or an event started.
	AutomationByWorkflow = "workflow"
	AutomationByBoard    = "board"
	AutomationByBot      = "bot"
	// AutomationByBrain is a session that the brain of the control center started.
	AutomationByBrain = "brain"
	// AutomationByHand is a prompt that looks like one of an automation and that the user asked for, such as a schedule run started by hand.
	AutomationByHand = "hand"
)

// AutomationBudget is the kind of the AutomationAttentionEvent that tells of the used-up budget of the day.
const AutomationBudget = "budget"

// AutomationSpend is what the automations of a host spent on its current day.
type AutomationSpend struct {
	// Day is the date where the host is, as 2006-01-02.
	Day string `json:"day"`
	// LimitUSD is DaemonConfig.AutomationDailyMaxCostUSD, 0 without a limit.
	LimitUSD float64 `json:"limitUsd,omitempty"`
	SpentUSD float64 `json:"spentUsd"`
	// By splits SpentUSD by what started the work, as LabelAutomation names it.
	By map[string]float64 `json:"by,omitempty"`
	// Turns counts the turns that ended today.
	Turns int `json:"turns,omitempty"`
	// Unpriced are those of Turns whose cost is not known, or not in full, by provider and model. SpentUSD leaves out what is not known.
	Unpriced []UnpricedTurns `json:"unpriced,omitempty"`
	// StoppedUntil is when automations go on, set while the budget is used up.
	StoppedUntil *time.Time `json:"stoppedUntil,omitempty"`
}

// UnpricedTurns counts turns of a model whose cost is not known.
type UnpricedTurns struct {
	Provider string `json:"provider"`
	Model    string `json:"model,omitempty"`
	Turns    int    `json:"turns"`
}

// UnpricedTurns is how many turns of today have an unknown cost.
func (s AutomationSpend) UnpricedTurns() int {
	n := 0
	for _, u := range s.Unpriced {
		n += u.Turns
	}
	return n
}

// UnpricedProviders lists the providers of Unpriced, the one with the most turns first.
func (s AutomationSpend) UnpricedProviders() []string {
	turns := map[string]int{}
	var ids []string
	for _, u := range s.Unpriced {
		if turns[u.Provider] == 0 {
			ids = append(ids, u.Provider)
		}
		turns[u.Provider] += u.Turns
	}
	slices.SortStableFunc(ids, func(a, b string) int { return cmp.Compare(turns[b], turns[a]) })
	return ids
}

// DayEnd is when the day of t ends in t's time zone. A day that is changed to or from summer time is shorter or longer than 24 hours, and in some zones the change takes midnight away.
func DayEnd(t time.Time) time.Time {
	y, m, d := t.Date()
	end := time.Date(y, m, d+1, 0, 0, 0, 0, t.Location())
	for end.Day() == d {
		end = end.Add(15 * time.Minute)
	}
	return end
}
