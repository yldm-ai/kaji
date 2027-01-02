//go:build !js

package cloud

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/repo/gitremote"
	"github.com/yldm-ai/kaji/packages/daemon/repo/worktree"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
	"github.com/yldm-ai/kaji/packages/sshtunnel"
)

const (
	// providersTimeout is how long the providers of a new daemon may take to be checked.
	providersTimeout = 2 * time.Minute
	keysTimeout      = 3 * time.Minute
)

// gitSSH is the SSH command of Git on a node. GitHub ties a deploy key to one repository, so it takes the key of the one Git asks for; for another repository any key at least logs in.
const gitSSH = `#!/bin/sh
for last; do :; done
dir=$HOME/.config/kaji-node
repo=$(printf %s "$last" | cut -d ' ' -f 2 | tr -d "'" | sed 's|^/||; s|\.git$||; s|/|+|' | tr A-Z a-z)
[ -f "$dir/keys/$repo" ] || repo=$(ls "$dir/keys" | grep -v '\.pub$' | head -n 1)
exec ssh -i "$dir/keys/$repo" -o IdentitiesOnly=yes "$@"
`

const gitHubHostKey = "github.com ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl"

// openRepo gives a node a deploy key for a GitHub repository. The private key is made on the node and never leaves it.
func (m *Manager) openRepo(ctx context.Context, n *node, target sshtunnel.Target, address string) error {
	repo, spelled := gitHubRepo(address), SpelledRepo(address)
	ctx, cancel := context.WithTimeout(ctx, keysTimeout)
	defer cancel()
	id := m.record(n).Node.ID
	file := strings.ToLower(strings.ReplaceAll(repo, "/", "+"))
	out, err := m.o.Run(ctx, target, fileScript(gitSSH, `set -e
dir=~/.config/kaji-node
mkdir -p "$dir/keys" ~/.ssh
mv "$f" "$dir/git-ssh"
chmod 700 "$dir/git-ssh"
grep -qsF '`+gitHubHostKey+`' ~/.ssh/known_hosts || echo '`+gitHubHostKey+`' >>~/.ssh/known_hosts
[ -f "$dir/keys/`+file+`" ] || ssh-keygen -q -t ed25519 -N '' -C `+tokenName(id)+` -f "$dir/keys/`+file+`"
cat "$dir/keys/`+file+`.pub"`))
	if err != nil {
		return err
	}
	public := ""
	for line := range strings.Lines(out) {
		if strings.HasPrefix(line, "ssh-ed25519 ") {
			public = strings.TrimSpace(line)
		}
	}
	if public == "" {
		return errors.New("the node made no key")
	}
	if err := m.change(n, func(rec *store.CloudNodeRecord) {
		if !hasRepo(rec.DeployRepos, repo) {
			rec.DeployRepos = strings.TrimSpace(rec.DeployRepos + " " + repo)
		}
	}); err != nil {
		return err
	}
	if err := m.o.DeployKeys.RemoveKey(ctx, repo, tokenName(id)); err != nil {
		return err
	}
	if err := m.issued(m.record(n), protocol.NodeCredential{Kind: protocol.NodeCredentialGitHub, Scope: repo}); err != nil {
		return err
	}
	if err := m.o.DeployKeys.AddKey(ctx, repo, tokenName(id), public); err != nil {
		return err
	}
	m.credential(true, m.record(n).Node, protocol.NodeCredential{Kind: protocol.NodeCredentialGitHub, Scope: repo})
	_, err = m.o.Run(ctx, target, `for r in `+repo+` `+spelled+`; do git config --global --remove-section url."https://github.com/$r" 2>/dev/null; done; git config --global core.sshCommand "$HOME/.config/kaji-node/git-ssh" && git config --global --replace-all url."git@github.com:`+repo+`".insteadOf "https://github.com/`+repo+`" && { [ `+spelled+` = `+repo+` ] || git config --global --add url."git@github.com:`+repo+`".insteadOf "https://github.com/`+spelled+`"; }`+"\n")
	return err
}

