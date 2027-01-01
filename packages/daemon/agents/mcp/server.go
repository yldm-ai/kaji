//go:build !js

package mcp

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/yldm-ai/kaji/packages/daemon/agents/profiles"
	"github.com/yldm-ai/kaji/packages/daemon/agents/prompts"
	"github.com/yldm-ai/kaji/packages/daemon/agents/session"
	"github.com/yldm-ai/kaji/packages/daemon/agents/session/prwatch"
	"github.com/yldm-ai/kaji/packages/daemon/automation/boards"
	"github.com/yldm-ai/kaji/packages/daemon/automation/bots"
	"github.com/yldm-ai/kaji/packages/daemon/automation/workflows"
	"github.com/yldm-ai/kaji/packages/daemon/media/canvas"
	"github.com/yldm-ai/kaji/packages/daemon/media/picturemaker"
	"github.com/yldm-ai/kaji/packages/daemon/repo/git"
	"github.com/yldm-ai/kaji/packages/daemon/repo/review"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// ExtendedDeps wires optional daemon subsystems (profiles, workflows, browser automation, workspaces, terminals, scripts, schedules, providers) into MCP tools.
type ExtendedDeps struct {
	Profiles  *profiles.Manager
	Workflows *workflows.Engine
	Browser   BrowserTools
	// Computer backs the computer_* tools, with which a session operates this computer; nil makes them report computer use as off.
	Computer ComputerTools
	// Ops runs workspace, terminal, script, schedule and provider operations; nil leaves those tools out.
	Ops DaemonOps
	// MachineStatus reads this host's live load for placing swarm workers; nil counts as idle.
	MachineStatus func(ctx context.Context) protocol.MachineStatus
	// HostLoad reads this host's labels and taints for the same purpose; nil means it has none.
	HostLoad func(ctx context.Context) protocol.HostLoad
	// Config returns the live daemon config used for tool group and per-provider tool policies; nil enables every tool.
	Config func() protocol.DaemonConfig
	// ChangeRequests backs the subscribe_change_request / unsubscribe_change_request tools.
	ChangeRequests *prwatch.Watches
	// Canvases backs swarms that paint, canvas_look and canvas_draw; nil leaves them out.
	Canvases *canvas.Boards
	// Locks backs acquire_lock, release_lock, renew_lock and list_locks; nil leaves them out.
	Locks LockService
	// Boards backs the Kanban board tools; nil leaves them out.
	Boards *boards.Dispatcher
	// Bots backs the Orca Bots tools; nil leaves them out.
	Bots *bots.Service
	// Prompts backs list_prompts and run_prompt; nil leaves them out.
	Prompts *prompts.Library
	// Cloudflare backs cloudflare_* tools using the daemon's sealed Cloudflare credential; nil leaves them out.
	Cloudflare CloudflareService
	// Pictures gives make_picture the service the user set up, with its key; nil leaves the tool out.
	Pictures func() (picturemaker.Service, error)
	// Reviews backs run_review and the reviewer's add_review_note and finish_review; nil leaves them out.
	Reviews *review.Runner
	// Principal re-reads an outside client's access principal at call time; ok is false once it is revoked or expired. Nil trusts the principal fixed at session start.
	Principal func(id string) (protocol.AccessPrincipal, bool)
	// Record prepares an entry of the access log and returns what writes it when the error is nil. Nil keeps none.
	Record func(by protocol.AccessActor, e protocol.AccessLogEntry) func(error)
	// ReadDir reports why a principal without workspace.write may not read dir. Nil refuses every directory such a principal names.
	ReadDir func(ctx context.Context, dir string) error
}

// LockService coordinates session locks across the local daemon or fleet hub.
type LockService interface {
	List(ctx context.Context) ([]protocol.SessionLock, error)
	Acquire(ctx context.Context, req protocol.SessionLockRequest) (protocol.SessionLockAcquireResult, error)
	Release(ctx context.Context, req protocol.SessionLockRequest) (protocol.SessionLockReleaseResult, error)
	Renew(ctx context.Context, req protocol.SessionLockRequest) (protocol.SessionLockRenewResult, error)
	Waiting(sessionID string) (string, bool)
}

