//go:build !js

package server

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/agents/providers"
	"github.com/yldm-ai/kaji/packages/daemon/fleet/cloud"
	"github.com/yldm-ai/kaji/packages/daemon/fleet/hub"
	"github.com/yldm-ai/kaji/packages/daemon/fleet/nodecreds"
	"github.com/yldm-ai/kaji/packages/daemon/internal/childenv"
	"github.com/yldm-ai/kaji/packages/daemon/internal/gitbin"
	"github.com/yldm-ai/kaji/packages/daemon/repo/gitremote"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// NodeCredentialOptions replace the accounts that credentials come from and the computer they go to (tests).
type NodeCredentialOptions struct {
	Tokens nodecreds.Tokens
	// Account is that of nodecreds.Options.
	Account      func(ctx context.Context) error
	DeployKeys   cloud.DeployKeys
	GitHubTokens cloud.GitHubTokens
	GitIdentity  func(ctx context.Context) (string, string)
	Quotas       nodecreds.Quotas
	Node         nodecreds.NodeOptions
}

func ghConfigDir(home string) string {
	if dir := strings.TrimSpace(os.Getenv("GH_CONFIG_DIR")); dir != "" {
		return dir
	}
	if xdg := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); xdg != "" {
		return filepath.Join(xdg, "gh")
	}
	return filepath.Join(home, ".config", "gh")
}

func (d *Daemon) newNodeCredentials() *nodecreds.Manager {
	home, _ := os.UserHomeDir()
	node := nodecreds.NodeOptions{
		Dir: filepath.Join(d.cfgMgr.HomeDir(), "node-credentials"), Home: home, GHDir: ghConfigDir(home), EveryAPIFile: providers.EveryAPICredentials(),
		SignedInToGitHub: d.signedInToGitHub, Projects: d.projectRemotes, Mask: d.secrets.Mask, Changed: d.credentialsChanged,
		Control: func() string { return d.conn.fleet.Control() }, QuotaUsed: providers.SetEveryAPIQuotaUsed,
		Verify: d.everyAPIReady, Has: providers.HasProgram,
	}
	if runtime.GOOS != "windows" && !testing.Testing() {
		// Sessions inherit it. Until this computer has tokens of several owners the folder is empty, and gh is found as before.
		if dir := nodecreds.GHBinDir(node.Dir); !slices.Contains(filepath.SplitList(os.Getenv("PATH")), dir) {
			_ = os.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
		}
	}
	account := cloud.NewEveryAPI()
	o := nodecreds.Options{
		Store: d.store, Tokens: account, DeployKeys: cloud.NewGitHub(), GitHubTokens: cloud.GitHubApp{}, GitIdentity: cloud.GitIdentity,
		PoolProjects: func() []string { return d.cloudPool().Projects },
		RunTool:      runNodeTool, Hosts: credentialHosts{d}, Projects: d.projectRemotes,
		Self: d.cfgMgr.ServerID(), Logger: d.logger(), OnCredential: d.hostEvents.nodeCredential, OnQuota: d.hostEvents.nodeQuota, OnReduced: d.hostEvents.nodeReduced,
		Quotas: account, Account: account.Account,
		RestoreCloud: func(ctx context.Context, node string) error {
			if d.cloud == nil {
				return errors.New("this daemon manages no cloud nodes")
			}
			return d.cloud.RestoreToken(ctx, node, account.Key)
		},
		CloudLimit: func(node string) (float64, bool) {
			if d.cloud == nil {
				return 0, false
			}
			return d.cloud.TokenLimit(node)
		},
		Settings: func() protocol.NodeCredentials {
			// Loading the config checked them already.
			cfg := d.cfgMgr.Config()
			s, _ := cfg.NodeCredentials.Resolve()
			if !s.GitHubOff {
				if s.GitHubApp == (protocol.CloudGitHubApp{}) {
					s.GitHubApp = cfg.CloudPool.GitHubApp
				}
				if !s.ReadReposSet && cfg.CloudPool.ReadRepos != nil {
					s.ReadRepos = *cfg.CloudPool.ReadRepos
				}
			}
			if d.opts.StudioPractice || s.Automatic && testing.Testing() && d.opts.NodeCredentials == nil {
				// A test that did not ask for credentials must not spend the account of whoever runs it.
				s.Enabled, s.Automatic = false, false
			}
			return s
		},
		Paused: func() bool { return !d.isControl() },
		CloudNodes: func() ([]string, error) {
			list, err := d.store.ListCloudNodes()
			ids := make([]string, len(list))
			for i, n := range list {
				ids[i] = "cloud-" + n.Node.ID
			}
			return ids, err
		},
		Left: func() bool {
			members, err := d.store.FleetMembers()
			return err == nil && members[d.cfgMgr.ServerID()].Left()
		},
	}
	if t := d.opts.NodeCredentials; t != nil {
		o.Tokens, o.Account, o.DeployKeys, o.GitHubTokens, o.GitIdentity, o.Quotas = t.Tokens, t.Account, t.DeployKeys, t.GitHubTokens, t.GitIdentity, t.Quotas
		node.Home, node.GHDir, node.EveryAPIFile, node.SignedInToGitHub, node.CheckGH, node.Install = t.Node.Home, t.Node.GHDir, t.Node.EveryAPIFile, t.Node.SignedInToGitHub, t.Node.CheckGH, t.Node.Install
		node.QuotaUsed, node.Verify = t.Node.QuotaUsed, t.Node.Verify
	} else if d.opts.Cloud != nil {
		// A test with clouds of its own must not reach the accounts of whoever runs it.
		o.Tokens, o.DeployKeys, o.GitHubTokens, o.GitIdentity, o.Quotas = nil, d.opts.Cloud.DeployKeys, d.opts.Cloud.GitHubTokens, nil, nil
	}
	o.Node = nodecreds.NewNode(node)
	d.credNode = o.Node
	return nodecreds.NewManager(o)
}

