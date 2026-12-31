package protocol

// The last commit of a checkout, and writing it anew. ServerFeatures.AmendCommit says that a daemon knows both. An amended commit is a request of its own because an older daemon would leave out an unknown field and add a commit instead.
const (
	MsgCheckoutLastCommitReq  = "checkout.last_commit.request"
	MsgCheckoutLastCommitResp = "checkout.last_commit.response"
	MsgCheckoutAmendReq       = "checkout.amend.request"
	MsgCheckoutAmendResp      = "checkout.amend.response"
)

// The reasons why the last commit is not amended.
const (
	CheckoutErrNoCommit CheckoutErrorCode = "NO_COMMIT"
	// CheckoutErrCommitShared is a commit that CheckoutError.Branch has already: the upstream, another branch of a remote or the base branch.
	CheckoutErrCommitShared CheckoutErrorCode = "COMMIT_SHARED"
	// CheckoutErrUnfinished is a merge, rebase, cherry-pick or revert that waits in the checkout.
	CheckoutErrUnfinished CheckoutErrorCode = "OPERATION_UNFINISHED"
	// CheckoutErrCommitChanged is a last commit that is not CheckoutAmendRequest.Hash.
	CheckoutErrCommitChanged CheckoutErrorCode = "COMMIT_CHANGED"
)

// CheckoutLastCommitRequest asks for the last commit of the checkout at Cwd.
type CheckoutLastCommitRequest struct {
	Cwd string `json:"cwd"`
}

// CheckoutLastCommit is the last commit of a checkout with its whole message. Refused says why it is not amended, nil when it can be. Hash and Message are empty before the first commit.
type CheckoutLastCommit struct {
	Cwd     string         `json:"cwd"`
	Hash    string         `json:"hash,omitempty"`
	Message string         `json:"message,omitempty"`
	Refused *CheckoutError `json:"refused,omitempty"`
}

// CheckoutAmendRequest writes the last commit anew with what is staged and with Message, or with the message it has when that is empty. With Hash it is refused when another commit is the last one meanwhile.
type CheckoutAmendRequest struct {
	Cwd     string `json:"cwd"`
	Hash    string `json:"hash,omitempty"`
	Message string `json:"message,omitempty"`
}
