package protocol

import (
	"errors"
	"time"
)

// Checkout operations ported from Paseo's checkout session: merge to/from base, branch rename and validation, commit diffs, live diff subscriptions, PR auto-merge, CI check details, PR review timeline, and the workspace base branch.
const (
	MsgCheckoutMergeToBaseReq      = "checkout_merge_request"
	MsgCheckoutMergeToBaseResp     = "checkout_merge_response"
	MsgCheckoutMergeFromBaseReq    = "checkout_merge_from_base_request"
	MsgCheckoutMergeFromBaseResp   = "checkout_merge_from_base_response"
	MsgCheckoutRenameBranchReq     = "checkout.rename_branch.request"
	MsgCheckoutRenameBranchResp    = "checkout.rename_branch.response"
	MsgValidateBranchReq           = "validate_branch_request"
	MsgValidateBranchResp          = "validate_branch_response"
	MsgCheckoutCommitDiffReq       = "checkout.commits.diff.request"
	MsgCheckoutCommitDiffResp      = "checkout.commits.diff.response"
	MsgCheckoutCommitFileDiffReq   = "checkout.commits.file_diff.request"
	MsgCheckoutCommitFileDiffResp  = "checkout.commits.file_diff.response"
	MsgCheckoutDiffSubscribeReq    = "subscribe_checkout_diff_request"
	MsgCheckoutDiffSubscribeResp   = "subscribe_checkout_diff_response"
	MsgCheckoutDiffUnsubscribeReq  = "unsubscribe_checkout_diff_request"
	MsgCheckoutDiffUnsubscribeResp = "unsubscribe_checkout_diff_response"
	MsgCheckoutDiffUpdateEvent     = "checkout_diff_update"
	MsgCheckoutSetAutoMergeReq     = "checkout.forge.set_auto_merge.request"
	MsgCheckoutSetAutoMergeResp    = "checkout.forge.set_auto_merge.response"
	MsgCheckoutCheckDetailsReq     = "checkout.forge.get_check_details.request"
	MsgCheckoutCheckDetailsResp    = "checkout.forge.get_check_details.response"
	MsgPullRequestTimelineReq      = "pull_request_timeline_request"
	MsgPullRequestTimelineResp     = "pull_request_timeline_response"
	MsgWorkspaceSetBaseBranchReq   = "workspace.base_branch.set.request"
	MsgWorkspaceSetBaseBranchResp  = "workspace.base_branch.set.response"
)

// MaxCheckoutDiffSubscriptionsPerClient caps live diff subscriptions per connection (Paseo TOO_MANY_SUBSCRIPTIONS).
const MaxCheckoutDiffSubscriptionsPerClient = 32

// DiffModeAll compares the merge base with the base branch against the working tree, so committed, staged, unstaged and untracked changes show together (Paseo's "all" compare mode).
const DiffModeAll CheckoutDiffMode = "all"

// DiffModeTurn compares one session turn's start checkpoint (FromRef) with its end checkpoint (ToRef), or with the working tree while the turn runs (ToRef empty). Checkpoints snapshot untracked files too, so the diff holds exactly what changed in the checkout during the turn.
const DiffModeTurn CheckoutDiffMode = "turn"

// PR merge methods accepted by gh and Paseo's checkout_pr_merge_request.
const (
	MergeMethodSquash = "squash"
	MergeMethodMerge  = "merge"
	MergeMethodRebase = "rebase"
)

// CheckoutErrorCode classifies checkout failures the way Paseo's checkout-git-utils does.
type CheckoutErrorCode string