// DaemonOps is the daemon-level surface the session tools need beyond the session manager.
type DaemonOps interface {
	CreateWorkspace(ctx context.Context, req protocol.CreateWorkspaceRequest) (protocol.CreateWorkspaceResponse, error)
	RenameWorkspace(workspaceID, title string) (protocol.Workspace, error)
	// RegenerateWorkspaceTitle replaces the workspace title with a generated one, refusing a user-set title unless force.
	RegenerateWorkspaceTitle(ctx context.Context, workspaceID string, force bool) (protocol.Workspace, error)
	ArchiveWorkspace(ctx context.Context, workspaceID string, removeWorktree bool) (protocol.Workspace, error)
	SetWorkspaceSnooze(req protocol.WorkspaceSnoozeRequest) (protocol.Workspace, error)
	SetWorkspaceStatus(req protocol.WorkspaceStatusRequest) (protocol.Workspace, error)
	SetWorkspaceMute(req protocol.WorkspaceMuteRequest) (protocol.Workspace, error)
	// EditWorkspaceLabels adds and removes a workspace's labels by name, creating the labels a new name needs.
	EditWorkspaceLabels(req protocol.WorkspaceLabelsEditRequest) (protocol.WorkspaceLabelsEditResponse, error)

	ListTerminals(workspaceID string) []protocol.TerminalInfo
	CreateTerminal(req protocol.CreateTerminalRequest) (protocol.TerminalInfo, error)
	KillTerminal(terminalID string) error
	CaptureTerminal(terminalID string) (string, error)
	WriteTerminal(terminalID string, data []byte) error

	ListScripts(workspaceID, cwd string) ([]protocol.ScriptStatus, error)
	StartScript(workspaceID, cwd, scriptID string) (protocol.ScriptStatus, error)
	StopScript(workspaceID, cwd, scriptID string) error

	ListSchedules() ([]protocol.Schedule, error)
	CreateSchedule(sc protocol.Schedule) (protocol.Schedule, error)
	UpdateSchedule(sc protocol.Schedule) (protocol.Schedule, error)
	DeleteSchedule(id string) error
	ScheduleLogs(id string, limit int) ([]protocol.ScheduleRun, error)
	RunScheduleOnce(id string) (protocol.ScheduleRun, error)
	// NotifyScheduleRun flags the session's running scheduled run as alerted and raises attention with message.
	NotifyScheduleRun(sessionID, message string) (protocol.ScheduleRun, error)
	// ScheduleWebhookEndpoint returns the inbound webhook endpoint of a schedule with a webhook trigger.
	ScheduleWebhookEndpoint(scheduleID string) (protocol.WebhookEndpoint, bool, error)

	ProviderSnapshots(ctx context.Context) []protocol.ProviderSnapshotEntry
}

type sessionCacheKey struct {
	principalID    string
	hasPrincipal   bool
	principalMode  string
	permMask       uint64
	principalPerms string
	disabledMask   uint64
	disabledGroups string
	hasBrowser     bool
	hasComputer    bool
	hasOps         bool
	hasCloudflare  bool
	hasLocks       bool
	makesPictures  bool
	profiles       *profiles.Manager
	workflows      *workflows.Engine
	changeRequests *prwatch.Watches
	canvases       *canvas.Boards
	boards         *boards.Dispatcher
	bots           *bots.Service
	prompts        *prompts.Library
	reviews        *review.Runner

	// Caller-scoped tool shape fields (all zero for callerID == "").
	hasCaller      bool
	hasCallerSnap  bool
	isReview       bool
	isAdvisor      bool
	hasParent      bool
	inSwarm        bool
	swarmRelay     bool
	canvasMode     uint8 // 0=none, 1=lead, 2=painter
	hasBotID       bool
	botRole        string
	policyDisabled bool
	policyDeferred bool
	policyDisTools string
}

