package protocol

import "time"

const (
	// MsgCloudStatusReq lists the cloud providers the daemon knows and the nodes it runs.
	MsgCloudStatusReq  = "cloud.status.get.request"
	MsgCloudStatusResp = "cloud.status.get.response"
	// MsgCloudLoginReq stores a provider's credentials on the daemon. No message returns them.
	MsgCloudLoginReq   = "cloud.credentials.set.request"
	MsgCloudLoginResp  = "cloud.credentials.set.response"
	MsgCloudLogoutReq  = "cloud.credentials.delete.request"
	MsgCloudLogoutResp = "cloud.credentials.delete.response"
	// MsgCloudQuoteReq prices a node without creating anything.
	MsgCloudQuoteReq  = "cloud.node.quote.request"
	MsgCloudQuoteResp = "cloud.node.quote.response"
	// MsgCloudApproveReq accepts the price of a quote, or leaves it to the budget of the cloud pool. Besides it, only the pool itself creates nodes.
	MsgCloudApproveReq  = "cloud.node.approve.request"
	MsgCloudApproveResp = "cloud.node.approve.response"
	MsgCloudDestroyReq  = "cloud.node.destroy.request"
	MsgCloudDestroyResp = "cloud.node.destroy.response"
	// MsgCloudImagesReq lists the images of Kaji's layers that an account has.
	MsgCloudImagesReq  = "cloud.images.list.request"
	MsgCloudImagesResp = "cloud.images.list.response"
	// MsgCloudActivityReq asks the daemon on a node whether it still works on something or holds work that exists nowhere else.
	MsgCloudActivityReq  = "cloud.activity.get.request"
	MsgCloudActivityResp = "cloud.activity.get.response"
	// MsgCloudSalvageReq makes the daemon on a node pack its unsaved work into a file, which the node's owner copies before it destroys the machine.
	MsgCloudSalvageReq  = "cloud.salvage.create.request"
	MsgCloudSalvageResp = "cloud.salvage.create.response"
	// MsgCloudSalvageStateReq asks that daemon for the CloudSalvage.State of now, without packing anything.
	MsgCloudSalvageStateReq  = "cloud.salvage.state.request"
	MsgCloudSalvageStateResp = "cloud.salvage.state.response"
	// MsgCloudNodesChanged tells clients to read the status again.
	MsgCloudNodesChanged = "cloud.nodes.changed"
)

// CloudNodePhase is where a node is in its life.
type CloudNodePhase string

const (
	CloudNodeCreating   CloudNodePhase = "creating"
	CloudNodeBooting    CloudNodePhase = "booting"
	CloudNodeInstalling CloudNodePhase = "installing"
	CloudNodeReady      CloudNodePhase = "ready"
	// CloudNodePaused is a node of the pool whose machine was stopped because the budget is used up, or because it did not answer or start. It keeps its disk and starts again when the budget allows.
	CloudNodePaused     CloudNodePhase = "paused"
	CloudNodeDestroying CloudNodePhase = "destroying"
	// CloudNodeFailed is a node that did not come up. Its machine is already destroyed; the record keeps the reason until it is dismissed with a destroy request, or for a day when the pool made the node.
	CloudNodeFailed CloudNodePhase = "failed"
)

// MaxCloudSalvageBytes bounds the packed unsaved work of a node.
const MaxCloudSalvageBytes = 8 << 30

// CloudIdleNever as IdleMinutes keeps a node until someone destroys it.
const CloudIdleNever = -1

// CloudProvider describes one account at a cloud and whether the daemon has credentials for it.
type CloudProvider struct {
	ID string `json:"id"`
	// Account is the name of the account in cloud.<provider>.accounts, empty for the provider's default account. The list has the default account of a provider before the named ones.
	Account      string `json:"account,omitempty"`
	Name         string `json:"name"`
	Configured   bool   `json:"configured"`
	Region       string `json:"region"`
	InstanceType string `json:"instanceType"`
	// Fields are the credential fields the provider needs.
	Fields []CloudCredentialField `json:"fields"`
	// Requires names the parts of CloudNodeSpec that have no default there: "subnet" and "securityGroup".
	Requires []string `json:"requires,omitempty"`
	// AllowedTypes are the machine types that may be created; empty or CloudAnyType allows all.
	AllowedTypes []string `json:"allowedTypes,omitempty"`
	// Images are the image layers a node can start from, and Image the one it gets when it names none.
	Images []string `json:"images,omitempty"`
	Image  string   `json:"image,omitempty"`
	// Budget is the account's own; what other accounts and providers cost does not count against it.
	Budget *CloudBudget `json:"budget,omitempty"`
}