const (
	CheckoutErrNotGitRepo    CheckoutErrorCode = "NOT_GIT_REPO"
	CheckoutErrNotAllowed    CheckoutErrorCode = "NOT_ALLOWED"
	CheckoutErrMergeConflict CheckoutErrorCode = "MERGE_CONFLICT"
	// CheckoutErrCheckpointMissing reports a turn checkpoint the repository no longer holds, such as one recorded before checkpoints were pinned and since garbage-collected.
	CheckoutErrCheckpointMissing CheckoutErrorCode = "CHECKPOINT_MISSING"
	// CheckoutErrCommitHookFailed is a commit stopped by a pre-commit, commit-msg or prepare-commit-msg hook (Orca's commit failure recovery).
	CheckoutErrCommitHookFailed CheckoutErrorCode = "COMMIT_HOOK_FAILED"
	// CheckoutErrPushRejected is a push the remote rejected (non-fast-forward, pre-receive) or a pre-push hook stopped (Orca's push failure recovery).
	CheckoutErrPushRejected CheckoutErrorCode = "PUSH_REJECTED"
	// CheckoutErrNoRemote is a push from a repository that has no remote to push to.
	CheckoutErrNoRemote CheckoutErrorCode = "NO_REMOTE"
	// CheckoutErrDiverged is a pull that only moves forward, on a branch that has commits its upstream lacks and lacks commits of it.
	CheckoutErrDiverged CheckoutErrorCode = "BRANCH_DIVERGED"
	// CheckoutErrNoOperation is a CheckoutOperationRequest about an operation that does not wait in the checkout any more, as when it was ended in a terminal.
	CheckoutErrNoOperation CheckoutErrorCode = "NO_OPERATION"
	CheckoutErrUnknown     CheckoutErrorCode = "UNKNOWN"
	// The reasons why the winner of an arena is not adopted. CheckoutErrNotAllowed and CheckoutErrNoTargetBranch are about the checkout that it is merged into, the others about its own.
	CheckoutErrFolderGone     CheckoutErrorCode = "FOLDER_GONE"
	CheckoutErrUncommitted    CheckoutErrorCode = "UNCOMMITTED_CHANGES"
	CheckoutErrNoBranch       CheckoutErrorCode = "NO_BRANCH"
	CheckoutErrBranchBehind   CheckoutErrorCode = "BRANCH_BEHIND"
	CheckoutErrNothingToMerge CheckoutErrorCode = "NOTHING_TO_MERGE"
	CheckoutErrNoTargetBranch CheckoutErrorCode = "NO_TARGET_BRANCH"
	// CheckoutErrNotSettled is a winner that is adopted, while a step after its merge failed.
	CheckoutErrNotSettled CheckoutErrorCode = "NOT_SETTLED"
	// CheckoutErrWorkspaceGone is an arena of a workspace that the daemon does not have, as the base or as the winner.
	CheckoutErrWorkspaceGone CheckoutErrorCode = "WORKSPACE_GONE"
	// CheckoutErrUnknownProvider is an arena with a session of a provider that the daemon does not have.
	CheckoutErrUnknownProvider CheckoutErrorCode = "UNKNOWN_PROVIDER"
	// CheckoutErrInvalidRequest is an arena that lacks something or asks for what cannot be. The clients ask before for what a person can leave out, so that only the message says what it is.
	CheckoutErrInvalidRequest CheckoutErrorCode = "INVALID_REQUEST"

	// CheckoutErrNoForge is a repository without a remote on a service whose issues and pull requests Kaji knows.
	CheckoutErrNoForge CheckoutErrorCode = "NO_FORGE"
	// CheckoutErrForgeUnknownHost is a repository whose remotes are all on hosts that the command line of the forge does not know.
	CheckoutErrForgeUnknownHost CheckoutErrorCode = "FORGE_UNKNOWN_HOST"
	// CheckoutErrForgeCLIMissing and CheckoutErrForgeSignedOut are about the command line of CheckoutError.Forge on the daemon's computer.
	CheckoutErrForgeCLIMissing CheckoutErrorCode = "FORGE_CLI_MISSING"
	CheckoutErrForgeSignedOut  CheckoutErrorCode = "FORGE_SIGNED_OUT"
	// CheckoutErrForgeRateLimited is a forge that answers no more requests until CheckoutError.RetryAt.
	CheckoutErrForgeRateLimited CheckoutErrorCode = "FORGE_RATE_LIMITED"
	// CheckoutErrNothingToCommit is a commit, or a message for one, without changes.
	CheckoutErrNothingToCommit CheckoutErrorCode = "NOTHING_TO_COMMIT"
	// CheckoutErrNoIdentity is a commit on a computer where git has no name and email to sign it with.
	CheckoutErrNoIdentity CheckoutErrorCode = "NO_IDENTITY"
)

// GitOperation names a history operation git pauses on conflicts, detected from MERGE_HEAD, the rebase state directories and CHERRY_PICK_HEAD.
type GitOperation string

const (
	GitOperationMerge      GitOperation = "merge"
	GitOperationRebase     GitOperation = "rebase"
	GitOperationCherryPick GitOperation = "cherry-pick"
)

