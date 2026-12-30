//go:build !js

package server

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/fleet/cloud"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// namedReposWait is how long work for a cloud node waits until the node can open the repositories it names. A routed session answers no ping meanwhile, so it is shorter than what a client takes for a lost connection.
const namedReposWait = 15 * time.Second

// carriesWork are the requests that tell a host what to work on.
var carriesWork = map[string]bool{
	protocol.MsgCreateWorkspaceReq: true, protocol.MsgCreateSessionReq: true, protocol.MsgSendSessionMsgReq: true,
	protocol.MsgScheduleCreateReq: true, protocol.MsgGitCloneReq: true, protocol.MsgProjectImportReq: true,
}

// openNamedRepos gives a cloud node or connected host access to the repositories that text names, before the host gets the work. They have to belong to an owner of whom this daemon has a project or who has the user's GitHub App. The node itself has no way to ask, so an agent there cannot widen its access.
//
// Callers make sure that whoever sent the work may start work on this daemon too (mayStartWork), where an agent has this computer's GitHub account anyway.
//
// Note: why the work decides, and what was rejected, is in .agents/notes/implemented/bug-fix/2026-12-28-a-cloud-node-opens-the-repositories-its-work-names.md.
func (d *Daemon) openNamedRepos(ctx context.Context, host, text string) {
	isCloud := d.cloud.OwnsHost(host)
	isNode := !isCloud && d.nodeCreds != nil && d.nodeCreds.AcceptsRepos(host)
	if !strings.Contains(text, "/") || (!isCloud && !isNode) {
		return
	}
	var owners []string
	for _, address := range append(d.projectRemotes(ctx), d.cloudPool().Projects...) {
		if owner, _, ok := strings.Cut(cloud.GitHubRepo(address), "/"); ok {
			owners = append(owners, owner)
		}
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		// It goes on when the work does not wait any longer: a later command on the node finds the access.
		ctx := context.WithoutCancel(ctx)
		if isCloud {
			owners = append(owners, d.cloud.AppOwners(ctx)...)
		} else {
			owners = append(owners, d.nodeCreds.AppOwners(ctx)...)
		}
		repos := cloud.NamedRepos(text, owners)
		if len(repos) == 0 {
			return
		}
		if isCloud {
			if err := d.cloud.OpenRepos(ctx, host, repos); err != nil {
				d.logger().Warn("a cloud node could not get access to the repositories of its work", "host", host, "repos", repos, "error", err)
			}
		} else {
			if err := d.nodeCreds.OpenRepos(ctx, host, repos); err != nil {
				d.logger().Warn("a connected host could not get access to the repositories of its work", "host", host, "repos", repos, "error", err)
			}
		}
	}()
	select {
	case <-done:
	case <-ctx.Done():
	case <-time.After(namedReposWait):
	}
}

// openReposOf is openNamedRepos for a request that goes to a host.
func (d *Daemon) openReposOf(ctx context.Context, host, msgType string, req any) {
	if !carriesWork[msgType] || (!d.cloud.OwnsHost(host) && (d.nodeCreds == nil || !d.nodeCreds.AcceptsRepos(host))) {
		return
	}
	b, err := json.Marshal(req)
	if err != nil {
		return
	}
	var work struct {
		Prompt        string `json:"prompt"`
		InitialPrompt string `json:"initialPrompt"`
		Text          string `json:"text"`
		Repo          string `json:"repo"`
	}
	if json.Unmarshal(b, &work) != nil {
		return // the host says what is wrong with it
	}
	d.openNamedRepos(ctx, host, strings.Join([]string{work.Prompt, work.InitialPrompt, work.Text, work.Repo}, "\n"))
}

// openReposOfFrame is openReposOf for a message of a routed session.
func (d *Daemon) openReposOfFrame(ctx context.Context, host, frame string) {
	var env protocol.Envelope
	if json.Unmarshal([]byte(frame), &env) != nil || env.Type != protocol.EnvelopeSession {
		return
	}
	var sm protocol.SessionMessage
	if json.Unmarshal(env.Payload, &sm) == nil {
		d.openReposOf(ctx, host, sm.Type, sm.Data)
	}
}

// mayStartWork reports whether a client can have an agent do something on this daemon.
func (s sessionPermissions) mayStartWork() bool {
	return s.covers([]protocol.DaemonPermission{protocol.PermWorkspaceWrite, protocol.PermWorkspaceManage})
}

// helloMayStartWork is mayStartWork for a routed session, whose hello can take rights away from those of its route. With limited it has to say which are left.
func helloMayStartWork(hello string, limit sessionPermissions, limited bool) bool {
	var env protocol.Envelope
	if json.Unmarshal([]byte(hello), &env) != nil || env.Type != protocol.EnvelopeHello || limited && env.Permissions == nil {
		return false
	}
	if env.Permissions != nil {
		limit &= newSessionPermissions(env.Permissions)
	}
	return limit.mayStartWork()
}
