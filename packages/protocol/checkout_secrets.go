package protocol

// SecretFiles says what staging does with untracked files that look like secrets, such as .env. A client that says nothing gets them staged, as from a daemon that does not know it (ServerFeatures.SecretFiles).
type SecretFiles string

const (
	// SecretFilesRefuse stages nothing and fails with CheckoutErrSecretFiles when there are any.
	SecretFilesRefuse SecretFiles = "refuse"
	// SecretFilesLeaveOut stages everything else.
	SecretFilesLeaveOut SecretFiles = "leave-out"
	SecretFilesInclude  SecretFiles = "include"
)

// CheckoutErrSecretFiles is a request to stage changes, among them CheckoutError.SecretFiles, before somebody decided about those.
const CheckoutErrSecretFiles CheckoutErrorCode = "SECRET_FILES"

// CheckoutStageRequest stages Paths, or every change of the checkout at Cwd when there are none. A client that names a file which the user chose by hand leaves SecretFiles out.
type CheckoutStageRequest struct {
	Cwd         string      `json:"cwd"`
	Paths       []string    `json:"paths,omitempty"`
	SecretFiles SecretFiles `json:"secretFiles,omitempty"`
}