// CheckoutError is a typed checkout failure. It implements error so the daemon and client can pass it through errors.As.
type CheckoutError struct {
	Code          CheckoutErrorCode `json:"code"`
	Message       string            `json:"message"`
	ConflictFiles []string          `json:"conflictFiles,omitempty"`
	// SecretFiles are the files a SECRET_FILES is about, named from the root of the checkout.
	SecretFiles []string `json:"secretFiles,omitempty"`
	// Operation is the merge, rebase or cherry-pick a MERGE_CONFLICT came from.
	Operation GitOperation `json:"operation,omitempty"`
	// Branch is the branch a COMMIT_SHARED is about.
	Branch string `json:"branch,omitempty"`
	// Output is the tail of git's output (hook output included) for COMMIT_HOOK_FAILED and PUSH_REJECTED, cut like a CI log tail.
	Output          string `json:"output,omitempty"`
	OutputTruncated bool   `json:"outputTruncated,omitempty"`
	// Forge is the ID of the forge (LookupForgeDefinition) that a FORGE_ code is about.
	Forge string `json:"forge,omitempty"`
	// Host is the server of the forge that a FORGE_SIGNED_OUT command line has no account for, "" when the daemon cannot tell. SignInCommandFor takes it.
	Host string `json:"host,omitempty"`
	// RetryAt is when a FORGE_RATE_LIMITED forge answers again.
	RetryAt *time.Time `json:"retryAt,omitempty"`
	// Wrapped says that Message tells more than Code does, such as what was done before the refusal. A client shows Message then instead of words of its own for Code.
	Wrapped bool `json:"wrapped,omitempty"`
}

func (e *CheckoutError) Error() string { return e.Message }

// AsCheckoutError returns the refusal in err with the whole text of err, nil when there is none.
func AsCheckoutError(err error) *CheckoutError {
	refused, ok := errors.AsType[*CheckoutError](err)
	if !ok || err.Error() == refused.Message {
		return refused
	}
	whole := *refused
	whole.Message, whole.Wrapped = err.Error(), true
	return &whole
}

// CheckoutOpResponse is the shared reply of checkout mutations that may fail with a typed error.
type CheckoutOpResponse struct {
	Cwd           string `json:"cwd"`
	Success       bool   `json:"success"`
	CurrentBranch string `json:"currentBranch,omitempty"`
	OperationCwd  string `json:"operationCwd,omitempty"`
	// BaseBranch is the branch a merge into the base changed.
	BaseBranch string         `json:"baseBranch,omitempty"`
	Error      *CheckoutError `json:"error,omitempty"`
}

// MergeToBaseRequest merges the checkout's branch into its base branch locally.
type MergeToBaseRequest struct {
	Cwd                string `json:"cwd"`
	BaseRef            string `json:"baseRef,omitempty"`
	Strategy           string `json:"strategy,omitempty"` // "merge" | "squash"
	RequireCleanTarget bool   `json:"requireCleanTarget,omitempty"`
	CommitMessage      string `json:"commitMessage,omitempty"`
}

// CheckoutCommitsRequest asks for commits of Cwd's history, newest first. Skip leaves out the first ones, for the next page. AllBranches lists the commits of every local and remote branch instead of only those of the checked-out one; older daemons ignore both.
type CheckoutCommitsRequest struct {
	Cwd         string `json:"cwd"`
	Limit       int    `json:"limit"`
	Skip        int    `json:"skip,omitempty"`
	AllBranches bool   `json:"allBranches,omitempty"`
}

// Requests about starting a repository.
const (
	MsgCheckoutInitReq  = "checkout.init.request"
	MsgCheckoutInitResp = "checkout.init.response"
)

// CheckoutInitRequest asks for a git repository in Cwd, a folder that is in none. Nothing is committed. The answer is the CheckoutStatus of the new repository. ServerFeatures.StartRepository says that a daemon knows it.
type CheckoutInitRequest struct {
	Cwd string `json:"cwd"`
}

// Requests about a merge, rebase or cherry-pick that waits in a checkout.
const (
	MsgCheckoutOperationReq  = "checkout.operation.request"
	MsgCheckoutOperationResp = "checkout.operation.response"
)

// CheckoutOperationAction is what becomes of an operation that waits.
type CheckoutOperationAction string