// openedRepos lists the repositories that a node was given access to, whatever it opens them with.
func openedRepos(rec store.CloudNodeRecord) []string {
	repos := strings.Fields(rec.DeployRepos)
	for _, repo := range strings.Fields(rec.AppRepos) {
		if !hasRepo(rec.DeployRepos, repo) {
			repos = append(repos, repo)
		}
	}
	return repos
}

// openWithApp has the next tokens of a node open repo.
func openWithApp(rec *store.CloudNodeRecord, repo string) {
	if !slices.Contains(openedRepos(*rec), repo) {
		rec.AppRepos = strings.TrimSpace(rec.AppRepos + " " + repo)
	}
}

func hasRepo(repos, repo string) bool {
	return slices.ContainsFunc(strings.Fields(repos), func(r string) bool { return strings.EqualFold(r, repo) })
}

func noAccess(repo string, err error) string {
	return cannotPush(repo) + strings.Join(strings.Fields(err.Error()), " ") + "."
}

func cannotPush(repo string) string { return "The node cannot push to " + repo + ": " }

// accessNote returns what rec says about having no access to repo, or "".
func accessNote(rec store.CloudNodeRecord, repo string) string {
	for note := range strings.Lines(rec.NoAccess) {
		if strings.HasPrefix(note, cannotPush(repo)) {
			return strings.TrimSpace(note)
		}
	}
	return ""
}

// setAccessNote replaces what rec says about having no access to repo; "" when it has access.
func setAccessNote(rec *store.CloudNodeRecord, repo, note string) {
	var notes []string
	for old := range strings.Lines(rec.NoAccess) {
		if !strings.HasPrefix(old, cannotPush(repo)) {
			notes = append(notes, strings.TrimSpace(old))
		}
	}
	if note != "" {
		notes = append(notes, note)
	}
	rec.NoAccess = strings.Join(notes, "\n")
}

// noteAccess is setAccessNote for a node that says it in Node.Missing already.
func noteAccess(rec *store.CloudNodeRecord, repo, note string) {
	missing := rec.Node.Missing
	if old := accessNote(*rec, repo); old != "" {
		before, after, _ := strings.Cut(missing, old)
		missing = strings.TrimSpace(before) + " " + strings.TrimSpace(after)
	}
	rec.Node.Missing = strings.TrimSpace(strings.TrimSpace(missing) + " " + note)
	setAccessNote(rec, repo, note)
}

// openRepos gives a node access to those of repos that are on GitHub, and notes in NoAccess which it has none to. They may still be public. What the GitHub App opens is for equip, which has to follow.
func (m *Manager) openRepos(ctx context.Context, n *node, target sshtunnel.Target, pool protocol.CloudPool, repos []string) {
	if m.usesApp(pool) {
		if err := m.change(n, func(rec *store.CloudNodeRecord) {
			for _, address := range repos {
				if repo := gitHubRepo(address); repo != "" {
					openWithApp(rec, repo)
				}
			}
		}); err != nil {
			m.o.Logger.Warn("cloud node access not saved", "node", m.record(n).Node.ID, "error", err)
		}
		return
	}
	if pool.GitHub != protocol.CloudGitHubDeployKey || m.o.DeployKeys == nil {
		return
	}
	for _, address := range repos {
		repo := gitHubRepo(address)
		if repo == "" {
			continue
		}
		m.detail(n, "Getting access to "+repo)
		note := ""
		if err := m.openRepo(ctx, n, target, address); err != nil {
			note = noAccess(repo, err)
		}
		if err := m.change(n, func(rec *store.CloudNodeRecord) { setAccessNote(rec, repo, note) }); err != nil {
			m.o.Logger.Warn("cloud node access not saved", "node", m.record(n).Node.ID, "repo", repo, "error", err)
		}
	}
}