const maxCachedSessionServers = 64

func permBit(p protocol.DaemonPermission) uint64 {
	switch p {
	case protocol.PermDaemonRead:
		return 1 << 0
	case protocol.PermDaemonManage:
		return 1 << 1
	case protocol.PermTunnelManage:
		return 1 << 2
	case protocol.PermAccessManage:
		return 1 << 3
	case protocol.PermWorkspaceRead:
		return 1 << 4
	case protocol.PermWorkspaceWrite:
		return 1 << 5
	case protocol.PermWorkspaceManage:
		return 1 << 6
	case protocol.PermAutomationManage:
		return 1 << 7
	case protocol.PermHubExecute:
		return 1 << 8
	default:
		return 0
	}
}

func toolGroupBit(g string) uint64 {
	switch g {
	case protocol.KajiToolGroupOrchestration:
		return 1 << 0
	case protocol.KajiToolGroupWorkspace:
		return 1 << 1
	case protocol.KajiToolGroupSchedules:
		return 1 << 2
	case protocol.KajiToolGroupPullRequests:
		return 1 << 3
	case protocol.KajiToolGroupBrowser:
		return 1 << 4
	case protocol.KajiToolGroupComputer:
		return 1 << 5
	case protocol.KajiToolGroupVisuals:
		return 1 << 6
	default:
		return 0
	}
}

// Server exposes Kaji's session-to-session orchestration, workspace, terminal, schedule and browser tools over MCP Streamable HTTP. Each MCP session gets its own tool catalog bound to the calling session or outside client principal (if any), so tool policies and identity are fixed at session start; a principal's grants are also re-checked on every call.
type Server struct {
	st       *store.Store
	sessions *session.Manager
	git      *git.Service
	deps     ExtendedDeps
	handler  http.Handler
	remote   *remoteHostsRef
	swarms   *swarmScheduler
	// done is closed when the daemon stops.
	done     chan struct{}
	stopOnce sync.Once
	// pointerMu orders the changes to the pointers of workers on other hosts.
	pointerMu sync.Mutex

	sessionMu      sync.RWMutex
	sessionCache   map[sessionCacheKey]*sdkmcp.Server
	toolNamesCache map[sessionCacheKey][]string

	// mcpSessions are the IDs of the MCP sessions that sessions of this daemon opened with it, and resumeMu orders the return of those from before (see resumeMCPSession).
	mcpSessions    sync.Map
	resumeMu       sync.Mutex
	sessionOwnerMu sync.Mutex
	sessionOwners  map[string]string
	resumedByOwner map[string]int
}

type callerKey struct{}

// WithCaller attaches an authenticated calling session ID to a request context.
func WithCaller(ctx context.Context, sessionID string) context.Context {
	return context.WithValue(ctx, callerKey{}, sessionID)
}

// CallerFrom returns the authenticated calling session ID, or "" for an external MCP client.
func CallerFrom(ctx context.Context) string {
	id, _ := ctx.Value(callerKey{}).(string)
	return id
}

// NewServer builds the session MCP endpoint.
func NewServer(st *store.Store, am *session.Manager, gitSvc *git.Service, ext ...ExtendedDeps) *Server {
	s := &Server{st: st, sessions: am, git: gitSvc, remote: &remoteHostsRef{}, swarms: newSwarmScheduler(), done: make(chan struct{})}
	if len(ext) > 0 {
		s.deps = ext[0]
	}
	s.handler = sdkmcp.NewStreamableHTTPHandler(func(r *http.Request) *sdkmcp.Server {
		if p := PrincipalFrom(r.Context()); p != nil {
			return s.PrincipalSessionServer(*p)
		}
		caller := CallerFrom(r.Context())
		if caller == "" {
			return s.SessionServer("")
		}
		return s.callerServer(caller, resumedMCPSession(r.Context()))
	}, nil)
	return s
}

