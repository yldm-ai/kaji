package protocol

import (
	"cmp"
	"slices"
	"strings"
	"time"
)

// A sandbox runs the commands of a workspace on another host: the agent, its sign-in and the checkout stay where they are, and a host with room builds and tests a copy of the files. The client sends the state of its checkout as a Git bundle, starts the command under an ID of its own, and reads the output from any offset, so a lost connection, a sleeping computer or a new daemon on either side interrupts only the reading.
//
// Note: see .agents/notes/implemented/architecture/2027-01-01-the-brain-stays-local-and-the-cloud-builds.md.
const (
	// MsgSandboxPrepareReq asks the host whether it may run commands and which commits it has.
	MsgSandboxPrepareReq  = "sandbox.prepare.request"
	MsgSandboxPrepareResp = "sandbox.prepare.response"
	// MsgSandboxStartReq starts a command on files that were uploaded before. The same ID again returns the command that it started the first time.
	MsgSandboxStartReq  = "sandbox.start.request"
	MsgSandboxStartResp = "sandbox.start.response"
	// MsgSandboxReadReq returns output from an offset on, and waits for some when there is none yet.
	MsgSandboxReadReq  = "sandbox.read.request"
	MsgSandboxReadResp = "sandbox.read.response"
	MsgSandboxStopReq  = "sandbox.stop.request"
	MsgSandboxStopResp = "sandbox.stop.response"
	MsgSandboxListReq  = "sandbox.list.request"
	MsgSandboxListResp = "sandbox.list.response"
)

const (
	// SandboxPartBundle is the name of the upload (see Client.UploadMovePart) with the commits that the host lacks. Its move ID is the ID of the command.
	SandboxPartBundle = "sandbox.bundle"
	// MaxSandboxBundleBytes bounds it. The first one for a repository that the host does not know has all its history.
	MaxSandboxBundleBytes int64 = 1 << 30
	// SandboxReadBytes is the most output that one answer has.
	SandboxReadBytes = 256 << 10
	// MaxSandboxReadWait is how long a read waits for output at most.
	MaxSandboxReadWait = 20 * time.Second
)

// States of a SandboxJob.
const (
	SandboxQueued    = "queued"    // waits for a free place, or for an earlier command on the same files
	SandboxPreparing = "preparing" // the files are being written
	SandboxRunning   = "running"
	SandboxDone      = "done" // ended by itself, see ExitCode
	SandboxStopped   = "stopped"
	SandboxTimedOut  = "timed_out"
	SandboxFailed    = "failed" // could not start, or ended without an exit code, see Error
)

// SandboxJob is a command that runs, or ran, for a workspace of another host.
type SandboxJob struct {
	ID      string   `json:"id"`
	State   string   `json:"state"`
	Command []string `json:"command"`
	// Dir is the folder of the command below the top of the repository, "" for the top.
	Dir string `json:"dir,omitempty"`
	// Source says whose files these are, for people: the computer and the folder there.
	Source string `json:"source,omitempty"`
	// Commit is the snapshot of the files, and Head the commit that the checkout was at.
	Commit   string `json:"commit"`
	Head     string `json:"head,omitempty"`
	ExitCode *int   `json:"exitCode,omitempty"`
	Error    string `json:"error,omitempty"`
	// TimeoutSeconds ends the command that long after its start; 0 never does.
	TimeoutSeconds int        `json:"timeoutSeconds,omitempty"`
	CreatedAt      time.Time  `json:"createdAt"`
	StartedAt      *time.Time `json:"startedAt,omitempty"`
	EndedAt        *time.Time `json:"endedAt,omitempty"`
}

// Ended reports whether nothing of the job changes any more.
func (j SandboxJob) Ended() bool {
	return slices.Contains([]string{SandboxDone, SandboxStopped, SandboxTimedOut, SandboxFailed}, j.State)
}