// cloneRepos clones repos on a linked node.
func (m *Manager) cloneRepos(ctx context.Context, n *node, repos []string) (notes []string) {
	id := m.record(n).Node.HostID
	if len(repos) == 0 {
		return nil
	}
	// An earlier try may have been interrupted after some of them.
	var have []protocol.Project
	listCtx, cancel := context.WithTimeout(ctx, callTimeout)
	err := m.o.Hosts.Call(listCtx, id, protocol.MsgProjectListReq, nil, &have)
	cancel()
	if err != nil {
		m.o.Logger.Warn("list projects of cloud node", "node", id, "error", err)
	}
	for _, repo := range repos {
		if slices.ContainsFunc(have, func(p protocol.Project) bool { return sameRepo(p.RemoteURL, repo) }) {
			continue
		}
		m.detail(n, "Cloning "+repo)
		cloneCtx, cancel := context.WithTimeout(ctx, cloneTimeout)
		err := m.o.Hosts.Call(cloneCtx, id, protocol.MsgGitCloneReq, map[string]string{"repo": repo}, nil)
		cancel()
		if err != nil {
			notes = append(notes, repo+" could not be cloned: "+err.Error()+".")
		}
	}
	return notes
}

func sameRepo(remote, repo string) bool {
	name := gitHubRepo(repo)
	return remote != "" && (gitremote.Same(remote, repo) || name != "" && gitHubRepo(remote) == name)
}

// checkProviders waits until the node's daemon has looked at the providers the node is meant for. A node with none of them would only turn work away.
func (m *Manager) checkProviders(ctx context.Context, n *node, want []string) (missing []string, err error) {
	if len(want) == 0 {
		return nil, nil
	}
	m.detail(n, "Checking the agent providers")
	ctx, cancel := context.WithTimeout(ctx, providersTimeout)
	defer cancel()
	id := m.record(n).Node.HostID
	for {
		var list []protocol.ProviderSnapshotEntry
		callCtx, cancel := context.WithTimeout(ctx, callTimeout)
		err := m.o.Hosts.Call(callCtx, id, protocol.MsgProvidersListReq, nil, &list)
		cancel()
		missing = nil
		loading := err != nil
		for _, provider := range want {
			i := slices.IndexFunc(list, func(p protocol.ProviderSnapshotEntry) bool { return p.Provider == provider })
			switch {
			case i < 0:
				missing = append(missing, provider+" (unknown to its daemon)")
			case !list[i].Enabled:
				missing = append(missing, provider+" (turned off)")
			case list[i].Status != protocol.ProviderStatusReady:
				loading = loading || list[i].Status == protocol.ProviderStatusLoading
				why := list[i].Error
				if why == "" {
					why = string(list[i].Status)
				}
				missing = append(missing, provider+" ("+why+")")
			}
		}
		if !loading || sleep(ctx, m.o.PollInterval) != nil {
			if len(missing) == len(want) {
				if err != nil {
					return nil, fmt.Errorf("the node's providers could not be checked: %w", err)
				}
				return nil, fmt.Errorf("no agent provider works on the node: %s", strings.Join(missing, "; "))
			}
			return missing, nil
		}
	}
}

// wantedProviders are those of pool that a node was given what they need for. Plain Ubuntu was chosen without any agent, and without a token nothing works through EveryAPI.
func wantedProviders(rec store.CloudNodeRecord, pool protocol.CloudPool) []string {
	if rec.Node.Spec.Image == protocol.CloudStockImage {
		return nil
	}
	return slices.DeleteFunc(slices.Clone(pool.Providers), func(id string) bool {
		return rec.TokenQuotaUSD == 0 && strings.HasPrefix(id, "everyapi-")
	})
}

