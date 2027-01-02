package protocol

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	// MsgNodeCredentialsListReq lists every credential this daemon ever issued to a node. No message returns one.
	MsgNodeCredentialsListReq  = "node.credentials.list.request"
	MsgNodeCredentialsListResp = "node.credentials.list.response"
	// MsgNodeCredentialsPrepareReq asks a node what it lacks. It makes a key pair for each repository named and returns the public halves.
	MsgNodeCredentialsPrepareReq  = "node.credentials.prepare.request"
	MsgNodeCredentialsPrepareResp = "node.credentials.prepare.response"
	// MsgNodeCredentialsInstallReq hands credentials to the node they were issued for.
	MsgNodeCredentialsInstallReq  = "node.credentials.install.request"
	MsgNodeCredentialsInstallResp = "node.credentials.install.response"
	// MsgNodeCredentialsClearReq makes a node delete what an issuer gave it.
	MsgNodeCredentialsClearReq  = "node.credentials.clear.request"
	MsgNodeCredentialsClearResp = "node.credentials.clear.response"
)

// NodeCredentialsConfig says which credentials of their own this daemon issues to its connected hosts. It is only set in config.yaml: it spends money and gives access to repositories.
type NodeCredentialsConfig struct {
	// Enabled is the one approval for all nodes, those that join later included. Without a value they get what EveryAPI needs and nothing else, see NodeCredentials.Automatic. Turning it off revokes what was issued.
	Enabled *bool `yaml:"enabled,omitempty"`
	// EveryAPIQuotaUSD is what one node may spend in 30 days; 0 gives nodes no token. UnlimitedEveryAPIQuotaUSD, or no value, sets no limit.
	EveryAPIQuotaUSD *float64 `yaml:"everyapi_quota_usd,omitempty"`
	// GitHub is deploy_key, the default, or off. While there is a GitHubApp no key is added: hosts keep those that they have, and get tokens of the app for everything else.
	GitHub string `yaml:"github,omitempty"`
	// GitHubApp is an app of the user, installed on the repositories of the nodes. With it each connected host gets an installation token of its own that signs gh in and lets Git push over HTTPS. When left out, cloud_pool.github_app is used if configured.
	GitHubApp CloudGitHubApp `yaml:"github_app,omitempty"`
	// ReadRepos are further GitHub repositories, as owner/repo, that every connected host may read with a read-only token of GitHubApp, such as private Go modules. When left out, cloud_pool.read_repos is used if configured.
	ReadRepos *[]string `yaml:"read_repos,omitempty"`
	// Repos are GitHub repositories, as owner/repo, that every node may read and push to. A node also gets access to the projects it shares with this daemon.
	Repos []string `yaml:"repos,omitempty"`
	// InstallAgents installs the EveryAPI CLI and the agents it starts for Kaji on a node that lacks them, unless QuotaUSD is 0. It is on unless set to false.
	InstallAgents *bool `yaml:"install_agents,omitempty"`
	// Tools issue the credentials of anything else.
	Tools []NodeToolCredential `yaml:"tools,omitempty"`
}

// NodeToolCredential issues a credential with commands on the issuing daemon's computer. Both get KAJI_CREDENTIAL_NAME, which is new for each credential, KAJI_NODE_NAME and KAJI_EXPIRES_AT, in Unix seconds.
type NodeToolCredential struct {
	Name string `yaml:"name"`
	// Issue prints what goes into File on the node.
	Issue string `yaml:"issue"`
	// Revoke ends the credential. It has to succeed when there is none.
	Revoke string `yaml:"revoke"`
	// File is below the home folder of the node, such as .npmrc. A file that Kaji did not write stays.
	File string `yaml:"file"`
}

// NodeCredentials are the settings in force.
type NodeCredentials struct {
	Enabled bool
	// Automatic means that nobody chose: nodes get the programs and a token of EveryAPI while this computer has an account there, and a GitHub App token when an app is configured, but no deploy keys and no other tools.
	Automatic     bool
	QuotaUSD      float64
	DeployKeys    bool
	GitHubOff     bool
	GitHubApp     CloudGitHubApp
	ReadRepos     []string
	ReadReposSet  bool
	Repos         []string
	InstallAgents bool
	Tools         []NodeToolCredential
}

const (
	// NodeCredentialRenew is how long a node uses an EveryAPI token before it gets the next one, with a new quota if it has one.
	NodeCredentialRenew = 30 * 24 * time.Hour
	// NodeCredentialTTL is how long a credential lasts. The rest after NodeCredentialRenew lets running sessions end with the token they started with.
	NodeCredentialTTL = 37 * 24 * time.Hour
)