// SandboxPrepareRequest names the files. Repo and Tree are hex keys that the client makes: one for all checkouts of a repository, which share their commits, and one for each checkout, which keeps its build results.
type SandboxPrepareRequest struct {
	Repo string `json:"repo"`
	// RemoteURL, without a login, lets the host begin with a project of the same repository that it has. Empty for a repository without a remote.
	RemoteURL string `json:"remoteUrl,omitempty"`
}

// SandboxPrepareResponse lists commits that the host has, the newest first. They need no upload.
type SandboxPrepareResponse struct {
	Have []string `json:"have"`
}

// SandboxStartRequest starts a command. The files are Commit, and the checkout is then put at Head, so that Git shows the same changes there as where they come from.
type SandboxStartRequest struct {
	ID      string   `json:"id"`
	Repo    string   `json:"repo"`
	Tree    string   `json:"tree"`
	Commit  string   `json:"commit"`
	Head    string   `json:"head,omitempty"`
	Dir     string   `json:"dir,omitempty"`
	Source  string   `json:"source,omitempty"`
	Command []string `json:"command"`
	// Env are further variables. The command gets none of the daemon's own but those of SandboxEnvironment.
	Env            map[string]string `json:"env,omitempty"`
	TimeoutSeconds int               `json:"timeoutSeconds,omitempty"`
}

// SandboxStartResponse has no job while the host takes no new work, because its daemon is replaced or its machine is about to go. Nothing was started then, and the request can be sent again.
type SandboxStartResponse struct {
	Job  *SandboxJob `json:"job,omitempty"`
	Held bool        `json:"held,omitempty"`
}

type SandboxReadRequest struct {
	ID     string `json:"id"`
	Offset int64  `json:"offset"`
	// WaitMs is how long to wait for more output, at most MaxSandboxReadWait.
	WaitMs int `json:"waitMs,omitempty"`
}

// SandboxReadResponse has the output from the offset on. With End there is no more, and Job is as it stays.
type SandboxReadResponse struct {
	Job  SandboxJob `json:"job"`
	Data []byte     `json:"data,omitempty"`
	End  bool       `json:"end,omitempty"`
}

type SandboxStopRequest struct {
	ID string `json:"id"`
}

// SandboxEnvironment reports whether a command in a sandbox gets this variable of the daemon. The list names what is needed, because the daemon's environment may hold keys of any name.
func SandboxEnvironment(name string) bool {
	return strings.HasPrefix(name, "LC_") || slices.Contains([]string{"PATH", "HOME", "USER", "LOGNAME", "SHELL", "LANG", "LANGUAGE", "TZ", "TMPDIR", "XDG_RUNTIME_DIR", "SSL_CERT_FILE", "SSL_CERT_DIR"}, name)
}

// SandboxHosts lists the cloud nodes of st that can run commands, the one with the fewest of them first and then the least busy. The daemon that answered st is none of them, even if it is a cloud node. A full disk or a host that is away leaves it out. A host that takes no sessions, because it is cordoned or has all it may run, still runs commands.
func SandboxHosts(st PlacementStatus) []PlacementHost {
	var hosts []PlacementHost
	for _, h := range st.Hosts {
		away := slices.Contains([]string{PlacementOffline, PlacementNoAnswer, PlacementOutdated, PlacementDraining, PlacementDisk, PlacementMemory}, h.Reason)
		if h.ID != "" && (h.Cloud || strings.HasPrefix(h.ID, "cloud-")) && h.Load != nil && !away {
			hosts = append(hosts, h)
		}
	}
	busy := func(h PlacementHost) float64 {
		if h.Load.CPUPercent == nil {
			return 0
		}
		return *h.Load.CPUPercent
	}
	slices.SortStableFunc(hosts, func(a, b PlacementHost) int {
		return cmp.Or(cmp.Compare(a.Load.SandboxJobs, b.Load.SandboxJobs), cmp.Compare(busy(a), busy(b)), cmp.Compare(a.Load.Running, b.Load.Running))
	})
	return hosts
}