// removeDeployKeys takes back the access to repositories that a node was given.
func (m *Manager) removeDeployKeys(n *node) error {
	// A Prepare that is under way may be adding a key. It stops with n.step, and its key has to be there before this looks for it.
	n.prepare.Lock()
	defer n.prepare.Unlock()
	ctx, cancel := context.WithTimeout(m.ctx, keysTimeout)
	defer cancel()
	m.endGitHubToken(ctx, n)
	rec := m.record(n)
	if rec.DeployRepos == "" || m.o.DeployKeys == nil {
		return nil
	}
	var failed []string
	var err error
	for _, repo := range strings.Fields(rec.DeployRepos) {
		if e := m.o.DeployKeys.RemoveKey(ctx, repo, tokenName(rec.Node.ID)); e != nil {
			failed = append(failed, repo)
			err = errors.Join(err, fmt.Errorf("the deploy key %s of %s could not be removed: %w", tokenName(rec.Node.ID), repo, e))
			continue
		}
		m.revoked(rec.Node.ID, protocol.NodeCredentialGitHub, repo)
		m.credential(false, rec.Node, protocol.NodeCredential{Kind: protocol.NodeCredentialGitHub, Scope: repo})
	}
	return errors.Join(err, m.save(n, func(rec *store.CloudNodeRecord) error {
		rec.DeployRepos = strings.Join(failed, " ")
		return nil
	}))
}

// nodeRepos lists what a node clones: the repository it is for and those of the pool.
func nodeRepos(spec protocol.CloudNodeSpec, pool protocol.CloudPool) []string {
	var out []string
	for _, repo := range append([]string{spec.Repo}, pool.Projects...) {
		if repo != "" && !slices.Contains(out, repo) {
			out = append(out, repo)
		}
	}
	return out
}

// Prepare gives a ready node the tools that work for another repository needs. The access to it is for OpenProject. Hosts that are no cloud nodes, and nodes that have everything, need nothing.
func (m *Manager) Prepare(ctx context.Context, host, repo string, say func(string)) error {
	return m.withReady(ctx, host, func(ctx context.Context, n *node, rec store.CloudNodeRecord) error {
		layer, err := m.missingLayer(rec, repo)
		if err != nil || layer == "" {
			return err
		}
		target, err := nodeTarget(m.dir(rec.Node.ID), rec.Node.Address)
		if err != nil {
			return err
		}
		say("Installing the tools of the image " + layer)
		if err := m.install(ctx, target, toolsTimeout, nil, layer); err != nil {
			return fmt.Errorf("the tools of the image %s could not be installed: %w", layer, err)
		}
		return m.change(n, func(rec *store.CloudNodeRecord) { rec.AddedLayers = strings.TrimSpace(rec.AddedLayers + " " + layer) })
	})
}

// OpenProject gives a ready node access to the repository of its next work, and has its token follow that work. The token may leave the owner that other work on the node needs, so only a node that takes the work gets this, or one that has to read the repository before it can answer.
func (m *Manager) OpenProject(ctx context.Context, host, repo string, say func(string)) error {
	name := gitHubRepo(repo)
	if name == "" {
		return nil
	}
	return m.withReady(ctx, host, func(ctx context.Context, n *node, rec store.CloudNodeRecord) error {
		if !m.lacksRepo(n, name) {
			return m.tokenFor(ctx, n, name)
		}
		target, err := nodeTarget(m.dir(rec.Node.ID), rec.Node.Address)
		if err != nil {
			return err
		}
		say("Getting access to " + name)
		return m.giveRepo(ctx, n, target, repo)
	})
}

// ReadsAfterOpening reports whether Git on a node can read repo only after OpenProject, because the node has no access yet.
func (m *Manager) ReadsAfterOpening(host, repo string) bool {
	n, name := m.byHost(host), gitHubRepo(repo)
	return n != nil && name != "" && m.lacksRepo(n, name)
}