// ResumeSwarms goes on with the swarms of the previous daemon. It runs once the host links are there.
func (s *Server) ResumeSwarms() {
	s.sessions.SetSwarmListener(func(swarmID, childID string) {
		s.followPointer(childID)
		s.swarms.ended(childID)
		s.swarms.wake(s, swarmID)
	})
	for _, w := range s.sessions.SwarmWorkers() {
		if w.Remote != nil {
			s.followPointer(w.ChildSessionID)
		}
	}
	for _, sw := range s.sessions.Swarms() {
		s.swarms.wake(s, sw.ID)
	}
}

// Close stops starting swarm workers.
func (s *Server) Close() { s.stopOnce.Do(func() { close(s.done) }) }

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	owner := sessionOwnerKey(r.Context())
	if id := r.Header.Get(mcpSessionHeader); id != "" {
		if knownOwner, ok := s.sessionOwner(id); ok {
			if knownOwner != owner {
				http.Error(w, "session not found", http.StatusNotFound)
				return
			}
			s.handler.ServeHTTP(w, r)
			if r.Method == http.MethodDelete {
				s.deleteSessionOwner(id)
			}
			return
		}
		s.resumeMCPSession(r, owner)
		s.handler.ServeHTTP(w, r)
		return
	}
	cw := &sessionCaptureWriter{ResponseWriter: w, onSession: func(id string) { s.recordSessionOwner(id, owner) }}
	s.handler.ServeHTTP(cw, r)
	cw.capture()
}

func sessionOwnerKey(ctx context.Context) string {
	if p := PrincipalFrom(ctx); p != nil {
		return "principal:" + p.ID
	}
	if caller := CallerFrom(ctx); caller != "" {
		return "caller:" + caller
	}
	return "owner"
}

func (s *Server) sessionOwner(id string) (string, bool) {
	s.sessionOwnerMu.Lock()
	defer s.sessionOwnerMu.Unlock()
	owner, ok := s.sessionOwners[id]
	return owner, ok
}

func (s *Server) recordSessionOwner(id, owner string) {
	if id == "" {
		return
	}
	s.sessionOwnerMu.Lock()
	if s.sessionOwners == nil {
		s.sessionOwners = make(map[string]string)
	}
	s.sessionOwners[id] = owner
	s.sessionOwnerMu.Unlock()
}

func (s *Server) deleteSessionOwner(id string) {
	s.mcpSessions.Delete(id)
	s.sessionOwnerMu.Lock()
	if owner, ok := s.sessionOwners[id]; ok {
		delete(s.sessionOwners, id)
		if s.resumedByOwner[owner] > 0 {
			s.resumedByOwner[owner]--
			if s.resumedByOwner[owner] == 0 {
				delete(s.resumedByOwner, owner)
			}
		}
	}
	s.sessionOwnerMu.Unlock()
}

type sessionCaptureWriter struct {
	http.ResponseWriter
	onSession func(string)
	captured  bool
}

func (w *sessionCaptureWriter) capture() {
	if w.captured {
		return
	}
	if id := w.Header().Get(mcpSessionHeader); id != "" {
		w.captured = true
		w.onSession(id)
	}
}

func (w *sessionCaptureWriter) WriteHeader(code int) {
	w.capture()
	w.ResponseWriter.WriteHeader(code)
}

func (w *sessionCaptureWriter) Write(p []byte) (int, error) {
	w.capture()
	return w.ResponseWriter.Write(p)
}