// Ref names the account; see CloudAccountRef.
func (p CloudProvider) Ref() string { return CloudAccountRef(p.ID, p.Account) }

// CloudBudget is what the nodes of one account may cost per UTC day and what they cost today, by the list price of the machines. The providers of CloudPoolProviders also count disks and addresses. Traffic is in none of the sums.
type CloudBudget struct {
	DailyUSD float64 `json:"dailyUsd"`
	SpentUSD float64 `json:"spentUsd"`
	// ReservedUSD is what today costs if every machine that exists runs until its end, or until the budget stops those of the pool.
	ReservedUSD float64 `json:"reservedUsd"`
	// HourlyUSD is what everything that exists now costs per hour.
	HourlyUSD float64 `json:"hourlyUsd"`
	// ResetsAt is when the next day begins.
	ResetsAt time.Time `json:"resetsAt"`
	// Uncounted is how many nodes have no price in USD and are in none of the sums.
	Uncounted int `json:"uncounted,omitempty"`
}

// CloudCredentialField is one part of a provider's credentials.
type CloudCredentialField struct {
	Name  string `json:"name"`
	Label string `json:"label"`
	Env   string `json:"env"`
}

// CloudNodeSpec is what a node is made of. Empty fields take the provider's defaults.
type CloudNodeSpec struct {
	Provider string `json:"provider"`
	// Account is the named account of the provider that pays for the node; empty is the default one.
	Account      string `json:"account,omitempty"`
	Name         string `json:"name,omitempty"`
	Region       string `json:"region,omitempty"`
	Zone         string `json:"zone,omitempty"`
	InstanceType string `json:"instanceType,omitempty"`
	// Tier is the work the node is for. It chooses the machine type and the disk that are left out, and follows from the type when it is left out itself.
	Tier          TaskTier `json:"tier,omitempty"`
	DiskGB        int      `json:"diskGb,omitempty"`
	Subnet        string   `json:"subnet,omitempty"`
	SecurityGroup string   `json:"securityGroup,omitempty"`
	// Image is an image layer of CloudProvider.Images. Empty takes the one of the project, then the provider's default.
	Image string `json:"image,omitempty"`
	// Project is the ID, name or folder of the daemon's project whose kaji.yaml and files choose the image; empty looks for the project of Repo.
	Project string `json:"project,omitempty"`
	// IdleMinutes destroys the node after that long without work; 0 takes the default, CloudIdleNever turns it off.
	IdleMinutes int `json:"idleMinutes,omitempty"`
	// Repo is cloned on the node once it is ready, so that placement can put work for it there.
	Repo string `json:"repo,omitempty"`
	// Exclusive keeps placement away from the node: only work that names it runs there.
	Exclusive bool `json:"exclusive,omitempty"`
	// BuildsImage makes the machine build Image, one of CloudImageLayers, instead of becoming a node: it installs the layer, is saved as an image and is destroyed. A daemon that predates it leaves it out of the quote.
	BuildsImage bool `json:"buildsImage,omitempty"`
}

// AccountRef names the account that pays for the node; see CloudAccountRef.
func (s CloudNodeSpec) AccountRef() string { return CloudAccountRef(s.Provider, s.Account) }

// CloudPrice is what a machine costs per hour, in the currency the provider bills.
type CloudPrice struct {
	Known    bool    `json:"known"`
	Hourly   float64 `json:"hourly,omitempty"`
	Currency string  `json:"currency,omitempty"`
	// Note says what the price leaves out, or why it is unknown.
	Note string `json:"note,omitempty"`
}