// withReady calls do for a cloud node that is ready, one call at a time. Another host needs nothing. The context of do ends with the node's step too.
func (m *Manager) withReady(ctx context.Context, host string, do func(context.Context, *node, store.CloudNodeRecord) error) error {
	n := m.byHost(host)
	if n == nil {
		return nil
	}
	n.prepare.Lock()
	defer n.prepare.Unlock()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(n.step, cancel)()
	rec := m.record(n)
	if rec.Node.Phase != protocol.CloudNodeReady {
		return errors.New("the node is not ready")
	}
	return do(ctx, n, rec)
}

// lacksRepo reports whether a ready node has no access to repo, named owner/repo, and may get it.
func (m *Manager) lacksRepo(n *node, repo string) bool {
	rec, pool := m.record(n), m.o.Pool()
	if rec.Node.Phase != protocol.CloudNodeReady {
		return false
	}
	if m.usesApp(pool) {
		return !slices.Contains(openedRepos(rec), repo) || accessNote(rec, repo) != ""
	}
	return pool.GitHub == protocol.CloudGitHubDeployKey && m.o.DeployKeys != nil && (!hasRepo(rec.DeployRepos, repo) || accessNote(rec, repo) != "")
}

// giveRepo gives a ready node access to the GitHub repository at address, to Git and to gh. What fails is noted at the node and is no error: the repository may be public, so a clone can still work. The caller holds n.prepare.
func (m *Manager) giveRepo(ctx context.Context, n *node, target sshtunnel.Target, address string) error {
	name, note := gitHubRepo(address), ""
	if m.usesApp(m.o.Pool()) {
		if err := m.change(n, func(rec *store.CloudNodeRecord) {
			openWithApp(rec, name)
			rec.TokenRepository = name
		}); err != nil {
			return err
		}
		n.accessRetry = time.Time{}
		m.equip(ctx, n, target)
		return nil
	}
	if err := m.openRepo(ctx, n, target, address); err != nil {
		m.o.Logger.Warn("cloud node without access to a repository", "node", m.record(n).Node.ID, "repo", name, "error", err)
		note = noAccess(name, err)
	}
	if err := m.change(n, func(rec *store.CloudNodeRecord) {
		noteAccess(rec, name, note)
		if name != "" {
			rec.TokenRepository = name
		}
	}); err != nil {
		return err
	}
	n.accessRetry = time.Time{}
	m.equip(ctx, n, target)
	return nil
}

// missingLayer returns the image layer that the project of repo names or shows by its files, when the node started from one of Kaji's layers and has not got that one.
func (m *Manager) missingLayer(rec store.CloudNodeRecord, repo string) (string, error) {
	if !slices.Contains(protocol.CloudImageLayers, rec.Node.Spec.Image) {
		return "", nil
	}
	dir, err := m.o.Project("", repo)
	if err != nil || dir == "" {
		return "", err
	}
	project, err := worktree.LoadCloud(dir)
	if err != nil {
		return "", err
	}
	layer := project.Image
	if layer == "" {
		layer, _ = detectLayer(dir)
	}
	if !slices.Contains(protocol.CloudImageLayers, layer) || slices.Contains(provisionLayers(rec.Node.Spec.Image), layer) || slices.Contains(strings.Fields(rec.AddedLayers), layer) {
		return "", nil
	}
	return layer, nil
}

// Placeable reports whether placement may choose a host. A node that is not ready would turn work away, and an exclusive one takes only work that names it.
func (m *Manager) Placeable(host string) bool {
	n := m.byHost(host)
	if n == nil {
		return true
	}
	rec := m.record(n)
	return rec.Node.Phase == protocol.CloudNodeReady && !rec.Node.Spec.Exclusive
}

// ShouldAnswer reports whether a connected host is a cloud node that is up as far as is known, and not one that is stopped, starts or is destroyed.
func (m *Manager) ShouldAnswer(host string) bool {
	n := m.byHost(host)
	return n != nil && m.record(n).Node.Phase == protocol.CloudNodeReady
}

func (m *Manager) byHost(host string) *node {
	id, ok := strings.CutPrefix(host, "cloud-")
	if !ok {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.nodes[id]
}