func isGitHubRepoChar(c byte) bool {
	return (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '.' || c == '_' || c == '-'
}

func isGitHubRepoName(s string) bool {
	slash := strings.IndexByte(s, '/')
	if slash <= 0 || slash >= len(s)-1 {
		return false
	}
	for i := 0; i < slash; i++ {
		if !isGitHubRepoChar(s[i]) {
			return false
		}
	}
	for i := slash + 1; i < len(s); i++ {
		if !isGitHubRepoChar(s[i]) {
			return false
		}
	}
	return true
}

func isNodeToolName(s string) bool {
	if len(s) == 0 || len(s) > 20 {
		return false
	}
	c0 := s[0]
	if !((c0 >= 'a' && c0 <= 'z') || (c0 >= '0' && c0 <= '9')) {
		return false
	}
	for i := 1; i < len(s); i++ {
		c := s[i]
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-') {
			return false
		}
	}
	return true
}

// Resolve checks the settings and fills in the defaults.
func (c NodeCredentialsConfig) Resolve() (NodeCredentials, error) {
	out := NodeCredentials{
		Enabled: c.Enabled == nil || *c.Enabled, Automatic: c.Enabled == nil, QuotaUSD: UnlimitedEveryAPIQuotaUSD,
		DeployKeys: c.GitHub != CloudGitHubOff, GitHubOff: c.GitHub == CloudGitHubOff, GitHubApp: c.GitHubApp,
		ReadReposSet: c.ReadRepos != nil, InstallAgents: c.InstallAgents == nil || *c.InstallAgents, Tools: c.Tools,
	}
	var err error
	if c.EveryAPIQuotaUSD != nil {
		out.QuotaUSD = *c.EveryAPIQuotaUSD
	}
	if !validEveryAPIQuota(out.QuotaUSD) {
		err = errors.New("node_credentials.everyapi_quota_usd must be an amount in US dollars, -1 for no limit, or 0 for no token")
	}
	if c.GitHub != "" && c.GitHub != CloudGitHubDeployKey && c.GitHub != CloudGitHubOff {
		err = errors.Join(err, fmt.Errorf("node_credentials.github must be %s or %s", CloudGitHubDeployKey, CloudGitHubOff))
	}
	if c.GitHubApp != (CloudGitHubApp{}) && (c.GitHubApp.ID <= 0 || c.GitHubApp.KeyFile == "") {
		err = errors.Join(err, errors.New("node_credentials.github_app needs both id, the App ID, and key_file, its private key"))
	}
	if c.ReadRepos != nil && len(*c.ReadRepos) > 0 {
		out.ReadRepos = make([]string, 0, len(*c.ReadRepos))
		for _, repo := range *c.ReadRepos {
			if !isGitHubRepoName(repo) {
				err = errors.Join(err, fmt.Errorf("node_credentials.read_repos: %q is not a GitHub repository as owner/repo", repo))
				continue
			}
			dup := false
			for _, r := range out.ReadRepos {
				if strings.EqualFold(r, repo) {
					dup = true
					break
				}
			}
			if !dup {
				out.ReadRepos = append(out.ReadRepos, repo)
			}
		}
		if len(out.ReadRepos) == 0 {
			out.ReadRepos = nil
		}
	}
	if len(c.Repos) > 0 {
		out.Repos = make([]string, 0, len(c.Repos))
		for _, repo := range c.Repos {
			if !isGitHubRepoName(repo) {
				err = errors.Join(err, fmt.Errorf("node_credentials.repos: %q is not a GitHub repository as owner/repo", repo))
				continue
			}
			dup := false
			for _, r := range out.Repos {
				if strings.EqualFold(r, repo) {
					dup = true
					break
				}
			}
			if !dup {
				out.Repos = append(out.Repos, repo)
			}
		}
		if len(out.Repos) == 0 {
			out.Repos = nil
		}
	}
	if len(c.Tools) > 0 {
		names := make(map[string]bool, len(c.Tools))
		files := make(map[string]bool, len(c.Tools))
		for _, t := range c.Tools {
			switch {
			case !isNodeToolName(t.Name) || names[t.Name]:
				err = errors.Join(err, fmt.Errorf("node_credentials.tools: %q needs a name of its own in lower case letters, digits and -, up to 20", t.Name))
			case strings.TrimSpace(t.Issue) == "" || strings.TrimSpace(t.Revoke) == "":
				err = errors.Join(err, fmt.Errorf("node_credentials.tools: %s needs a command for issue and one for revoke", t.Name))
			case !ValidNodeFile(t.File) || files[t.File]:
				err = errors.Join(err, fmt.Errorf("node_credentials.tools: %s needs a file of its own below the home folder, such as .npmrc", t.Name))
			}
			names[t.Name], files[t.File] = true, true
		}
	}
	return out, err
}