// credentialHosts are the connected hosts as the issuer of credentials sees them.
type credentialHosts struct{ d *Daemon }

func (h credentialHosts) List() ([]protocol.ConnectedHost, error) { return h.d.listHosts() }

func (h credentialHosts) Supports(id string) bool {
	cli, _, err := h.d.conn.links.Client(id)
	return err != nil || cli.ServerInfo().Features.NodeCredentials
}

func (h credentialHosts) Call(ctx context.Context, id, msgType string, req, out any) error {
	err := h.d.conn.links.Call(ctx, id, msgType, req, out)
	if errors.Is(err, hub.ErrHostNotConnected) || errors.Is(err, client.ErrConnectionLost) {
		return fmt.Errorf("%w: %w", nodecreds.ErrUnreachable, err)
	}
	return err
}

// signedInToGitHub reports whether the user gave this computer access to GitHub, with gh or in Kaji.
func (d *Daemon) signedInToGitHub(ctx context.Context) bool {
	if st, err := d.imports.github.Status(); err == nil && st.Connected {
		return true
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	// It reads the sign-in from this computer and asks nobody.
	return exec.CommandContext(ctx, "gh", "auth", "token", "--hostname", "github.com").Run() == nil
}

// projectRemotes lists the addresses of the projects of this daemon.
func (d *Daemon) projectRemotes(context.Context) []string {
	projects, err := d.store.ListProjects()
	if err != nil {
		return nil
	}
	var out []string
	for _, p := range projects {
		if p.RemoteURL != "" {
			out = append(out, gitremote.WithoutLogin(p.RemoteURL))
		}
	}
	return out
}

// credentialsChanged has the providers of EveryAPI, and Pi, which borrows its sign-in, looked at again and everyone told.
func (d *Daemon) credentialsChanged() {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		for _, id := range []string{"pi", protocol.EveryAPIClaudeProviderID, protocol.EveryAPICodexProviderID, protocol.EveryAPIAntigravityProviderID, protocol.EveryAPIPiProviderID, protocol.EveryAPIOpenCodeProviderID, protocol.EveryAPIGrokProviderID} {
			if _, err := d.providers().Refresh(ctx, id); err != nil {
				d.logger().Debug("look at a provider after its credentials changed", "provider", id, "err", err)
			}
		}
	}()
}