const (
	// CheckoutOperationContinue goes on with the message git prepared, up to the end or the next stop.
	CheckoutOperationContinue CheckoutOperationAction = "continue"
	// CheckoutOperationAbort puts the checkout back to how it was before the operation.
	CheckoutOperationAbort CheckoutOperationAction = "abort"
)

// CheckoutOperationRequest goes on with the operation that waits in Cwd or gives it up. ServerFeatures.CheckoutOperation says that a daemon knows it.
type CheckoutOperationRequest struct {
	Cwd    string                  `json:"cwd"`
	Action CheckoutOperationAction `json:"action"`
	// Operation is the one the user saw. Any other is left alone and answered with CheckoutErrNoOperation; "" takes whichever waits.
	Operation GitOperation `json:"operation,omitempty"`
}

// CheckoutOperationResponse says what a CheckoutOperationRequest did. A continue that stops at the next conflict fails with CheckoutErrMergeConflict, and one that a commit hook refuses with CheckoutErrCommitHookFailed; the operation waits on in both cases.
type CheckoutOperationResponse struct {
	Cwd       string         `json:"cwd"`
	Success   bool           `json:"success"`
	Error     *CheckoutError `json:"error,omitempty"`
	Operation GitOperation   `json:"operation,omitempty"`
	// Waiting means that the operation went on and waits again without a conflict, as at a step that the user marked for editing.
	Waiting bool `json:"waiting,omitempty"`
	// At is the commit it stopped at, as its short hash and subject.
	At string `json:"at,omitempty"`
	// Skipped are the commits, written like At, that were left out because the branch has their changes already.
	Skipped []string `json:"skipped,omitempty"`
	// StashKept means that the changes git had set aside before the operation do not fit the files now and stay in the stash.
	StashKept bool `json:"stashKept,omitempty"`
	// KeptRef is the ref under which an abort kept what KeptFiles held, "" when there was nothing to keep.
	KeptRef   string   `json:"keptRef,omitempty"`
	KeptFiles []string `json:"keptFiles,omitempty"`
}

// CheckoutFetchUpstreamRequest asks for a fetch of the branch that Cwd's branch pulls from.
type CheckoutFetchUpstreamRequest struct {
	Cwd string `json:"cwd"`
}

// CheckoutFetchUpstreamResponse says whether the fetch found anything new.
type CheckoutFetchUpstreamResponse struct {
	Moved bool `json:"moved"`
	// Skipped says why nothing was fetched (FetchSkipped* constants); empty when the remote was asked.
	Skipped string `json:"skipped,omitempty"`
}

// Why a CheckoutFetchUpstreamRequest fetched nothing.
const (
	FetchSkippedRecent     = "recent"
	FetchSkippedNoUpstream = "no_upstream"
	FetchSkippedDetached   = "detached"
	FetchSkippedNotGitRepo = "not_git_repo"
)

// MergeFromBaseRequest merges the base branch (local or origin, whichever is further ahead) into the checkout's branch.
type MergeFromBaseRequest struct {
	Cwd     string `json:"cwd"`
	BaseRef string `json:"baseRef,omitempty"`
	// RequireCleanTarget defaults to true when omitted, as in Paseo.
	RequireCleanTarget *bool `json:"requireCleanTarget,omitempty"`
}

type RenameBranchRequest struct {
	Cwd    string `json:"cwd"`
	Branch string `json:"branch"`
}

type ValidateBranchRequest struct {
	Cwd        string `json:"cwd"`
	BranchName string `json:"branchName"`
}

type ValidateBranchResponse struct {
	Exists      bool   `json:"exists"`
	ResolvedRef string `json:"resolvedRef,omitempty"`
	IsRemote    bool   `json:"isRemote,omitempty"`
	// Commit is what a local branch points at.
	Commit string `json:"commit,omitempty"`
	Error  string `json:"error,omitempty"`
}

// CommitDiffRequest asks for the changes one commit introduced, compared with its first parent. Path narrows it to one file.
type CommitDiffRequest struct {
	Cwd  string `json:"cwd"`
	Sha  string `json:"sha"`
	Path string `json:"path,omitempty"`
	// OldPath is the earlier path of a renamed Path; without it git shows the file as added.
	OldPath string `json:"oldPath,omitempty"`
}

type CommitDiffResponse struct {
	Cwd       string             `json:"cwd"`
	Sha       string             `json:"sha"`
	Subject   string             `json:"subject,omitempty"`
	Files     []CheckoutDiffFile `json:"files"`
	Patch     string             `json:"patch,omitempty"`
	Truncated bool               `json:"truncated,omitempty"`
}