// ValidNodeFile reports whether path names a file below a home folder. Slashes separate its parts on every system.
func ValidNodeFile(path string) bool {
	if path == "" || strings.ContainsAny(path, "\\:\x00\r\n") {
		return false
	}
	for part := range strings.SplitSeq(path, "/") {
		if part == "" || part == "." || part == ".." {
			return false
		}
	}
	return true
}

// Kinds of a NodeCredential.
const (
	NodeCredentialEveryAPI = "everyapi"
	NodeCredentialGitHub   = "github"
	NodeCredentialTool     = "tool"
	// NodeCredentialGitHubToken lets a cloud node or connected host open and merge pull requests, and push over HTTPS where it has no deploy key. It is one token after another, each for an hour, as long as the node is in the fleet.
	NodeCredentialGitHubToken = "github_token"
)

// NodeCredential is one credential a node was given, without its value. It stays listed after its end.
type NodeCredential struct {
	ID string `json:"id"`
	// Node is the serverId of the node, or the host ID of a cloud node.
	Node     string `json:"node"`
	NodeName string `json:"nodeName,omitempty"`
	Kind     string `json:"kind"`
	// Name is what the service that issued it calls it: the name of the token or the title of the deploy key.
	Name string `json:"name"`
	// Scope is the repository of a deploy key or GitHub token, or the name of a tool.
	Scope string `json:"scope,omitempty"`
	// LimitUSD is what a token may spend, or UnlimitedEveryAPIQuotaUSD.
	LimitUSD float64 `json:"limitUsd,omitempty"`
	// LeftUSD is what it had left when the issuer last looked, and Quota whether that is little.
	LeftUSD  *float64       `json:"leftUsd,omitempty"`
	Quota    NodeQuotaState `json:"quota,omitempty"`
	IssuedAt time.Time      `json:"issuedAt"`
	// ExpiresAt is when it ends unless it is renewed. The deploy key of a cloud node has none, as it ends with the machine.
	ExpiresAt time.Time `json:"expiresAt,omitzero"`
	// InstalledAt is when the node had it. One without is revoked and issued again.
	InstalledAt *time.Time `json:"installedAt,omitempty"`
	// Replaced means that the node has a newer one, and this one lasts for what still runs with it.
	Replaced  bool       `json:"replaced,omitempty"`
	RevokedAt *time.Time `json:"revokedAt,omitempty"`
	// Reason says why it was revoked, and Error why that failed so far.
	Reason string `json:"reason,omitempty"`
	Error  string `json:"error,omitempty"`
}

// Live reports whether the credential may still work.
func (c NodeCredential) Live() bool { return c.RevokedAt == nil }

// NodeCredentialState is what the issuing daemon found at a node.
type NodeCredentialState struct {
	Node string `json:"node"`
	Name string `json:"name,omitempty"`
	// Own lists what the node has from its user and Kaji leaves alone: everyapi or github.
	Own []string `json:"own,omitempty"`
	// Missing says what the node could not be given and why.
	Missing []string `json:"missing,omitempty"`
	// Ready means that the node itself found its agent through EveryAPI ready for sessions. An older one does not say.
	Ready bool `json:"ready,omitempty"`
	// GitHubReady means that gh is signed in on the node with Kaji's GitHub App token.
	GitHubReady bool      `json:"githubReady,omitempty"`
	CheckedAt   time.Time `json:"checkedAt"`
}

// NodeCredentialList is the answer to MsgNodeCredentialsListReq, the newest credential first.
type NodeCredentialList struct {
	Enabled bool `json:"enabled"`
	// Automatic is that of NodeCredentials.
	Automatic   bool                  `json:"automatic,omitempty"`
	Nodes       []NodeCredentialState `json:"nodes"`
	Credentials []NodeCredential      `json:"credentials"`
}

// NodePrepareRequest is what an issuer means to give a node.
type NodePrepareRequest struct {
	// Issuer is the serverId of the issuing daemon. A node takes credentials from one.
	Issuer    string   `json:"issuer"`
	EveryAPI  bool     `json:"everyapi,omitempty"`
	Agents    bool     `json:"agents,omitempty"`
	GitHubApp bool     `json:"githubApp,omitempty"`
	Repos     []string `json:"repos,omitempty"`
	// Verify asks whether sessions through EveryAPI can start there now.
	Verify bool `json:"verify,omitempty"`
}

