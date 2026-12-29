package protocol

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// Goal mode keeps a session working toward an objective across turns: after each turn the daemon reads the session's verdict and, unless the goal is met, blocked or out of budget, sends the next goal turn itself (Cindy goal mode, apps/desktop/src/main/goal-host).
const (
	MsgSessionGoalSetReq     = "session.goal.set.request"
	MsgSessionGoalSetResp    = "session.goal.set.response"
	MsgSessionGoalUpdateReq  = "session.goal.update.request"
	MsgSessionGoalUpdateResp = "session.goal.update.response"
	MsgSessionGoalClearReq   = "session.goal.clear.request"
	MsgSessionGoalClearResp  = "session.goal.clear.response"
)

// Goal states.
const (
	// GoalActive keeps sending goal turns.
	GoalActive = "active"
	// GoalPaused stops after the user paused or stopped the session, or after too many turns without progress; resuming continues the goal.
	GoalPaused = "paused"
	// GoalBlocked stops because the session reported it needs a person, or a goal turn failed.
	GoalBlocked = "blocked"
	// GoalComplete is the session's verified completion; the goal is removed once the completion divider is recorded.
	GoalComplete = "complete"
	// GoalBudgetLimited stops at the goal's turn or token limit; raising the limit lets it resume.
	GoalBudgetLimited = "budgetLimited"
	// GoalUsageLimited waits for the account usage limit to reset and continues with the session's usage-limit continuation.
	GoalUsageLimited = "usageLimited"
)

// Verdicts a session ends a goal turn with.
const (
	GoalVerdictComplete = "complete"
	GoalVerdictContinue = "continue"
	GoalVerdictBlocked  = "blocked"
)

// Upper bounds of the optional goal guard rails.
const (
	MaxGoalTurns           = 1000
	MaxGoalNoProgressLimit = 100
	MaxGoalObjectiveRunes  = 4000
)

// SessionGoal is the objective a session keeps working toward and the controller's bookkeeping for it.
type SessionGoal struct {
	Objective string    `json:"objective"`
	Status    string    `json:"status"`
	StartedAt time.Time `json:"startedAt"`
	// Turns counts the goal turns sent so far, the running one included; messages the user sends during the goal do not count.
	Turns int `json:"turns"`
	// TokensUsed sums the input and output tokens of the goal turns, without the input read from the cache.
	TokensUsed int `json:"tokensUsed,omitempty"`
	// NoProgressStreak counts consecutive goal turns without a tool call or a valid verdict.
	NoProgressStreak int `json:"noProgressStreak,omitempty"`
	// MaxTurns, BudgetTokens and NoProgressLimit are the optional guard rails; zero means no limit.
	MaxTurns        int `json:"maxTurns,omitempty"`
	BudgetTokens    int `json:"budgetTokens,omitempty"`
	NoProgressLimit int `json:"noProgressLimit,omitempty"`
	// LastReason is the reason of the last verdict or guard rail, shown on the goal chip and repeated in the next goal turn.
	LastReason string `json:"lastReason,omitempty"`
	// ResetAt is when the account usage limit of a usageLimited goal resets, when known.
	ResetAt *time.Time `json:"resetAt,omitempty"`
	// RunID is the goal turn running now; a turn with another ID is the user's and is not judged as a goal turn.
	RunID string `json:"runId,omitempty"`
	// Check is the command that has to exit with 0 before the daemon accepts that the goal is complete; empty takes the session's word.
	Check string `json:"check,omitempty"`
	// CheckFailures counts the failed checks since a person last took part, and CheckOutput is the end of what the last failed one printed.
	CheckFailures int    `json:"checkFailures,omitempty"`
	CheckOutput   string `json:"checkOutput,omitempty"`
}

// Spent reports whether the goal's turn or token limit leaves no room for another turn.
func (g SessionGoal) Spent() bool {
	return (g.MaxTurns > 0 && g.Turns >= g.MaxTurns) || (g.BudgetTokens > 0 && g.TokensUsed >= g.BudgetTokens)
}

