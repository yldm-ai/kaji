//go:build !js

package mcp

import (
	"cmp"
	"context"
	"encoding/json"
	"strings"
	"sync"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// RemoteHosts lets orchestration tools delegate to connected hosts over the daemon's persistent host links (Paseo session MCP list_hosts + serverId).
type RemoteHosts interface {
	// ListHosts returns saved hosts with live link status.
	ListHosts() ([]protocol.ConnectedHost, error)
	// AllHosts returns those too that only the control computer reaches, unless the caller is limited.
	AllHosts(ctx context.Context) ([]protocol.ConnectedHost, error)
	// IsLocal reports whether serverID names this daemon (including empty).
	IsLocal(serverID string) bool
	// Call forwards one session RPC to the host and decodes its response.
	Call(ctx context.Context, serverID, msgType string, req, out any) error
	// ImportProject returns the host's project of the repository at remoteURL, which the host clones when it has none.
	ImportProject(ctx context.Context, serverID, remoteURL string) (projectID string, err error)
}

// Placer creates a workspace with its session on the least loaded host.
type Placer func(ctx context.Context, req protocol.CreateWorkspaceRequest) (protocol.CreateWorkspaceResponse, error)

// serverAuto is the server_id that lets the daemon choose the host.
const serverAuto = "auto"

type remoteHostsRef struct {
	mu    sync.RWMutex
	hosts RemoteHosts
	place Placer
}

func (r *remoteHostsRef) get() RemoteHosts {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.hosts
}

// SetRemoteHosts wires connected-host delegation into the orchestration tools.
func (s *Server) SetRemoteHosts(h RemoteHosts) {
	s.remote.mu.Lock()
	s.remote.hosts = h
	s.remote.mu.Unlock()
}

// SetPlacer wires server_id "auto" of create_session.
func (s *Server) SetPlacer(p Placer) {
	s.remote.mu.Lock()
	s.remote.place = p
	s.remote.mu.Unlock()
}

func (r *remoteHostsRef) placer() Placer {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.place
}

func (r *remoteHostsRef) isLocal(serverID string) bool {
	h := r.get()
	return serverID == "" || h == nil || h.IsLocal(serverID)
}

// host returns the serverId and the name of the host that ref names: ref itself when it is not known.
func (r *remoteHostsRef) host(ref string) (serverID, name string) {
	if h := r.get(); h != nil {
		hosts, _ := h.AllHosts(context.Background())
		for _, host := range hosts {
			if ref == host.ID || ref == host.ServerID || strings.EqualFold(ref, host.Name) {
				return cmp.Or(host.ServerID, host.ID), cmp.Or(host.Name, host.ID)
			}
		}
	}
	return ref, ref
}

// subagent is what the lead's daemon keeps of a session that the lead starts on the host ref.
func (r *remoteHostsRef) subagent(ref, sessionID, leadID, operation, title, prompt string) store.RemoteSubagent {
	serverID, name := r.host(ref)
	return store.RemoteSubagent{ServerID: serverID, HostName: name, SessionID: sessionID, LeadSessionID: leadID, Operation: operation, Title: title, LastPrompt: protocol.PreviewText(prompt), CreatedAt: time.Now().UTC()}
}

// forward runs a tool on a remote host when serverID names one; ok is false when the call should run locally.
func (r *remoteHostsRef) forward(ctx context.Context, serverID, msgType string, req any) (*sdkmcp.CallToolResult, bool, error) {
	if r.isLocal(serverID) {
		return nil, false, nil
	}
	var out json.RawMessage
	if err := r.get().Call(ctx, serverID, msgType, req, &out); err != nil {
		return nil, true, err
	}
	return jsonTextResult(out), true, nil
}

type listHostsInput struct{}

type hostSummary struct {
	ServerID string `json:"serverId"`
	ID       string `json:"id"`
	Name     string `json:"name"`
	Status   string `json:"status"`
	Version  string `json:"version,omitempty"`
	Error    string `json:"error,omitempty"`
	// Machine is the host's CPU, memory, disk, battery and idle status, so an orchestrator can pick an idle host.
	Machine *protocol.MachineStatus `json:"machine,omitempty"`
	// NeedsUpdate marks an online host whose Kaji predates machine.status.
	NeedsUpdate bool `json:"needsUpdate,omitempty"`
}

// machineStatusTimeout bounds each host's machine.status call, which runs pmset and ioreg on macOS. It leaves time to go through the control computer after a host did not answer directly.
const machineStatusTimeout = 8 * time.Second

// fillMachineStatus asks every online host for its machine status in parallel. A host that does not answer says so in its summary.
func fillMachineStatus(ctx context.Context, h RemoteHosts, out []hostSummary) {
	var wg sync.WaitGroup
	for i := range out {
		if out[i].Status != "online" {
			continue
		}
		wg.Add(1)
		go func(s *hostSummary) {
			defer wg.Done()
			cctx, cancel := context.WithTimeout(ctx, machineStatusTimeout)
			defer cancel()
			var raw json.RawMessage
			if err := h.Call(cctx, cmp.Or(s.ID, s.ServerID), protocol.MsgMachineStatusReq, nil, &raw); err != nil {
				if s.NeedsUpdate = protocol.IsUnsupportedRPCError(err); !s.NeedsUpdate {
					s.Error = "did not answer: " + err.Error()
				}
				return
			}
			if st, err := protocol.ParseMachineStatus(raw); err == nil {
				s.Machine = &st
			}
		}(&out[i])
	}
	wg.Wait()
}

func registerRemoteHostTools(c *catalog, remote *remoteHostsRef) {
	addTool(c, protocol.KajiToolGroupOrchestration, &sdkmcp.Tool{
		Name:        "list_hosts",
		Description: "List connected Kaji hosts this daemon can delegate to, those that only the control computer reaches too, with each online host's machine status (cores, CPU busy percent, load, available memory, free disk, battery, seconds since the last keyboard or mouse input, running sessions) to help pick an idle host; create_session with server_id \"auto\" picks the least loaded one by itself. A host that did not answer has an error. For the sessions of all hosts call list_sessions once with server_id \"all\". Pass a host's serverId as server_id to list_workspaces, list_sessions, create_session, send_session_message, wait_for_session or stop_session to act on that host.",
	}, func(ctx context.Context, req *sdkmcp.CallToolRequest, in listHostsInput) (*sdkmcp.CallToolResult, any, error) {
		h := remote.get()
		out := []hostSummary{}
		if h != nil {
			hosts, err := h.AllHosts(ctx)
			if err != nil {
				return nil, nil, err
			}
			for _, x := range hosts {
				out = append(out, hostSummary{ServerID: x.ServerID, ID: x.ID, Name: x.Name, Status: x.Status, Version: x.Version, Error: x.Error})
			}
			fillMachineStatus(ctx, h, out)
		}
		return jsonTextResult(out), nil, nil
	})
}