// CloudQuoteRequest prices a node.
type CloudQuoteRequest struct {
	Spec CloudNodeSpec `json:"spec"`
	// Setup is a shell script that runs on the node before kaji starts there, for example to install and sign in agent CLIs.
	Setup string `json:"setup,omitempty"`
}

// CloudQuote is an offer that the user may approve until it expires.
type CloudQuote struct {
	ID    string        `json:"id"`
	Spec  CloudNodeSpec `json:"spec"`
	Arch  string        `json:"arch"`
	Price CloudPrice    `json:"price"`
	// ImageNote says why the node gets its image and what happens without one.
	ImageNote string `json:"imageNote,omitempty"`
	// EveryAPIQuotaUSD is what the node's own EveryAPI token may spend, or UnlimitedEveryAPIQuotaUSD; 0 means that it gets none.
	EveryAPIQuotaUSD float64   `json:"everyapiQuotaUsd,omitempty"`
	ExpiresAt        time.Time `json:"expiresAt"`
	CloudSessionCost
	// Covered reports that the pool's allowlist and budget cover the node, so that nobody has to accept its price; NotCovered is why they do not.
	Covered    bool   `json:"covered,omitempty"`
	NotCovered string `json:"notCovered,omitempty"`
}

// CloudApproveRequest repeats the price the user saw, so that an approval cannot stand for another one.
type CloudApproveRequest struct {
	QuoteID  string  `json:"quoteId"`
	Hourly   float64 `json:"hourly,omitempty"`
	Currency string  `json:"currency,omitempty"`
	// AcceptUnknownPrice approves a quote whose price the provider did not tell.
	AcceptUnknownPrice bool `json:"acceptUnknownPrice,omitempty"`
	// WithinBudget creates the node only if the pool's budget still covers it, and accepts no price.
	WithinBudget bool `json:"withinBudget,omitempty"`
}

// CloudDestroyRequest destroys a node, or dismisses a failed one.
type CloudDestroyRequest struct {
	NodeID string `json:"nodeId"`
	// Force destroys a node that works, holds unsaved work or cannot be asked.
	Force bool `json:"force,omitempty"`
	// Forget drops a node that the provider does not let the daemon destroy. If its machine still exists, it goes on costing money.
	Forget bool `json:"forget,omitempty"`
}

// CloudLoginRequest carries the credentials of an account to the daemon. A named account has to be in the configuration, which holds its budget.
type CloudLoginRequest struct {
	Provider    string            `json:"provider"`
	Account     string            `json:"account,omitempty"`
	Credentials map[string]string `json:"credentials"`
}

// CloudLogoutRequest forgets the credentials of an account.
type CloudLogoutRequest struct {
	Provider string `json:"provider"`
	Account  string `json:"account,omitempty"`
}

// CloudNode is a machine the daemon created.
type CloudNode struct {
	ID    string         `json:"id"`
	Spec  CloudNodeSpec  `json:"spec"`
	Arch  string         `json:"arch"`
	Price CloudPrice     `json:"price"`
	Phase CloudNodePhase `json:"phase"`
	// Detail says what the node is doing or waiting for, Error why it failed or could not be destroyed.
	Detail string `json:"detail,omitempty"`
	Error  string `json:"error,omitempty"`
	// InstallingTools is set while the node, which started from plain Ubuntu, gets the tools of its image, and stays set when that fails. Another provider may have an image with them.
	InstallingTools bool `json:"installingTools,omitempty"`
	// Missing is what a ready node lacks of what it was meant to have, such as a provider that is not signed in.
	Missing string `json:"missing,omitempty"`
	// Pool marks a node that was created within the pool's budget and is stopped when that is used up.
	Pool    bool   `json:"pool,omitempty"`
	Address string `json:"address,omitempty"`
	// TailnetAddress is the node's address in the user's tailnet, over which everything goes once it is set.
	TailnetAddress string `json:"tailnetAddress,omitempty"`
	// HostID is the connected host that placement sees.
	HostID    string     `json:"hostId,omitempty"`
	CreatedAt time.Time  `json:"createdAt"`
	ReadyAt   *time.Time `json:"readyAt,omitempty"`
	// IdleSince is when the node was last seen working; nil while it works.
	IdleSince *time.Time `json:"idleSince,omitempty"`
	// OverdueSince is when the node should have been destroyed for being idle, while it is still kept; Detail says why.
	OverdueSince *time.Time `json:"overdueSince,omitempty"`
	// WaitingSince is since when nothing ran on the node while a session on it waits (CloudActivity.Waiting), without the time in which the node was stopped or could not be asked.
	WaitingSince *time.Time `json:"waitingSince,omitempty"`
	// CostUSD is what the node has cost so far; only in the answer to MsgCloudStatusReq, nil when no price in US dollars is known.
	CostUSD *float64 `json:"costUsd,omitempty"`
	CloudSessionCost
}