// TimelineGoal details a goal timeline row: the goal turn a TimelineGoalTurn row starts, or the summary a TimelineGoalAchieved divider records.
type TimelineGoal struct {
	Objective string `json:"objective,omitempty"`
	// Turn is the number of the goal turn a TimelineGoalTurn row starts; Turns is how many goal turns a TimelineGoalAchieved goal took.
	Turn       int    `json:"turn,omitempty"`
	MaxTurns   int    `json:"maxTurns,omitempty"`
	Turns      int    `json:"turns,omitempty"`
	TokensUsed int    `json:"tokensUsed,omitempty"`
	DurationMs int64  `json:"durationMs,omitempty"`
	Reason     string `json:"reason,omitempty"`
	// Check is the command that confirmed a TimelineGoalAchieved goal, empty without one.
	Check string `json:"check,omitempty"`
}

// SessionGoalSetRequest sets or replaces a session's goal and starts working on it once the session is free. Zero limits mean no limit.
type SessionGoalSetRequest struct {
	SessionID       string `json:"sessionId"`
	Objective       string `json:"objective"`
	MaxTurns        int    `json:"maxTurns,omitempty"`
	BudgetTokens    int    `json:"budgetTokens,omitempty"`
	NoProgressLimit int    `json:"noProgressLimit,omitempty"`
	// Check is the command of SessionGoal.Check. It runs on the computer as a terminal's does and needs PermWorkspaceWrite.
	Check string `json:"check,omitempty"`
}

// SessionGoalUpdateRequest pauses (Paused true) or resumes (false) a session's goal, or changes its objective, limits or check; a nil field is left unchanged, and a zero limit or an empty check removes it.
type SessionGoalUpdateRequest struct {
	SessionID       string  `json:"sessionId"`
	Paused          *bool   `json:"paused,omitempty"`
	Objective       *string `json:"objective,omitempty"`
	MaxTurns        *int    `json:"maxTurns,omitempty"`
	BudgetTokens    *int    `json:"budgetTokens,omitempty"`
	NoProgressLimit *int    `json:"noProgressLimit,omitempty"`
	Check           *string `json:"check,omitempty"`
}

// SessionGoalClearRequest removes a session's goal and stops a goal turn that is running.
type SessionGoalClearRequest struct {
	SessionID string `json:"sessionId"`
}

// SessionGoalResponse returns the session after a goal request.
type SessionGoalResponse struct {
	Session SessionSnapshot `json:"session"`
}

// NormalizeGoalObjective trims an objective and checks it is set and not too long.
func NormalizeGoalObjective(objective string) (string, error) {
	objective = strings.TrimSpace(objective)
	switch {
	case objective == "":
		return "", errors.New("a goal objective is required")
	case len([]rune(objective)) > MaxGoalObjectiveRunes:
		return "", errors.New("the goal objective is too long")
	}
	return objective, nil
}

// NormalizeCheckCommand trims a command that checks a session's work and checks its length; empty means none.
func NormalizeCheckCommand(command string) (string, error) {
	command = strings.TrimSpace(command)
	if len(command) > MaxArenaCheckCommand || strings.ContainsRune(command, 0) {
		return "", fmt.Errorf("the check command must be at most %d bytes", MaxArenaCheckCommand)
	}
	return command, nil
}

// ValidateGoalLimits checks the optional guard rails; zero means no limit.
func ValidateGoalLimits(maxTurns, budgetTokens, noProgressLimit int) error {
	switch {
	case maxTurns < 0 || maxTurns > MaxGoalTurns:
		return errors.New("the goal turn limit must be between 0 (no limit) and 1000")
	case budgetTokens < 0:
		return errors.New("the goal token budget cannot be negative")
	case noProgressLimit < 0 || noProgressLimit > MaxGoalNoProgressLimit:
		return errors.New("the goal no-progress limit must be between 0 (no limit) and 100")
	}
	return nil
}