// NodePrepareResponse says what the node has.
type NodePrepareResponse struct {
	// OwnEveryAPI, OwnGitHub and OwnGH mean that its user signed in there.
	OwnEveryAPI bool `json:"ownEveryapi,omitempty"`
	OwnGitHub   bool `json:"ownGithub,omitempty"`
	OwnGH       bool `json:"ownGh,omitempty"`
	// HasEveryAPI, HasGitHubToken, HasGitIdentity, HasReadOwners, HasRepos and HasFiles are what the issuer gave the node (or what the node already has) and is still there.
	HasEveryAPI         bool     `json:"hasEveryapi,omitempty"`
	SupportsGitHubToken bool     `json:"supportsGithubToken,omitempty"`
	HasGitHubToken      bool     `json:"hasGithubToken,omitempty"`
	HasGitIdentity      bool     `json:"hasGitIdentity,omitempty"`
	HasReadOwners       []string `json:"hasReadOwners,omitempty"`
	HasRepos            []string `json:"hasRepos,omitempty"`
	HasFiles            []string `json:"hasFiles,omitempty"`
	// EndsReadTokens is whether the node knows NodeInstallRequest.EndReadOwners.
	EndsReadTokens bool `json:"endsReadTokens,omitempty"`
	// SupportsOwnerTokens is whether the node takes NodeInstallRequest.OwnerTokens, and HasOwnerTokens are the owners whose token it has.
	SupportsOwnerTokens bool     `json:"supportsOwnerTokens,omitempty"`
	HasOwnerTokens      []string `json:"hasOwnerTokens,omitempty"`
	// Projects are the addresses of the node's repositories.
	Projects []string `json:"projects,omitempty"`
	// Keys are the public keys of the repositories asked for.
	Keys map[string]string `json:"keys,omitempty"`
	// Missing says what could not be installed, and with Verify also why sessions through EveryAPI cannot start.
	Missing []string `json:"missing,omitempty"`
	// Ready answers Verify.
	Ready bool `json:"ready,omitempty"`
}

// NodeInstallRequest carries secrets. It only goes over a link that nobody can read.
type NodeInstallRequest struct {
	Issuer   string           `json:"issuer"`
	EveryAPI *NodeEveryAPIKey `json:"everyapi,omitempty"`
	// GitHubToken signs gh in and lets Git push over HTTPS where the node has no deploy key.
	GitHubToken *NodeGitHubToken `json:"githubToken,omitempty"`
	// ReadTokens let Git read private repositories over HTTPS, by owner.
	ReadTokens []NodeGitHubReadToken `json:"readTokens,omitempty"`
	// OwnerTokens are for the repositories of further owners, as GitHubToken works for one. Git and gh take them for what belongs to that owner. EndOwners are the owners whose token the node deletes.
	OwnerTokens []NodeGitHubReadToken `json:"ownerTokens,omitempty"`
	EndOwners   []string              `json:"endOwners,omitempty"`
	// EndReadOwners are the owners whose read-only token the node deletes, as it has no use for it any more.
	EndReadOwners []string `json:"endReadOwners,omitempty"`
	// GitIdentity sets user.name and user.email when the node has none.
	GitIdentity *NodeGitIdentity `json:"gitIdentity,omitempty"`
	// Repos lists repositories whose deploy key works now.
	Repos []string   `json:"repos,omitempty"`
	Files []NodeFile `json:"files,omitempty"`
}

// NodeGitHubToken is a short-lived GitHub App installation token for gh and HTTPS Git access.
type NodeGitHubToken struct {
	Login string `json:"login"`
	Token string `json:"token"`
	// PushRepos are owner/repo names (with any alternate casing) that Git may push to over HTTPS with Token.
	PushRepos []string `json:"pushRepos,omitempty"`
}

// NodeGitHubReadToken is a short-lived GitHub App token for repositories of one owner, read-only in NodeInstallRequest.ReadTokens.
type NodeGitHubReadToken struct {
	Owner string   `json:"owner"`
	Token string   `json:"token"`
	Repos []string `json:"repos"`
}

// NodeGitIdentity is the commit author to set when the node has none.
type NodeGitIdentity struct {
	Name  string `json:"name"`
	Email string `json:"email"`
}

// NodeEveryAPIKey is a token and the gateway that takes it.
type NodeEveryAPIKey struct {
	Gateway string `json:"gateway"`
	Key     string `json:"key"`
}

// NodeFile is a file below the node's home folder.
type NodeFile struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}

// NodeClearRequest names the issuer whose credentials the node deletes.
type NodeClearRequest struct {
	Issuer string `json:"issuer"`
}