func (w *sessionCaptureWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (w *sessionCaptureWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (s *Server) config() protocol.DaemonConfig {
	if s.deps.Config == nil {
		return protocol.DaemonConfig{}
	}
	return s.deps.Config()
}

// sharedSchemaCache caches reflected & resolved JSON schemas across every per-session sdkmcp.Server.
var sharedSchemaCache = sdkmcp.NewSchemaCache()

// catalog registers tools for one MCP session after applying the tool group and provider policies.
type catalog struct {
	owner                   *Server
	srv                     *sdkmcp.Server
	caller                  string
	cfg                     protocol.DaemonConfig
	policy                  *protocol.KajiToolsPolicy
	disabledGroupMask       uint64
	hasUnknownDisabledGroup bool
	policyDisabled          bool
	policyDeferred          bool
	disabledTools           map[string]struct{}
	names                   []string
	hasDeferred             bool
	// deferred holds the tools a deferred-mode policy withholds until tool_search loads their group (see tool_search.go).
	deferred       []deferredTool
	deferredByName map[string]int
	deferredByGrp  map[string][]int
	totalGroups    int
	loadedCount    int
	mu             sync.Mutex
	loaded         map[string]bool
	// principal is the outside client's access principal; nil for in-daemon sessions and the owner.
	principal        *protocol.AccessPrincipal
	principalPerms   map[protocol.DaemonPermission]struct{}
	resolvePrincipal func(id string) (protocol.AccessPrincipal, bool)
	readDir          func(ctx context.Context, dir string) error
}

func (c *catalog) allows(group, name string) bool {
	if c.policyDisabled {
		return false
	}
	if c.principal != nil {
		need, ok := toolPermissions[name]
		if !ok {
			return false
		}
		if _, has := c.principalPerms[need]; !has {
			return false
		}
	}
	if bit := toolGroupBit(group); bit != 0 {
		if c.disabledGroupMask&bit != 0 {
			return false
		}
	} else if c.hasUnknownDisabledGroup && !c.cfg.KajiToolGroupEnabled(group) {
		return false
	}
	if c.disabledTools != nil {
		if _, disabled := c.disabledTools[name]; disabled {
			return false
		}
	}
	return true
}

func addTool[In any](c *catalog, group string, t *sdkmcp.Tool, h sdkmcp.ToolHandlerFor[In, any]) {
	if !c.allows(group, t.Name) {
		return
	}
	if c.srv == nil {
		if c.defers(group) {
			c.hasDeferred = true
			return
		}
		c.names = append(c.names, t.Name)
		return
	}
	if c.principal != nil {
		name, inner := t.Name, h
		need, permKnown := toolPermissions[name]
		spec := lookupCwdFieldSpec(reflect.TypeFor[In]())
		needsCwd := need == protocol.PermWorkspaceRead && (spec.found || spec.useJSON)
		h = func(ctx context.Context, req *sdkmcp.CallToolRequest, in In) (*sdkmcp.CallToolResult, any, error) {
			if err := authorizeAndCheckReadDirTyped(c, ctx, name, need, permKnown, needsCwd, &in, spec); err != nil {
				return nil, nil, err
			}
			return inner(context.WithValue(ctx, limitedCallerKey{}, true), req, in)
		}
	}
	if c.caller != "" {
		inner := h
		checkReadOnly := !readOnlyMayCall(t.Name)
		checkLookAround := !lookAroundMayCall(t.Name)
		name := t.Name
		h = func(ctx context.Context, req *sdkmcp.CallToolRequest, in In) (*sdkmcp.CallToolResult, any, error) {
			if checkReadOnly || checkLookAround {
				if err := c.checkCallerScope(checkReadOnly, checkLookAround); err != nil {
					return nil, nil, err
				}
			}
			if err := c.keepInGroup(name, in); err != nil {
				return nil, nil, err
			}
			return inner(ctx, req, in)
		}
	}
	if c.defers(group) {
		c.hasDeferred = true
		c.deferred = append(c.deferred, deferTool(group, t, h))
		return
	}
	addToolFast(c.srv, t, h)
	c.names = append(c.names, t.Name)
}

func (s *Server) staticSessionCacheKey(cfg protocol.DaemonConfig, principal *protocol.AccessPrincipal) sessionCacheKey {
	k := sessionCacheKey{
		hasBrowser:     s.deps.Browser != nil,
		hasComputer:    s.deps.Computer != nil,
		hasOps:         s.deps.Ops != nil,
		hasCloudflare:  s.deps.Cloudflare != nil,
		hasLocks:       s.deps.Locks != nil,
		makesPictures:  s.deps.Pictures != nil && cfg.Pictures.Ready(),
		profiles:       s.deps.Profiles,
		workflows:      s.deps.Workflows,
		changeRequests: s.deps.ChangeRequests,
		canvases:       s.deps.Canvases,
		boards:         s.deps.Boards,
		bots:           s.deps.Bots,
		prompts:        s.deps.Prompts,
		reviews:        s.deps.Reviews,
	}
	if len(cfg.DisabledKajiToolGroups) > 0 {
		var mask uint64
		allKnown := true
		for _, g := range cfg.DisabledKajiToolGroups {
			if bit := toolGroupBit(g); bit != 0 {
				mask |= bit
			} else {
				allKnown = false
			}
		}
		k.disabledMask = mask
		if !allKnown {
			k.disabledGroups = strings.Join(cfg.DisabledKajiToolGroups, "\x00")
		}
	}
	if principal != nil {
		k.hasPrincipal = true
		k.principalID = principal.ID
		k.principalMode = principal.MaxSessionMode
		if len(principal.Permissions) > 0 {
			var mask uint64
			allKnown := true
			for _, p := range principal.Permissions {
				if bit := permBit(p); bit != 0 {
					mask |= bit
				} else {
					allKnown = false
				}
			}
			k.permMask = mask
			if !allKnown {
				var b strings.Builder
				for i, p := range principal.Permissions {
					if i > 0 {
						b.WriteByte('\x00')
					}
					b.WriteString(string(p))
				}
				k.principalPerms = b.String()
			}
		}
	}
	return k
}

func (s *Server) cachedOrBuildToolNames(principal *protocol.AccessPrincipal) []string {
	cfg := s.config()
	key := s.staticSessionCacheKey(cfg, principal)
	s.sessionMu.RLock()
	if names, ok := s.toolNamesCache[key]; ok {
		s.sessionMu.RUnlock()
		return slices.Clone(names)
	}
	s.sessionMu.RUnlock()

	_, names := s.buildSessionWithConfig("", principal, cfg, true)
	s.sessionMu.Lock()
	if s.toolNamesCache == nil || len(s.toolNamesCache) >= maxCachedSessionServers {
		s.toolNamesCache = make(map[sessionCacheKey][]string, 8)
	}
	s.toolNamesCache[key] = names
	s.sessionMu.Unlock()
	return slices.Clone(names)
}

func (s *Server) cachedOrBuildSession(principal *protocol.AccessPrincipal) *sdkmcp.Server {
	cfg := s.config()
	key := s.staticSessionCacheKey(cfg, principal)
	s.sessionMu.RLock()
	if srv, ok := s.sessionCache[key]; ok {
		s.sessionMu.RUnlock()
		return srv
	}
	s.sessionMu.RUnlock()

	srv, _ := s.buildSessionWithConfig("", principal, cfg, false)
	s.sessionMu.Lock()
	if s.sessionCache == nil || len(s.sessionCache) >= maxCachedSessionServers {
		s.sessionCache = make(map[sessionCacheKey]*sdkmcp.Server, 8)
	}
	s.sessionCache[key] = srv
	s.sessionMu.Unlock()
	return srv
}

// SessionServer builds the MCP server for one session of callerID ("" for an external client with owner authority).
func (s *Server) SessionServer(callerID string) *sdkmcp.Server {
	if callerID == "" {
		return s.cachedOrBuildSession(nil)
	}
	return s.callerServer(callerID, "")
}

// PrincipalSessionServer builds the MCP server for an outside client that authenticated as p: it lists only the tools p's permissions allow.
func (s *Server) PrincipalSessionServer(p protocol.AccessPrincipal) *sdkmcp.Server {
	return s.cachedOrBuildSession(&p)
}

func (s *Server) callerToolNamesCacheKey(cfg protocol.DaemonConfig, callerID string) sessionCacheKey {
	k := s.staticSessionCacheKey(cfg, nil)
	k.hasCaller = true
	if snap, ok := s.sessions.Get(callerID); ok {
		k.hasCallerSnap = true
		k.isReview = protocol.IsReviewSession(snap)
		k.isAdvisor = session.IsAdvisor(snap)
		k.hasParent = snap.ParentSessionID != ""
		if snap.Labels != nil {
			k.inSwarm = snap.Labels[session.LabelSwarm] != ""
			k.swarmRelay = snap.Labels[session.LabelSwarmRelay] != ""
			if lead := snap.Labels[protocol.LabelCanvas]; lead != "" {
				if lead == callerID {
					k.canvasMode = 1
				} else {
					k.canvasMode = 2
				}
			}
			k.hasBotID = snap.Labels["kaji.bot_id"] != ""
			k.botRole = snap.Labels["kaji.bot_role"]
		}
		k.policyDeferred = cfg.KajiToolsDeferredFor(snap.Provider)
		if policy := cfg.KajiToolsPolicyFor(snap.Provider); policy != nil {
			k.policyDisabled = !policy.ToolsEnabled()
			if len(policy.DisabledTools) > 0 {
				k.policyDisTools = strings.Join(policy.DisabledTools, "\x00")
			}
		}
	}
	return k
}

// ToolNames lists the tools a session of callerID lists at start; deferred groups are left out.
func (s *Server) ToolNames(callerID string) []string {
	if callerID == "" {
		return s.cachedOrBuildToolNames(nil)
	}
	cfg := s.config()
	key := s.callerToolNamesCacheKey(cfg, callerID)
	s.sessionMu.RLock()
	if names, ok := s.toolNamesCache[key]; ok {
		s.sessionMu.RUnlock()
		return slices.Clone(names)
	}
	s.sessionMu.RUnlock()

	_, names := s.buildSessionWithConfig(callerID, nil, cfg, true)
	s.sessionMu.Lock()
	if s.toolNamesCache == nil || len(s.toolNamesCache) >= maxCachedSessionServers {
		s.toolNamesCache = make(map[sessionCacheKey][]string, 8)
	}
	s.toolNamesCache[key] = names
	s.sessionMu.Unlock()
	return slices.Clone(names)
}

// PrincipalToolNames lists the tools an outside client authenticated as p receives.
func (s *Server) PrincipalToolNames(p protocol.AccessPrincipal) []string {
	return s.cachedOrBuildToolNames(&p)
}

// callerServer builds the MCP server of a session of this daemon. resumed is the ID of the MCP session that it goes on with after a restart, empty for a new one.
func (s *Server) callerServer(callerID, resumed string) *sdkmcp.Server {
	c := s.buildCatalog(callerID, nil, s.config(), false, func() string {
		id := cmp.Or(resumed, rand.Text())
		s.mcpSessions.Store(id, struct{}{})
		return id
	})
	if resumed != "" && c.hasDeferred {
		// Which groups the session had loaded is not known any more, and it may call any of them.
		c.loadGroups(slices.Collect(maps.Keys(c.deferredByGrp)))
	}
	return c.srv
}

func (s *Server) buildSessionWithConfig(callerID string, principal *protocol.AccessPrincipal, cfg protocol.DaemonConfig, namesOnly bool) (*sdkmcp.Server, []string) {
	c := s.buildCatalog(callerID, principal, cfg, namesOnly, nil)
	return c.srv, c.names
}

func (s *Server) buildCatalog(callerID string, principal *protocol.AccessPrincipal, cfg protocol.DaemonConfig, namesOnly bool, sessionID func() string) *catalog {
	var principalCopy *protocol.AccessPrincipal
	if principal != nil {
		cp := *principal
		cp.Permissions = append([]protocol.DaemonPermission(nil), principal.Permissions...)
		principalCopy = &cp
	}
	c := &catalog{
		owner:            s,
		caller:           callerID,
		cfg:              cfg,
		names:            make([]string, 0, 32),
		principal:        principalCopy,
		resolvePrincipal: s.deps.Principal,
		readDir:          s.deps.ReadDir,
	}
	for _, g := range cfg.DisabledKajiToolGroups {
		if bit := toolGroupBit(g); bit != 0 {
			c.disabledGroupMask |= bit
		} else {
			c.hasUnknownDisabledGroup = true
		}
	}
	if callerID != "" {
		if snap, ok := s.sessions.Get(callerID); ok {
			c.policy = c.cfg.KajiToolsPolicyFor(snap.Provider)
			c.policyDeferred = c.cfg.KajiToolsDeferredFor(snap.Provider)
			if c.policy != nil {
				c.policyDisabled = !c.policy.ToolsEnabled()
				if len(c.policy.DisabledTools) > 0 {
					c.disabledTools = make(map[string]struct{}, len(c.policy.DisabledTools))
					for _, dt := range c.policy.DisabledTools {
						c.disabledTools[dt] = struct{}{}
					}
				}
			}
		}
	}
	if !namesOnly {
		c.srv = sdkmcp.NewServer(&sdkmcp.Implementation{
			Name:    "kaji-orchestration",
			Version: "0.2.0",
		}, &sdkmcp.ServerOptions{
			SchemaCache:  sharedSchemaCache,
			Instructions: sessionInstructions(c),
			GetSessionID: sessionID,
		})
		c.loaded = make(map[string]bool)
	}
	if principal != nil {
		c.principalPerms = make(map[protocol.DaemonPermission]struct{}, len(principal.Permissions))
		for _, perm := range principal.Permissions {
			c.principalPerms[perm] = struct{}{}
		}
	}
	if c.policyDeferred && !namesOnly {
		c.deferred = make([]deferredTool, 0, 96)
	}
	s.registerSessionTools(c)
	s.registerProgressTools(c)
	s.registerSessionReadTools(c)
	s.registerGoalTools(c)
	s.registerLimitTools(c)
	s.registerCompactionTools(c)
	s.registerPromptTools(c)
	s.registerReviewTools(c)
	s.registerLeadTools(c)
	s.registerSwarmTool(c)
	s.registerCanvasTools(c)
	s.registerAdvisorTools(c)
	s.registerLockTools(c)
	registerRemoteHostTools(c, s.remote)
	registerMoveTools(c, s)
	s.registerRuleTools(c)
	s.registerKnowledgeTools(c)
	s.registerSkillTools(c)
	s.registerWorkspaceTools(c)
	s.registerLabelTools(c)
	s.registerTitleTools(c)
	s.registerTerminalTools(c)
	s.registerProviderTools(c)
	s.registerCloudflareTools(c)
	s.registerScheduleTools(c)
	s.registerBoardTools(c)
	s.registerBotTools(c)
	registerBrowserTools(c, s.sessions, s.deps.Browser)
	s.registerComputerTools(c)
	s.registerVisualTools(c)
	s.registerPictureTools(c)
	if s.deps.ChangeRequests != nil {
		registerChangeRequestTools(c, s.sessions, s.deps.ChangeRequests)
	}
	s.registerForgeTools(c)
	registerToolSearch(c)
	return c
}

func waitTimeout(ms int, def time.Duration) time.Duration {
	if ms > 0 {
		return time.Duration(ms) * time.Millisecond
	}
	return def
}

func jsonTextResult(v any) *sdkmcp.CallToolResult {
	b, _ := json.MarshalIndent(v, "", "  ")
	return &sdkmcp.CallToolResult{
		Content: []sdkmcp.Content{
			&sdkmcp.TextContent{Text: string(b)},
		},
	}
}