// everyAPIReady has Claude Code through EveryAPI, which every node gets first, looked at anew and returns why no session can start with it.
func (d *Daemon) everyAPIReady(ctx context.Context) error {
	// Its error is in the snapshot.
	snap, _ := d.providers().Refresh(ctx, protocol.EveryAPIClaudeProviderID)
	switch {
	case snap.Status != protocol.ProviderStatusReady:
		return errors.New(cmp.Or(snap.Error, "its provider is "+string(snap.Status)))
	case snap.CatalogError != "":
		return errors.New(snap.CatalogError)
	}
	return nil
}

// maxCredential is how much a command may print as a credential, which goes to the node as a file.
const maxCredential = 1 << 20

func runNodeTool(ctx context.Context, command string, env []string) (string, error) {
	cmd := exec.CommandContext(ctx, "sh", "-c", command)
	cmd.Env = append(childenv.Environ(), env...)
	cmd.WaitDelay = time.Second
	out, problem := gitbin.NewAnswer(maxCredential), &gitbin.Messages{}
	cmd.Stdout, cmd.Stderr = out, problem
	// A process that the command left in the background may hold its output, which is not the command's failure.
	if err := cmd.Run(); err != nil && !errors.Is(err, exec.ErrWaitDelay) {
		// Not the standard output, which can hold the credential.
		text := strings.TrimSpace(problem.String())
		return "", fmt.Errorf("its command failed: %w: %s", err, text[max(len(text)-300, 0):])
	}
	if err := out.Err(nil); err != nil {
		return "", fmt.Errorf("its command printed no credential: %w", err)
	}
	return out.String(), nil
}

// handleNodeCredentialsRPC serves node.credentials.*. The requests wait for programs, so they run off the client's read loop.
func (d *Daemon) handleNodeCredentialsRPC(ctx context.Context, client *wsClient, sm protocol.SessionMessage) bool {
	serve := func(respType string, req any, fn func() (any, error)) {
		if req != nil && json.Unmarshal(sm.Data, req) != nil {
			// The parser's error could quote a credential.
			d.sendSessionReply(client, respType, sm.RequestID, nil, errors.New("the request cannot be read"))
			return
		}
		go func() {
			if d.opts.StudioPractice && req != nil {
				d.sendSessionReply(client, respType, sm.RequestID, nil, errors.New("a practice daemon takes no credentials"))
				return
			}
			data, err := fn()
			d.sendSessionReply(client, respType, sm.RequestID, data, err)
		}()
	}
	switch sm.Type {
	case protocol.MsgNodeCredentialsListReq:
		if d.passToControl(ctx, client, sm, protocol.MsgNodeCredentialsListResp) {
			return true
		}
		serve(protocol.MsgNodeCredentialsListResp, nil, func() (any, error) { return d.nodeCreds.List() })
	case protocol.MsgNodeCredentialsPrepareReq:
		var req protocol.NodePrepareRequest
		serve(protocol.MsgNodeCredentialsPrepareResp, &req, func() (any, error) { return d.credNode.Prepare(ctx, req) })
	case protocol.MsgNodeCredentialsInstallReq:
		var req protocol.NodeInstallRequest
		serve(protocol.MsgNodeCredentialsInstallResp, &req, func() (any, error) { return nil, d.credNode.Install(ctx, req) })
	case protocol.MsgNodeCredentialsQuotaReq:
		var req protocol.NodeQuotaRequest
		serve(protocol.MsgNodeCredentialsQuotaResp, &req, func() (any, error) { return nil, d.credNode.Quota(req) })
	case protocol.MsgNodeCredentialsClearReq:
		var req protocol.NodeClearRequest
		serve(protocol.MsgNodeCredentialsClearResp, &req, func() (any, error) {
			if req.Issuer == "" {
				return nil, errors.New("the issuer is missing")
			}
			return nil, d.credNode.Clear(ctx, req.Issuer)
		})
	default:
		return false
	}
	return true
}
