package protocol

import "time"

const (
	MsgWorkflowListReq         = "workflow.list.request"
	MsgWorkflowListResp        = "workflow.list.response"
	MsgWorkflowSaveReq         = "workflow.save.request"
	MsgWorkflowSaveResp        = "workflow.save.response"
	MsgWorkflowDeleteReq       = "workflow.delete.request"
	MsgWorkflowDeleteResp      = "workflow.delete.response"
	MsgWorkflowRunReq          = "workflow.run.request"
	MsgWorkflowRunResp         = "workflow.run.response"
	MsgWorkflowRunsReq         = "workflow.runs.request"
	MsgWorkflowRunsResp        = "workflow.runs.response"
	MsgWorkflowCancelReq       = "workflow.cancel.request"
	MsgWorkflowCancelResp      = "workflow.cancel.response"
	MsgWorkflowGateResolveReq  = "workflow.gate.resolve.request"
	MsgWorkflowGateResolveResp = "workflow.gate.resolve.response"
	MsgWorkflowUpdateEvent     = "workflow_update"
)

type WorkflowStep struct {
	BotID       string            `json:"botId,omitempty" yaml:"bot_id,omitempty"`
	WorkspaceID string            `json:"workspaceId,omitempty" yaml:"workspace_id,omitempty"`
	ID          string            `json:"id" yaml:"id"`
	Name        string            `json:"name,omitempty" yaml:"name,omitempty"`
	Kind        string            `json:"kind" yaml:"kind"` // "session" | "bot" | "shell" | "condition" | "parallel" | "delay" | "gate"
	Provider    string            `json:"provider,omitempty" yaml:"provider,omitempty"`
	Model       string            `json:"model,omitempty" yaml:"model,omitempty"`
	Mode        string            `json:"mode,omitempty" yaml:"mode,omitempty"`
	Prompt      string            `json:"prompt,omitempty" yaml:"prompt,omitempty"`
	Command     string            `json:"command,omitempty" yaml:"command,omitempty"`
	Cwd         string            `json:"cwd,omitempty" yaml:"cwd,omitempty"`
	Condition   string            `json:"condition,omitempty" yaml:"condition,omitempty"` // simple expression e.g. "{{steps.check.exitCode}} == 0"
	Choices     GateChoices       `json:"choices,omitempty" yaml:"choices,omitempty"`     // for kind == "gate"
	Then        []WorkflowStep    `json:"then,omitempty" yaml:"then,omitempty"`
	Else        []WorkflowStep    `json:"else,omitempty" yaml:"else,omitempty"`
	Branches    []WorkflowStep    `json:"branches,omitempty" yaml:"branches,omitempty"`
	TimeoutS    int               `json:"timeoutSeconds,omitempty" yaml:"timeout_seconds,omitempty"`
	Env         map[string]string `json:"env,omitempty" yaml:"env,omitempty"`

	WorkflowStateFields `yaml:",inline"`
}

type WorkflowGateState struct {
	StepID      string               `json:"stepId"`
	Prompt      string               `json:"prompt"`
	Choices     []string             `json:"choices"`
	Options     []WorkflowGateChoice `json:"options,omitempty"`
	Summary     string               `json:"summary,omitempty"`
	Recommended string               `json:"recommended,omitempty"`
}

type WorkflowSpec struct {
	ID          string            `json:"id" yaml:"id"`
	Name        string            `json:"name" yaml:"name"`
	Description string            `json:"description,omitempty" yaml:"description,omitempty"`
	Cwd         string            `json:"cwd,omitempty" yaml:"cwd,omitempty"`
	Trigger     string            `json:"trigger,omitempty" yaml:"trigger,omitempty"` // "manual" | "cron:<expr>" | "hook:<event>" | "webhook:<preset>[:<event>,...]"
	Variables   map[string]string `json:"variables,omitempty" yaml:"variables,omitempty"`
	Steps       []WorkflowStep    `json:"steps" yaml:"steps"`
	YAMLSource  string            `json:"yamlSource,omitempty" yaml:"-"`
	UpdatedAt   time.Time         `json:"updatedAt,omitempty" yaml:"-"`
	// Paused keeps the trigger from starting the workflow, which can still be run by hand. Removing the project it works in sets it.
	Paused bool `json:"paused,omitempty" yaml:"-"`

	WorkflowMachineFields `yaml:",inline"`
}

type WorkflowStepRun struct {
	StepID     string     `json:"stepId"`
	Name       string     `json:"name"`
	Kind       string     `json:"kind"`
	Status     string     `json:"status"` // "pending" | "running" | "completed" | "failed" | "skipped"
	SessionID  string     `json:"sessionId,omitempty"`
	Output     string     `json:"output,omitempty"`
	ExitCode   int        `json:"exitCode,omitempty"`
	Error      string     `json:"error,omitempty"`
	StartedAt  time.Time  `json:"startedAt"`
	FinishedAt *time.Time `json:"finishedAt,omitempty"`

	WorkflowAttemptFields
}

type WorkflowRun struct {
	ID          string             `json:"id"`
	WorkflowID  string             `json:"workflowId"`
	Name        string             `json:"name"`
	Status      string             `json:"status"` // "queued" | "running" | "waiting_gate" | "completed" | "failed" | "canceled" | "skipped"
	Cwd         string             `json:"cwd"`
	Variables   map[string]string  `json:"variables,omitempty"`
	Steps       []WorkflowStepRun  `json:"steps"`
	PendingGate *WorkflowGateState `json:"pendingGate,omitempty"`
	Error       string             `json:"error,omitempty"`
	StartedAt   time.Time          `json:"startedAt"`
	FinishedAt  *time.Time         `json:"finishedAt,omitempty"`
	// Automation is AutomationByWorkflow for a run that its trigger started, and empty for one of the user.
	Automation string `json:"automation,omitempty"`
	// Skips is how many starts of a cron trigger in a row a "skipped" run stands for.
	Skips int `json:"skips,omitempty"`
	// Unseen is set on a failed run until the user has seen it or a later run of the workflow succeeds.
	Unseen bool `json:"unseen,omitempty"`

	WorkflowMachineRunFields
}