// CloudSessionCost is what one session on a node costs while the node is as full as it is meant to be.
type CloudSessionCost struct {
	// Sessions is how many sessions the node is meant for.
	Sessions int `json:"sessions,omitempty"`
	// SessionHourlyUSD is the machine, its disk and its address per hour, divided by Sessions; 0 when the price is not known in US dollars.
	SessionHourlyUSD float64 `json:"sessionHourlyUsd,omitempty"`
}

// CloudStatus is everything the daemon knows about cloud nodes.
type CloudStatus struct {
	Providers []CloudProvider `json:"providers"`
	Nodes     []CloudNode     `json:"nodes"`
	Pool      CloudPoolStatus `json:"pool"`
}

// CloudImagesRequest names the account, and the region if it is not the account's own.
type CloudImagesRequest struct {
	Provider string `json:"provider"`
	Account  string `json:"account,omitempty"`
	Region   string `json:"region,omitempty"`
}

// The states of a CloudImage. Any other one is a failure, as the provider calls it.
const (
	CloudImagePending = "pending"
	CloudImageReady   = "ready"
)

// CloudImage is an image of one of Kaji's layers in a cloud account.
type CloudImage struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Layer     string    `json:"layer"`
	Arch      string    `json:"arch"`
	Region    string    `json:"region"`
	State     string    `json:"state"`
	Error     string    `json:"error,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
}

// InspectionLabel with the value "true" marks a session that only looks at its host, such as to check a cloud node or to accept work on it. Its turns do not start the idle time of a cloud node over.
const InspectionLabel = "kaji.inspection"

// CloudActivity is a node's answer to MsgCloudActivityReq.
type CloudActivity struct {
	// Working lists what runs or is scheduled to run; empty means nothing does.
	Working []string `json:"working,omitempty"`
	// OnlyInspecting says that all of Working is turns of sessions with InspectionLabel. They keep the node while they run, but its idle time goes on. A daemon that predates it leaves it out.
	OnlyInspecting bool `json:"onlyInspecting,omitempty"`
	// Unsaved lists work that would be lost with the machine: changed files, commits whose changes are on no remote and stashes.
	Unsaved []string `json:"unsaved,omitempty"`
	// Waiting lists the sessions that go on later: once somebody answers or resumes them, their usage limit resets, or the time of a message comes. They are lost with the machine, so it is kept for them for a day. A daemon that predates it leaves it out.
	Waiting []string `json:"waiting,omitempty"`
	// QuietSeconds is how long ago a turn last began or ended, by the node's own clock, without those of sessions with InspectionLabel. Reading, renaming or archiving a session is no work. It is very large when none did since the node's daemon started.
	QuietSeconds int64 `json:"quietSeconds"`
	// DiskFull reports less free disk space than placement keeps, so that the node takes no work. A daemon that predates it leaves it out.
	DiskFull bool `json:"diskFull,omitempty"`
}

// CloudSalvage is a node's answer to MsgCloudSalvageReq: a gzipped tar archive on the node with all of its unsaved work.
type CloudSalvage struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
	// State names the unsaved work as it was before it was packed. While MsgCloudSalvageStateReq answers the same, the archive has all of it. Empty from a daemon that does not know that request.
	State string `json:"state,omitempty"`
}