// CheckoutDiffSubscribeRequest starts a live diff subscription; the daemon pushes MsgCheckoutDiffUpdateEvent whenever the result changes.
type CheckoutDiffSubscribeRequest struct {
	SubscriptionID   string           `json:"subscriptionId,omitempty"`
	Cwd              string           `json:"cwd"`
	Mode             CheckoutDiffMode `json:"mode"`
	BaseRef          string           `json:"baseRef,omitempty"`
	IgnoreWhitespace bool             `json:"ignoreWhitespace,omitempty"`
	// FromRef and ToRef select the checkpoints of a DiffModeTurn diff.
	FromRef string `json:"fromRef,omitempty"`
	ToRef   string `json:"toRef,omitempty"`
	// ChangesOnly leaves the files out of every diff sent: the client only wants to know that the diff changed. Daemons that advertise ServerFeatures.GitHost know it.
	ChangesOnly bool `json:"changesOnly,omitempty"`
}

type CheckoutDiffSubscribeResponse struct {
	SubscriptionID string               `json:"subscriptionId"`
	Diff           CheckoutDiffResponse `json:"diff"`
}

type CheckoutDiffUpdate struct {
	SubscriptionID string               `json:"subscriptionId"`
	Diff           CheckoutDiffResponse `json:"diff"`
}

type SetAutoMergeRequest struct {
	Cwd         string `json:"cwd"`
	Number      int    `json:"number,omitempty"`
	Enabled     bool   `json:"enabled"`
	MergeMethod string `json:"mergeMethod,omitempty"`
}

type SetAutoMergeResponse struct {
	Cwd     string `json:"cwd"`
	Enabled bool   `json:"enabled"`
}

// CheckDetailsRequest addresses a CI check by its details URL (GitHub Actions run/job URL) or by run and job ids.
type CheckDetailsRequest struct {
	Cwd           string `json:"cwd"`
	Name          string `json:"name,omitempty"`
	URL           string `json:"url,omitempty"`
	WorkflowRunID int64  `json:"workflowRunId,omitempty"`
	JobID         int64  `json:"jobId,omitempty"`
	// TailLines is how many trailing log lines to keep per failed job; zero keeps the default 200.
	TailLines int `json:"tailLines,omitempty"`
}

type CheckFailedJob struct {
	JobID        int64  `json:"jobId"`
	Name         string `json:"name"`
	Status       string `json:"status,omitempty"`
	Conclusion   string `json:"conclusion,omitempty"`
	URL          string `json:"url,omitempty"`
	LogTail      string `json:"logTail,omitempty"`
	LogTruncated bool   `json:"logTruncated,omitempty"`
}

type CheckDetails struct {
	Name          string           `json:"name"`
	Status        string           `json:"status,omitempty"`
	Conclusion    string           `json:"conclusion,omitempty"`
	URL           string           `json:"url,omitempty"`
	WorkflowRunID int64            `json:"workflowRunId,omitempty"`
	FailedJobs    []CheckFailedJob `json:"failedJobs,omitempty"`
	Truncated     bool             `json:"truncated,omitempty"`
}

type PullRequestTimelineRequest struct {
	Cwd    string `json:"cwd"`
	Number int    `json:"prNumber"`
}

// PullRequestTimelineItem is one review or comment on a pull request.
type PullRequestTimelineItem struct {
	Kind      string    `json:"kind"` // "review" | "comment"
	Author    string    `json:"author,omitempty"`
	State     string    `json:"state,omitempty"` // review state: approved | changes_requested | commented | dismissed
	Body      string    `json:"body,omitempty"`
	URL       string    `json:"url,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
}

type PullRequestTimelineResponse struct {
	Cwd    string                    `json:"cwd"`
	Number int                       `json:"prNumber"`
	Items  []PullRequestTimelineItem `json:"items"`
}

type WorkspaceSetBaseBranchRequest struct {
	WorkspaceID string `json:"workspaceId"`
	BaseRef     string `json:"baseRef"`
}

type WorkspaceSetBaseBranchResponse struct {
	Accepted  bool      `json:"accepted"`
	BaseRef   string    `json:"baseRef,omitempty"`
	Error     string    `json:"error,omitempty"`
	Workspace Workspace `json:"workspace"`
}
