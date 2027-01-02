//go:build !js

// Package sessioncmd has the commands of kaji that are about sessions: run, send, ls, logs, attach, wait, stop, search and the rest of kaji session, and those that follow many sessions, such as kaji control, tasks, swarm and usage.
package sessioncmd

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	jsonv2 "github.com/go-json-experiment/json"
	"github.com/go-json-experiment/json/jsontext"
	jsonv1 "github.com/go-json-experiment/json/v1"
	"github.com/google/uuid"
	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/apps/cli/internal/structured"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// --- run ---

type RunResult struct {
	SessionID string `json:"sessionId"`
	// TaskID is the task that stands for a run without a session yet, whose status is queued.
	TaskID   string `json:"taskId,omitempty"`
	Status   string `json:"status"`
	Provider string `json:"provider"`
	Cwd      string `json:"cwd"`
	Title    string `json:"title"`
	// Host is the connected host the run went to, for --on of later commands; empty for the daemon itself.
	Host string `json:"host,omitempty"`
	// Error says why the run did not finish.
	Error string `json:"error,omitempty"`
}

func toRunResult(a protocol.SessionSnapshot, status string) RunResult {
	if status == "" {
		status = "created"
		if a.Status == protocol.SessionStatusRunning {
			status = "running"
		}
	}
	return RunResult{SessionID: a.ID, Status: status, Provider: a.Provider, Cwd: a.Cwd, Title: a.Title, Host: cmdutil.FlagOn}
}

func printRunResult(r RunResult) {
	cmdutil.PrintOutput(r, func() {
		cmdutil.PrintTable([]string{"SESSION ID", "STATUS", "PROVIDER", "CWD", "TITLE"}, [][]string{{r.SessionID, r.Status, r.Provider, r.Cwd, cmdutil.OrDash(r.Title)}})
	})
}

// onAuto is the --on of a run whose host the daemon chooses.
const onAuto = "auto"

// createOrLeaveQueued asks for the workspace, and no longer waits for it once the daemon says that the work waits as a task of its own.
func createOrLeaveQueued(ctx context.Context, cl *client.Client, req protocol.CreateWorkspaceRequest, queued <-chan string) (protocol.CreateWorkspaceResponse, string, error) {
	type answer struct {
		resp protocol.CreateWorkspaceResponse
		err  error
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	got := make(chan answer, 1)
	go func() {
		resp, err := cl.CreateWorkspace(ctx, req)
		got <- answer{resp, err}
	}()
	select {
	case a := <-got:
		return a.resp, "", a.err
	case task := <-queued:
		return protocol.CreateWorkspaceResponse{}, task, nil
	}
}

type runOptions struct {
	provider, model, mode, thinking, title, cwd string
	profile                                     string
	noWait, legacyWait, noRules                 bool
	workspace, newWorkspace, legacyWorktree     string
	worktreeMode, worktreeSlug, newBranch       string
	base, branch                                string
	prNumber                                    int
	env, labels, options                        []string
	attach                                      cmdutil.AttachFlags
	promptFile                                  string
	waitTimeout, outputSchema                   string
	idempotencyKey                              string
	task, fixes                                 string
	placement                                   placementFlags
}

func NewRunCmd() *cobra.Command {
	var o runOptions
	cmd := &cobra.Command{
		Use:   "run [prompt]",
		Short: "Create a session with a task and wait for it to finish",
		Long:  "Create a session with a task and wait for it to finish. The exit code is not zero when the turn failed, was stopped or did not finish within --wait-timeout. A session that asks for permission or an answer ends the wait with exit code 0 and the status permission or question. With --on auto the daemon starts the session in a new worktree on the least loaded host that has room for it, see kaji cluster load. A host without the project clones it first. With --no-wait, work that has to wait for a host is printed with the status queued and the ID of its task, for kaji tasks show, and starts by itself; only --image, --file and --env keep the command waiting until a host is chosen. --node-selector and --toleration narrow down or widen the hosts it chooses from by their labels and taints. The prompt may be left out when --image or --file gives the session something to look at." + stdinPromptHelp,
		RunE: func(cmd *cobra.Command, args []string) error {
			files, err := o.attach.Read()
			if err != nil {
				return err
			}
			said := o.promptFile != "" || strings.TrimSpace(strings.Join(args, " ")) != ""
			if !said && (len(args) > 0 || len(files) == 0 && o.task == "") {
				return errors.New("a prompt is required")
			}
			prompt := ""
			if said || o.task == "" {
				if prompt, err = readPromptInput(cmd.InOrStdin(), args, "", o.promptFile, len(files) > 0); err != nil {
					return err
				}
				prompt = strings.TrimSpace(prompt)
			}
			// The hidden legacy --wait flag still works: --wait=false behaves like --no-wait.
			wait := !o.noWait && o.legacyWait
			var schema *structured.Schema
			if o.outputSchema != "" {
				s, err := structured.LoadSchema(o.outputSchema)
				if err != nil {
					return err
				}
				if !wait {
					return errors.New("--output-schema cannot be used with --no-wait")
				}
				schema = s
			}
			waitTimeout, err := cmdutil.ParseDurationFlag("--wait-timeout", o.waitTimeout)
			if err != nil {
				return err
			}
			if cmd.Flags().Changed("thinking") && strings.TrimSpace(o.thinking) == "" {
				return errors.New("--thinking cannot be empty")
			}
			if err := cmdutil.CheckPRNumber(cmd.Flags(), o.prNumber); err != nil {
				return err
			}
			isolation := o.newWorkspace
			newBranch := o.newBranch
			if o.legacyWorktree != "" {
				if o.newWorkspace != "" {
					return errors.New("--new-workspace and --worktree cannot be combined")
				}
				isolation = "worktree"
				if newBranch == "" && o.branch == "" && o.prNumber == 0 {
					newBranch = o.legacyWorktree
				}
			}
			// taken is what the run takes over from the task it works on.
			var taken takenTask
			if o.task != "" {
				if taken, err = takeTask(cmd, &o, !said); err != nil {
					return err
				}
				prompt = cmp.Or(prompt, taken.prompt)
			}
			placed := cmdutil.FlagOn == onAuto
			rules, err := o.placement.rules(placed)
			if err != nil {
				return err
			}
			if taken.server != "" {
				rules = protocol.OnlyOn(taken.server)
			}
			tier, err := o.placement.size(placed)
			if err != nil {
				return err
			}
			if placed {
				if o.workspace != "" || o.profile != "" {
					return errors.New("--on auto cannot be combined with --workspace or --profile, which belong to one host")
				}
				if isolation == "" {
					isolation = "worktree"
				}
				// The directory is this daemon's until it has chosen a host.
				cmdutil.FlagOn = ""
			}
			if o.workspace != "" && isolation != "" {
				return errors.New("--workspace cannot be combined with --new-workspace or --worktree")
			}
			cwd := ""
			if o.cwd != "" || o.workspace == "" {
				if cwd, err = cmdutil.WorkingDir(o.cwd); err != nil {
					return err
				}
			}
			wsReq, err := cmdutil.WorkspaceRequest("--new-workspace", "--worktree-mode", cwd, "", isolation, o.worktreeMode, o.worktreeSlug, newBranch, o.base, o.branch, o.prNumber)
			if err != nil {
				return err
			}
			// Without a key of the user's, one is made up, so that a request can be sent again when the daemon is replaced before it answers.
			key := cmp.Or(strings.TrimSpace(o.idempotencyKey), "run-"+uuid.NewString())
			wsReq.IdempotencyKey = key
			wsReq.Subscribe = o.idempotencyKey != "" || placed
			provider, model := cmdutil.SplitProviderModel(o.provider)
			if o.model != "" {
				model = o.model
			}
			mode := cmdutil.StartMode(o.mode, o.profile)
			labels, err := parseKeyValues("--label", o.labels)
			if err != nil {
				return err
			}
			env, err := parseEnvFlags(o.env)
			if err != nil {
				return err
			}

			ctx, stop := cmdutil.SignalContext()
			defer stop()
			// queued gets the task of a run that waits for a host, which goes on without this command.
			queued := make(chan string, 1)
			var sayEnv sync.Once
			cl := &runConn{key: key, more: func(h *client.EventHandlers) {
				h.OnCreationUpdate = func(snap protocol.CreationSnapshot) {
					if o.idempotencyKey != "" && cmdutil.OutputFormat() == cmdutil.FormatTable && !cmdutil.FlagQuiet {
						printCreationProgress(snap)
					}
				}
				h.OnPlacementUpdate = func(up protocol.PlacementUpdate) {
					if !cmdutil.FlagQuiet {
						fmt.Fprintln(cmdutil.Stderr, up.Message)
					}
					if up.TaskID != "" && !up.Starting {
						select {
						case queued <- up.TaskID:
						default:
						}
					}
					if !wait && len(env) > 0 && !up.Starting && !cmdutil.FlagQuiet {
						sayEnv.Do(func() {
							fmt.Fprintln(os.Stderr, "The daemon never writes --env to disk, so the run would be lost if the daemon is replaced now. This command waits until a host is chosen.")
						})
					}
				}
			}}
			if err := cl.dial(ctx); err != nil {
				return err
			}
			defer func() { cl.close() }()
			if o.task != "" {
				id, err := runTaskLabel(ctx, cl.Client, taken.id)
				if err != nil {
					return err
				}
				if labels == nil {
					labels = map[string]string{}
				}
				labels[protocol.LabelTaskID] = id
			}

			wsReq.FixesTask, wsReq.FromSession = strings.TrimSpace(o.fixes), cmdutil.ResolveCallerSessionID(ctx, cl.Client)

			timeout := cmdutil.WorktreeTimeout
			if placed {
				timeout = protocol.PlacedWorktreeTimeout
			}
			rctx, rcancel := context.WithTimeout(ctx, timeout)
			defer rcancel()
			var ws protocol.Workspace
			// started is the session that the daemon started together with the workspace.
			var started *protocol.SessionSnapshot
			// From inside a session (or a workspace terminal), run creates a subagent in the same workspace unless a workspace is named or a new one is requested.
			var target runTarget
			targeted := false
			if o.workspace == "" && isolation == "" {
				if target, targeted, err = resolveRunTarget(rctx, cl.Client); err != nil {
					return err
				}
			}
			cfg := protocol.SessionConfig{
				ProfileID:      o.profile,
				Provider:       provider,
				Model:          model,
				Mode:           mode,
				ThinkingOption: strings.TrimSpace(o.thinking),
				Title:          o.title,
				Labels:         labels,
				Env:            env,
				NoRules:        o.noRules,
			}
			dir, where := cwd, target
			if o.workspace != "" {
				where.workspaceID = o.workspace
			}
			if o.cwd == "" && where != (runTarget{}) {
				if dir, err = where.dir(rctx, cl.Client); err != nil {
					return err
				}
			}
			// The daemon gives a subagent its caller's provider and model, and a profile names its own.
			if target.callerSessionID == "" && o.profile == "" && !cmd.Flags().Changed("provider") {
				agent, err := cmdutil.StartAgent(rctx, cl.Client, where.workspaceID, dir)
				if err != nil {
					return err
				}
				provider = agent.Provider
				cfg.Provider, cfg.Model = agent.Provider, cmp.Or(model, agent.Model)
			}
			// Checked before the workspace is created, so that a refused run leaves none behind.
			if cfg.ProviderOptions, err = checkRunConfig(rctx, cl.Client, cfg, dir, target.callerSessionID, cmd.Flags().Changed("mode"), o.options); err != nil {
				return err
			}
			if workspaceID := o.workspace; workspaceID != "" {
				if ws, err = cmdutil.FindWorkspace(rctx, cl.Client, workspaceID); err != nil {
					return err
				}
				if cwd != "" {
					ws.Cwd = cwd
				}
				fmt.Fprintf(os.Stderr, "Using workspace %s\n", ws.ID)
			} else if targeted {
				// An explicit --cwd wins; otherwise the daemon uses the caller's or the workspace's directory.
				ws.ID = target.workspaceID
				if o.cwd != "" {
					ws.Cwd = cwd
				}
			} else {
				if placed {
					if wsReq.Placement, err = placementRequest(cl.Client, provider, rules, tier); err != nil {
						return err
					}
					if len(files) == 0 {
						// The daemon gets the whole run, so that it is a task from the start and does not depend on this command.
						wsReq.InitialSession, wsReq.InitialPrompt = &cfg, prompt
						if schema != nil {
							wsReq.InitialPrompt = schema.BasePrompt(prompt)
						}
					} else if !cmdutil.FlagQuiet {
						fmt.Fprintln(os.Stderr, "The files are uploaded once a host is chosen, so the run is lost if this command ends before that.")
					}
				}
				var resp protocol.CreateWorkspaceResponse
				task := ""
				if err := cl.resend(rctx, func() (err error) {
					if wait {
						resp, err = cl.CreateWorkspace(rctx, wsReq)
						return err
					}
					resp, task, err = createOrLeaveQueued(rctx, cl.Client, wsReq, queued)
					return err
				}); err != nil {
					return err
				}
				if task != "" {
					cmdutil.PrintOutputIDs(RunResult{TaskID: task, Status: "queued", Provider: provider, Title: o.title}, []string{task}, func() {
						cmdutil.PrintTable([]string{"TASK ID", "STATUS", "PROVIDER", "TITLE"}, [][]string{{task, "queued", provider, cmdutil.OrDash(o.title)}})
						fmt.Fprintf(os.Stderr, "It starts by itself once a host is ready. kaji tasks show %s says where it runs.\n", task)
					})
					return nil
				}
				ws, started = resp.Workspace, resp.Session
				where := ""
				if resp.Host != nil {
					// The rest of the run, and the commands it suggests, go to that host.
					cmdutil.FlagOn, where = resp.Host.ID, " on "+resp.Host.Name
					if err := cl.dial(rctx); err != nil {
						if err = cl.redial(rctx); err != nil {
							return fmt.Errorf("workspace %s was created%s, which cannot be reached now: %w", ws.ID, where, err)
						}
					}
				}
				label := ws.Title
				if ws.Branch != "" && ws.Branch != ws.Title {
					label += " (" + ws.Branch + ")"
				}
				fmt.Fprintf(cmdutil.Stderr, "Created workspace %s - %s%s\n", ws.ID, label, where)
				if resp.PlacedBecause != "" {
					fmt.Fprintln(cmdutil.Stderr, "Placed there because:", resp.PlacedBecause)
				}
				cmdutil.NoteOtherBranch(wsReq, ws)
				cmdutil.WarnUntrusted(ws)
			}

			var attachments []protocol.SessionAttachment
			if len(files) > 0 {
				dir := ws.Cwd
				if dir == "" {
					if dir, err = target.dir(rctx, cl.Client); err != nil {
						return err
					}
				}
				if attachments, err = cmdutil.Upload(rctx, cl.Client, dir, files); err != nil {
					return err
				}
			}
			createSession := func(p string) (protocol.SessionSnapshot, error) {
				if started != nil {
					return *started, nil
				}
				req := protocol.CreateSessionRequest{
					WorkspaceID:     ws.ID,
					Cwd:             ws.Cwd,
					Config:          cfg,
					Prompt:          p,
					Attachments:     attachments,
					CallerSessionID: target.callerSessionID,
					NotifyOnFinish:  target.callerSessionID != "" && !wait,
					IdempotencyKey:  key,
				}
				var ag protocol.SessionSnapshot
				create := func() (err error) {
					ag, err = cl.CreateSession(rctx, req)
					return err
				}
				if p != "" {
					err := cl.resend(rctx, create)
					return ag, err
				}
				// The daemon drops the attachments of a creation without a prompt, so they follow as the session's first message, which the key keeps from being sent twice.
				req.Attachments = nil
				if err := cl.resend(rctx, create); err != nil {
					return ag, err
				}
				sessionID := ag.ID
				err := cl.resend(rctx, func() (err error) {
					ag, err = cl.SendMessage(rctx, protocol.SendSessionMessageRequest{SessionID: sessionID, Attachments: attachments, ClientMessageID: key, SentFor: target.callerSessionID})
					return err
				})
				return ag, err
			}

			if schema != nil {
				var sessionSnap protocol.SessionSnapshot
				caller := func(cctx context.Context, p string) (string, error) {
					var queuedID string
					var err error
					if sessionSnap.ID == "" {
						if sessionSnap, err = createSession(p); err != nil {
							return "", err
						}
						queuedID = queuedMessageID(sessionSnap, "", p)
					} else {
						req := protocol.SendSessionMessageRequest{SessionID: sessionSnap.ID, Text: p, ClientMessageID: uuid.NewString()}
						if err := cl.resend(cctx, func() (err error) {
							sessionSnap, err = cl.SendMessage(cctx, req)
							return err
						}); err != nil {
							return "", err
						}
						queuedID = queuedMessageID(sessionSnap, req.ClientMessageID, p)
					}
					out, err := cl.waitForMessage(cctx, sessionSnap.ID, queuedID, waitTimeout, nil)
					if err != nil {
						if waitBroke(cl.Client, err) {
							err = fmt.Errorf("%w\nThe session has the message. Run the same command with --idempotency-key %s to go on from there instead of starting another run", err, key)
						}
						return "", err
					}
					if out.Status != "completed" {
						return "", fmt.Errorf("no structured output from session %s: %s", sessionSnap.ID, describeWait(out, sessionSnap.ID, waitTimeout).Message)
					}
					msg := strings.TrimSpace(out.LastMessage)
					if msg == "" {
						return "", fmt.Errorf("session %s finished without a structured output message", sessionSnap.ID)
					}
					return msg, nil
				}
				value, err := structured.Generate(ctx, caller, prompt, schema, structured.DefaultMaxRetries)
				if err != nil {
					var rerr *structured.ResponseError
					if errors.As(err, &rerr) {
						details := strings.Join(rerr.ValidationErrors, "\n")
						if details == "" {
							details = rerr.LastResponse
						}
						return fmt.Errorf("%w:\n%s", err, details)
					}
					return err
				}
				return printStructuredValue(value)
			}

			ag, err := createSession(prompt)
			if err != nil {
				return err
			}
			if !wait {
				printRunResult(toRunResult(ag, ""))
				return nil
			}
			stream := cmdutil.OutputFormat() == cmdutil.FormatTable && !cmdutil.FlagQuiet
			var tw *timelineWriter
			if stream {
				tw = newTimelineWriter(os.Stderr, "text", false, true)
				if started != nil {
					// The session may have said something before this command was connected to its host.
					rows, err := fetchAllTimeline(rctx, cl.Client, ag.ID)
					if err != nil {
						fmt.Fprintf(cmdutil.Stderr, "Warning: failed to fetch existing timeline: %v\n", err)
					} else {
						tw.writeHistory(rows)
					}
				}
			}
			out, err := cl.waitForMessage(ctx, ag.ID, queuedMessageID(ag, "", prompt), waitTimeout, tw)
			if tw != nil {
				tw.closeChain()
			}
			if err != nil {
				return waitFailed(cl.Client, err, ag.ID)
			}
			result := toRunResult(out.Session, out.Status)
			failure := describeWait(out, ag.ID, waitTimeout).failure()
			if failure != nil {
				result.Error = failure.Error()
			}
			printRunResult(result)
			return failure
		},
	}
	f := cmd.Flags()
	f.StringVar(&o.profile, "profile", "", "Session profile to start from, by name or ID (see kaji profile ls); other flags override it")
	f.StringVar(&o.provider, "provider", "", "Provider or provider/model (e.g. claude/opus, codex, demo); the default is the agent set for the project, else the host's default agent, and inside a session that session's own")
	f.StringVar(&o.model, "model", "", "Model ID")
	f.StringVar(&o.mode, "mode", "", "Execution mode: plan, auto, full-access, or supervised, which waits for a person's approval; default, or leaving it out, is the provider's own")
	f.StringVar(&o.thinking, "thinking", "", "Thinking option ID for this run")
	f.StringArrayVar(&o.options, "option", nil, "Provider option key=value, on or off for a toggle (repeatable; see kaji provider models --options)")
	f.StringVar(&o.title, "title", "", "Session title")
	f.BoolVar(&o.noRules, "no-rules", false, "Do not give it your rules (see kaji rule), as for a review that is to judge on its own")
	f.StringVar(&o.cwd, "cwd", "", "Working directory (default: current, or that of the workspace or session the run belongs to)")
	f.BoolVar(&o.noWait, "no-wait", false, "Return as soon as the session has started, or with --on auto as soon as the work is queued as a task (not with --image, --file or --env), without waiting for completion")
	f.BoolVar(&o.legacyWait, "wait", true, "Wait for completion (default)")
	_ = f.MarkHidden("wait")
	f.StringVar(&o.workspace, "workspace", "", "Run in an existing workspace")
	f.StringVar(&o.newWorkspace, "new-workspace", "", "Create a separate local or worktree workspace")
	cmdutil.BranchVar(f, &o.legacyWorktree, "worktree", "Create a git worktree on this branch (alias for --new-workspace worktree --new-branch)")
	f.StringVar(&o.worktreeMode, "worktree-mode", "", "Worktree mode: branch-off, checkout-branch or checkout-pr")
	f.StringVar(&o.worktreeSlug, "worktree-slug", "", "Managed worktree directory slug")
	cmdutil.BranchVar(f, &o.newBranch, "new-branch", "New branch name (branch-off), or a name for the checked-out branch (checkout-pr)")
	cmdutil.BranchVar(f, &o.base, "base", "Base ref (branch-off)")
	cmdutil.BranchVar(f, &o.branch, "branch", "Existing branch (checkout-branch)")
	f.IntVar(&o.prNumber, "pr-number", 0, "Pull request number (checkout-pr)")
	o.attach.Bind(f)
	f.StringVar(&o.promptFile, "prompt-file", "", promptFileHelp)
	f.StringArrayVar(&o.env, "env", nil, "Environment variable KEY=VALUE for the session process (repeatable)")
	f.StringArrayVar(&o.labels, "label", nil, "Label key=value (repeatable)")
	f.StringVar(&o.fixes, "fixes", "", "Repair this task, which is In Review or was rejected; such work starts while new work is paused (acceptance.reviewLimit in kaji.yaml)")
	f.StringVar(&o.task, "task", "", "Work on this task of the board (kaji tasks board), which moves with the session from then on")
	o.placement.bind(f)
	f.StringVar(&o.waitTimeout, "wait-timeout", "", "Maximum time to wait (e.g. 30s, 5m, 1h). Default: no limit")
	f.StringVar(&o.outputSchema, "output-schema", "", "Print only JSON matching this schema file path or inline JSON schema")
	f.StringVar(&o.idempotencyKey, "idempotency-key", "", "Make the run safe to retry: rerunning with the same key returns the first result instead of creating again")
	return cmd
}

func printStructuredValue(v any) error {
	if cmdutil.OutputFormat() == cmdutil.FormatYAML {
		b, err := cmdutil.ToYAML(v)
		if err != nil {
			return err
		}
		_, err = os.Stdout.Write(b)
		return err
	}
	b, err := jsonv2.Marshal(v, jsonv1.DefaultOptionsV1(), jsontext.WithIndent("  "))
	if err != nil {
		return err
	}
	_, err = fmt.Println(string(b))
	return err
}

// --- ls ---

type sessionListOptions struct {
	all, global bool
	labels      []string
	thinking    string
	status      string
	cwd         string
}

// filterSessions applies Paseo's `ls` scoping: without -g/-a only sessions in active (non-archived) workspaces, without -a no archived sessions, then label/thinking/status/cwd filters, sorted by state as in sessionStates and newest first.
func filterSessions(list []protocol.SessionSnapshot, activeWorkspaces map[string]bool, o sessionListOptions, labelFilter map[string]string) []protocol.SessionSnapshot {
	var cleanRoot string
	var winRoot bool
	if o.cwd != "" {
		cleanRoot, winRoot = normalizeRootPath(o.cwd)
	}
	// Flatten labelFilter once outside the per-session loop to avoid initializing a map iterator for every session.
	type labelKV struct{ k, v string }
	var singleLabelK, singleLabelV string
	var labelPairsBuf [4]labelKV
	var labelPairs []labelKV
	switch len(labelFilter) {
	case 0:
	case 1:
		for k, v := range labelFilter {
			singleLabelK, singleLabelV = k, v
		}
	default:
		if len(labelFilter) <= len(labelPairsBuf) {
			labelPairs = labelPairsBuf[:0]
		} else {
			labelPairs = make([]labelKV, 0, len(labelFilter))
		}
		for k, v := range labelFilter {
			labelPairs = append(labelPairs, labelKV{k: k, v: v})
		}
	}
	type rankedIdx struct {
		idx       int
		rank      int
		createdAt time.Time
	}
	var matchStack [512]rankedIdx
	var matched []rankedIdx
	if len(list) <= len(matchStack) {
		matched = matchStack[:0]
	} else {
		matched = make([]rankedIdx, 0, len(list))
	}
	checkActive := !o.global && !o.all && activeWorkspaces != nil
	hasLabel1 := len(labelFilter) == 1
	hasLabels := len(labelPairs) > 0
	for i := range list {
		a := &list[i]
		if !o.all && a.Archived {
			continue
		}
		if checkActive && !activeWorkspaces[a.WorkspaceID] {
			continue
		}
		if o.thinking != "" && a.ThinkingOption != o.thinking {
			continue
		}
		if hasLabel1 {
			if a.Labels[singleLabelK] != singleLabelV {
				continue
			}
		} else if hasLabels {
			match := true
			for _, kv := range labelPairs {
				if a.Labels[kv.k] != kv.v {
					match = false
					break
				}
			}
			if !match {
				continue
			}
		}
		if cleanRoot != "" && !isSameOrDescendantClean(cleanRoot, winRoot, a.Cwd) {
			continue
		}
		state := protocol.SessionHookState(*a)
		if o.status != "" && state != o.status {
			continue
		}
		matched = append(matched, rankedIdx{
			idx:       i,
			rank:      sessionStateRank(state),
			createdAt: a.CreatedAt,
		})
	}
	if len(matched) == 0 {
		return nil
	}
	slices.SortStableFunc(matched, func(a, b rankedIdx) int {
		if a.rank != b.rank {
			return cmp.Compare(a.rank, b.rank)
		}
		return b.createdAt.Compare(a.createdAt)
	})
	out := make([]protocol.SessionSnapshot, len(matched))
	for i, m := range matched {
		out[i] = list[m.idx]
	}
	return out
}

func normalizeRootPath(root string) (string, bool) {
	win := filepath.Separator == '/' && protocol.IsWindowsPath(root)
	if win {
		root = strings.ReplaceAll(root, `\`, "/")
	}
	return filepath.Clean(root), win
}

// isCleanSlashPath reports whether p is already canonical under Unix filepath.Clean (non-empty, no "//", no trailing "/" unless "/", and no "." or ".." path segments).
func isCleanSlashPath(p string) bool {
	n := len(p)
	if n == 0 {
		return false
	}
	if n == 1 {
		return p[0] != '.'
	}
	if p[n-1] == '/' {
		return false
	}
	segStart := 0
	for i := 0; i <= n; i++ {
		if i < n && p[i] != '/' {
			continue
		}
		segLen := i - segStart
		if segLen == 0 {
			if i > 0 {
				return false // "//"
			}
		} else if segLen == 1 && p[segStart] == '.' {
			return false
		} else if segLen == 2 && p[segStart] == '.' && p[segStart+1] == '.' {
			return false
		}
		segStart = i + 1
	}
	return true
}

func isSameOrDescendantClean(cleanRoot string, winRoot bool, path string) bool {
	if winRoot {
		if strings.IndexByte(path, '\\') >= 0 {
			path = strings.ReplaceAll(path, `\`, "/")
		}
		path = filepath.Clean(path)
	} else if filepath.Separator != '/' || !isCleanSlashPath(path) {
		path = filepath.Clean(path)
	}
	if cleanRoot == path {
		return true
	}
	// Fast prefix check avoids filepath.Rel allocations for standard absolute/relative paths.
	if strings.HasPrefix(path, cleanRoot) {
		if len(cleanRoot) > 0 && cleanRoot[len(cleanRoot)-1] == filepath.Separator {
			return true
		}
		if len(path) > len(cleanRoot) && path[len(cleanRoot)] == filepath.Separator {
			return true
		}
	}
	// Two clean absolute Unix paths cannot have a non-".." relative path unless path starts with cleanRoot/.
	if !winRoot && filepath.Separator == '/' && len(cleanRoot) > 0 && cleanRoot[0] == '/' && len(path) > 0 && path[0] == '/' {
		return false
	}
	rel, err := filepath.Rel(cleanRoot, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func isSameOrDescendant(root, path string) bool {
	cleanRoot, winRoot := normalizeRootPath(root)
	return isSameOrDescendantClean(cleanRoot, winRoot, path)
}

// listSessions returns the sessions the options ask for, each with its Activity filled in as protocol.SessionActivity reads it, so structured output says it for every session.
func listSessions(ctx context.Context, cl *client.Client, o sessionListOptions, labelFilter map[string]string) ([]protocol.SessionSnapshot, error) {
	list, err := cl.ListSessions(ctx, "", true)
	if err != nil {
		return nil, err
	}
	var active map[string]bool
	if !o.global && !o.all {
		wss, err := cl.ListWorkspaces(ctx, false)
		if err != nil {
			return nil, err
		}
		active = make(map[string]bool, len(wss))
		for _, w := range wss {
			if !w.Archived {
				active[w.ID] = true
			}
		}
	}
	sessions := filterSessions(list, active, o, labelFilter)
	for i := range sessions {
		sessions[i].Activity = protocol.SessionActivity(sessions[i])
	}
	return sessions, nil
}

// listedSession is a session as kaji ls prints it with --json.
type listedSession struct {
	protocol.SessionSnapshot
	State string `json:"state"`
}

func printSessionList(sessions []protocol.SessionSnapshot, all bool) {
	if cmdutil.StructuredOutput() {
		listed := make([]listedSession, len(sessions))
		for i := range sessions {
			listed[i] = listedSession{sessions[i], sessionState(sessions[i])}
		}
		cmdutil.PrintOutput(listed, func() {})
		return
	}
	if cmdutil.FlagQuiet {
		for i := range sessions {
			cmdutil.PrintText(sessions[i].ID + "\n")
		}
		return
	}
	cmdutil.PrintOutput(nil, func() {
		if len(sessions) == 0 {
			fmt.Println("No sessions found.")
			return
		}
		cols := 9
		if all {
			cols = 10
		}
		cells := make([]string, len(sessions)*cols)
		rows := make([][]string, len(sessions))
		for i := range sessions {
			a := &sessions[i]
			row := cells[i*cols : (i+1)*cols : (i+1)*cols]
			row[0] = a.ID
			row[1] = stateLabel(*a)
			row[2] = cmdutil.OrDash(activityLabel(*a))
			row[3] = a.Provider
			row[4] = cmdutil.OrDash(a.Model)
			row[5] = cmdutil.OrDash(a.Title)
			row[6] = cmdutil.OrDash(cmdutil.FirstNonEmpty(turnElapsed(*a), waitingLabel(a.WaitingOn)))
			row[7] = cmdutil.OrDash(a.Work.Plain())
			if all {
				row[8] = strconv.FormatBool(a.Archived)
				row[9] = cmdutil.OrDash(failureReason(*a))
			} else {
				row[8] = cmdutil.OrDash(failureReason(*a))
			}
			rows[i] = row
		}
		var headers []string
		if all {
			headers = []string{"SESSION ID", "STATUS", "ACTIVITY", "PROVIDER", "MODEL", "TITLE", "TURN", "WORK", "ARCHIVED", "ERROR"}
		} else {
			headers = []string{"SESSION ID", "STATUS", "ACTIVITY", "PROVIDER", "MODEL", "TITLE", "TURN", "WORK", "ERROR"}
		}
		cmdutil.PrintTable(headers, rows)
	})
}

func NewListSessionsCmd(name string) *cobra.Command {
	var o sessionListOptions
	var watch bool
	cmd := &cobra.Command{
		Use:   name,
		Short: "List sessions (excludes archived sessions and sessions in archived workspaces by default)",
		Long:  "List sessions, without archived ones and those in archived workspaces unless --all is given. ACTIVITY is quiet for a turn that has given no sign of life for 10 minutes: it may be stuck. WORK sums up the finished turns of a session: how long they took, their tool calls, the tokens read and written, the cost, and the tokens written per second of that time, tools and waiting included. The numbers are those the agent reported. A plus sign or \"at least\" marks what leaves something out, and what was not reported is unknown.",
		RunE: func(cmd *cobra.Command, args []string) error {
			if cmd.Flags().Changed("thinking") && strings.TrimSpace(o.thinking) == "" {
				return errors.New("--thinking cannot be empty")
			}
			labelFilter, err := parseKeyValues("--label", o.labels)
			if err != nil {
				return err
			}
			if o.status != "" && !slices.Contains(sessionStates, o.status) {
				return fmt.Errorf("--status must be one of %s", strings.Join(sessionStates, ", "))
			}
			if o.cwd != "" {
				if o.cwd, err = cmdutil.WorkingDir(o.cwd); err != nil {
					return err
				}
			}
			load := func(ctx context.Context, cl *client.Client) ([]protocol.SessionSnapshot, error) {
				return listSessions(ctx, cl, o, labelFilter)
			}
			show := func(sessions []protocol.SessionSnapshot) { printSessionList(sessions, o.all) }
			if watch {
				ctx, stop := cmdutil.SignalContext()
				defer stop()
				return watchSessionList(ctx, load, show)
			}
			ctx, cancel := context.WithTimeout(context.Background(), cmdutil.RequestTimeout)
			defer cancel()
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			sessions, err := load(ctx, cl)
			if err != nil {
				return err
			}
			show(sessions)
			return nil
		},
	}
	cmd.Flags().BoolVarP(&watch, "watch", "w", false, "Keep the list up to date until interrupted")
	cmd.Flags().BoolVarP(&o.all, "all", "a", false, "Include archived sessions and sessions in archived workspaces")
	cmd.Flags().BoolVarP(&o.global, "global", "g", false, "Include sessions outside active workspaces")
	cmd.Flags().StringArrayVar(&o.labels, "label", nil, "Filter by label key=value (repeatable)")
	cmd.Flags().StringVar(&o.thinking, "thinking", "", "Filter by thinking option ID")
	cmd.Flags().StringVar(&o.status, "status", "", "Filter by status: "+strings.Join(sessionStates, ", "))
	cmd.Flags().StringVar(&o.cwd, "cwd", "", "Only sessions in this directory or below")
	return cmd
}

// --- send / wait ---

type WaitResult struct {
	SessionID string `json:"sessionId"`
	Status    string `json:"status"`
	Message   string `json:"message"`
}

// failure is the error a command ends with when the wait did not end with the session's answer; a session that asks for something has not failed.
func (r WaitResult) failure() error {
	switch r.Status {
	case "done", "permission", "question":
		return nil
	case "error":
		return fmt.Errorf("the session's turn failed: %s", r.Message)
	}
	return errors.New(r.Message)
}

func describeWait(out waitOutcome, sessionID string, timeout time.Duration) WaitResult {
	r := WaitResult{SessionID: sessionID, Status: out.Status}
	// The commands below have to reach the session where this one did.
	sessionID += cmdutil.OnArg()
	switch out.Status {
	case "completed":
		r.Status = "done"
		r.Message = out.LastMessage
	case "timeout":
		if on := waitingLabel(out.Session.WaitingOn); on != "" {
			r.Message = fmt.Sprintf("Session still waits for %s. Run `kaji wait %s` again to keep waiting.", on, sessionID)
		} else if timeout > 0 {
			r.Message = fmt.Sprintf("Session did not finish within %s. Run `kaji wait %s` again to keep waiting.", timeout, sessionID)
		} else {
			r.Message = fmt.Sprintf("Session wait timed out. Run `kaji wait %s` again to keep waiting.", sessionID)
		}
	case "permission":
		r.Message = "Session is waiting for permission"
		if len(out.Session.PendingPermissions) > 0 {
			p := out.Session.PendingPermissions[0]
			r.Message = fmt.Sprintf("Session is waiting for permission: %s (%s). Use `kaji permit allow %s %s`.", p.ToolName, p.ID, sessionID, p.ID)
		}
	case "question":
		r.Message = fmt.Sprintf("Session asked a question. See `kaji question ls%s`, then use `kaji question answer %s <answer>`.", cmdutil.OnArg(), sessionID)
		if q := out.Session.PendingQuestions; len(q) > 0 && q[0].Kind == planQuestion {
			r.Message = fmt.Sprintf("Session is waiting for approval of its plan. See `kaji question ls%s`, then use `kaji question approve %s`.", cmdutil.OnArg(), sessionID)
		}
	case "error":
		r.Message = cmdutil.OrDash(out.Session.LastError)
	case "canceled":
		r.Message = "The session was stopped before it finished."
		if out.Session.LastError == protocol.TurnCutByExitText {
			r.Message = out.Session.LastError
		}
	case "queued":
		r.Message = fmt.Sprintf("The session has not run the message, which is still in its queue. Run it with `kaji session queue send-now %s %s`.", sessionID, out.QueuedID)
		if out.Session.Status == protocol.SessionStatusError && out.Session.LastError != "" {
			r.Message = fmt.Sprintf("The session's turn before the message failed (%s), and the message is still in its queue. Run it with `kaji session queue send-now %s %s`.", cmdutil.OneLine(out.Session.LastError, 200), sessionID, out.QueuedID)
		}
	case "withdrawn":
		r.Message = "The message was withdrawn from the session's queue, so the session did not run it."
	}
	return r
}

// finishWait prints how a wait ended and returns the error the command ends with. A failure is printed for scripts only, since a person reads it from the error.
func finishWait(r WaitResult) error {
	failure := r.failure()
	if failure != nil && !cmdutil.StructuredOutput() && !cmdutil.FlagQuiet {
		return failure
	}
	cmdutil.PrintOutput(r, func() {
		if r.Status == "done" {
			fmt.Println(r.Message)
			return
		}
		fmt.Printf("[%s] %s\n", r.Status, r.Message)
	})
	return failure
}

// stdinArg as the last argument of a message stands for the standard input.
const stdinArg = "-"

// stdinPromptLimit bounds what is read into a message from the standard input. More belongs in a file, which the session can read in parts.
const stdinPromptLimit = 1 << 20

const (
	stdinPromptHelp = " A - as the last argument adds the standard input to the message."
	promptFileHelp  = "Read the message from a UTF-8 text file, or - for the standard input"
)

// readPromptInput reads the message from the one place that gives it, with what in holds behind it when the arguments end with a -. With attachments there may be none.
func readPromptInput(in io.Reader, args []string, promptFlag, promptFile string, attached bool) (string, error) {
	piped := len(args) > 0 && args[len(args)-1] == stdinArg
	if piped {
		args = args[:len(args)-1]
		if promptFile == stdinArg {
			return "", errors.New("the standard input can be read only once: use either - or --prompt-file -")
		}
	}
	sources := 0
	var text string
	if len(args) > 0 {
		sources++
		text = strings.Join(args, " ")
	}
	if promptFlag != "" {
		sources++
		text = promptFlag
	}
	if promptFile != "" {
		sources++
		var err error
		if promptFile == stdinArg {
			text, err = readStdinPrompt(in)
		} else if b, readErr := os.ReadFile(promptFile); readErr != nil {
			err = fmt.Errorf("read --prompt-file: %w", readErr)
		} else {
			text = string(b)
		}
		if err != nil {
			return "", err
		}
	}
	if sources > 1 || sources == 0 && !piped && !attached {
		return "", errors.New("provide exactly one of a prompt argument, --prompt or --prompt-file, or - for the standard input")
	}
	if sources > 0 && strings.TrimSpace(text) == "" {
		return "", errors.New("the message is empty")
	}
	if piped {
		input, err := readStdinPrompt(in)
		if err != nil {
			return "", err
		}
		if strings.TrimSpace(input) == "" {
			return "", errors.New("the standard input is empty")
		}
		if text == "" {
			return input, nil
		}
		return text + "\n\n" + input, nil
	}
	return text, nil
}

func readStdinPrompt(in io.Reader) (string, error) {
	b, err := io.ReadAll(io.LimitReader(in, stdinPromptLimit+1))
	if err != nil {
		return "", fmt.Errorf("read the standard input: %w", err)
	}
	if len(b) > stdinPromptLimit {
		return "", errors.New("the standard input is larger than 1 MB: save it to a file and pass that with --file")
	}
	if !utf8.Valid(b) {
		return "", errors.New("the standard input is not UTF-8 text")
	}
	return string(b), nil
}

func NewSendCmd() *cobra.Command {
	var promptFlag, promptFile, timeoutFlag, messageID, behavior string
	var attach cmdutil.AttachFlags
	var noWait, notify bool
	cmd := &cobra.Command{
		Use:   "send <session-id> [message]",
		Short: "Send a follow-up prompt to a session and wait for it to finish",
		Long:  "Send a follow-up prompt to a session, wait for it to finish and print the answer. The exit code is not zero when the turn failed, was stopped or did not finish within --timeout, and when the message was withdrawn from the session's queue. The message may be left out when --image or --file gives the session something to look at." + stdinPromptHelp,
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			files, err := attach.Read()
			if err != nil {
				return err
			}
			text, err := readPromptInput(cmd.InOrStdin(), args[1:], promptFlag, promptFile, len(files) > 0)
			if err != nil {
				return err
			}
			timeout, err := cmdutil.ParseDurationFlag("--timeout", timeoutFlag)
			if err != nil {
				return err
			}
			if notify && cmdutil.FlagOn != "" {
				return errors.New("--notify cannot be used with --on: the connected host does not know the session running this command")
			}
			ctx, stop := cmdutil.SignalContext()
			defer stop()
			dctx, dcancel := context.WithTimeout(ctx, cmdutil.RequestTimeout+cmdutil.UploadTimeout(files))
			conn := &runConn{}
			if err := conn.dial(dctx); err != nil {
				dcancel()
				return err
			}
			defer func() { conn.close() }()
			cl := conn.Client
			ag, err := cmdutil.ResolveSession(dctx, cl, args[0])
			if err != nil {
				dcancel()
				return err
			}
			attachments, err := cmdutil.Upload(dctx, cl, ag.Cwd, files)
			if err != nil {
				dcancel()
				return err
			}
			caller := cmdutil.ResolveCallerSessionID(dctx, cl)
			if noWait && !cmd.Flags().Changed("notify") {
				notify = ag.ParentSessionID == caller
			}
			sent, queuedID, err := sendMessage(dctx, cl, protocol.SendSessionMessageRequest{
				SessionID:          ag.ID,
				Text:               text,
				Attachments:        attachments,
				ClientMessageID:    messageID,
				SourceSessionID:    caller,
				ActiveTurnBehavior: behavior,
				NotifyOnFinish:     notify && caller != "",
			})
			dcancel()
			if err != nil {
				return err
			}
			if noWait {
				status := "sent"
				if queuedID != "" {
					status = "queued"
				}
				r := WaitResult{SessionID: sent.ID, Status: status}
				cmdutil.PrintOutput(r, func() { fmt.Printf("Sent to %s (%s)\n", sent.ID, status) })
				return nil
			}
			out, err := conn.waitForMessage(ctx, ag.ID, queuedID, timeout, nil)
			if err != nil {
				return waitFailed(conn.Client, err, ag.ID)
			}
			return finishWait(describeWait(out, ag.ID, timeout))
		},
	}
	cmd.Flags().StringVar(&promptFlag, "prompt", "", "Message text")
	cmd.Flags().StringVar(&promptFile, "prompt-file", "", promptFileHelp)
	attach.Bind(cmd.Flags())
	cmd.Flags().BoolVar(&noWait, "no-wait", false, "Return immediately without waiting for completion")
	cmd.Flags().StringVar(&timeoutFlag, "timeout", "10m", "Maximum time to wait (e.g. 30s, 5m)")
	cmd.Flags().StringVar(&messageID, "message-id", "", "Client message ID; resending with the same ID delivers the message only once")
	cmd.Flags().StringVar(&behavior, "behavior", "", "For a running session: queue (default) waits for the turn to end, steer joins it, interrupt replaces it")
	cmd.Flags().BoolVar(&notify, "notify", false, "From a session ($KAJI_SESSION_ID set): get a message when the recipient finishes this work (default with --no-wait to a session you started)")
	return cmd
}

// sendMessage sends a message and returns the session with the ID the message has in the session's queue, "" when the session took it at once. Every message gets a client message ID, by which it is told from the others in the queue.
func sendMessage(ctx context.Context, cl *client.Client, req protocol.SendSessionMessageRequest) (protocol.SessionSnapshot, string, error) {
	if strings.TrimSpace(req.ClientMessageID) == "" {
		req.ClientMessageID = uuid.NewString()
	}
	sent, err := cl.SendMessage(ctx, req)
	return sent, queuedMessageID(sent, req.ClientMessageID, req.Text), cmdutil.SendAgain(err, req.ClientMessageID)
}

// waitFailed is the error of a wait that failed after the session had got its message. When the connection broke, sending the message again would have the session do the work twice.
func waitFailed(cl *client.Client, err error, sessionID string) error {
	if !waitBroke(cl, err) {
		return err
	}
	return fmt.Errorf("%w\nThe session has the message. Wait for it with kaji wait%s %s instead of sending it again", err, cmdutil.OnArg(), sessionID)
}

// waitBroke reports whether a wait failed because the connection to the daemon ended.
func waitBroke(cl *client.Client, err error) bool {
	return !errors.Is(err, context.Canceled) && (!cl.Connected() || errors.Is(err, client.ErrConnectionLost))
}

// queuedMessageID finds a message in the session's queue by its client message ID, or by its text where that ID is not known: the caller has none for the first prompt of a new session, to which the daemon gives one of its own when the run has an idempotency key, and an older daemon drops that of a steered or interrupting message.
func queuedMessageID(a protocol.SessionSnapshot, clientMessageID, text string) string {
	clientMessageID = protocol.NormalizeClientMessageID(clientMessageID)
	for _, q := range slices.Backward(a.QueuedMessages) {
		if clientMessageID != "" && q.ClientMessageID == clientMessageID || (clientMessageID == "" || q.ClientMessageID == "") && strings.TrimSpace(q.Text) == strings.TrimSpace(text) {
			return q.ID
		}
	}
	return ""
}

// waitForSentMessage waits for the turn that answers a just-sent message. When the session could not take it at once the daemon queued the message (queuedID), so the first finish belongs to the earlier turn; it keeps waiting until the queued message has been dispatched and its own turn has ended, or until the daemon says that the message was withdrawn. The timeout covers the whole wait (0 means no limit), and onEvent, when set, receives the session's stream events meanwhile.
func waitForSentMessage(ctx context.Context, cl *client.Client, w *sessionWatch, sessionID, queuedID string, timeout time.Duration, onEvent func(protocol.SessionStreamEvent)) (waitOutcome, error) {
	var deadline time.Time
	if timeout > 0 {
		deadline = time.Now().Add(timeout)
	}
	dispatched := queuedID == ""
	for {
		remaining := timeout
		if !deadline.IsZero() {
			remaining = time.Until(deadline)
			if remaining <= 0 {
				snap, err := cl.GetSession(ctx, sessionID)
				if err != nil {
					return waitOutcome{}, err
				}
				return waitOutcome{Status: "timeout", Session: snap}, nil
			}
		}
		out, err := waitForSession(ctx, cl, w, sessionID, queuedID, remaining, onEvent)
		if err != nil || out.Status != "completed" && out.Status != "canceled" && out.Status != "error" || dispatched {
			return out, err
		}
		snap, err := cl.GetSession(ctx, sessionID)
		if err != nil {
			return waitOutcome{}, err
		}
		if !hasQueuedMessage(snap, queuedID) {
			// The message left the queue: wait once more for its own turn. This returns at once if that turn already ended or the message was withdrawn.
			dispatched = true
			continue
		}
		if snap.Status != protocol.SessionStatusRunning {
			// The earlier turn was stopped or failed without dispatching the queue, or the session may not start turns now, so this message only runs once the session gets work again.
			return waitOutcome{Status: "queued", Session: snap, QueuedID: queuedID}, nil
		}
	}
}

func hasQueuedMessage(a protocol.SessionSnapshot, id string) bool {
	for _, q := range a.QueuedMessages {
		if q.ID == id {
			return true
		}
	}
	return false
}

func NewWaitCmd() *cobra.Command {
	var timeoutFlag string
	cmd := &cobra.Command{
		Use:   "wait <session-id>...",
		Short: "Wait for one or more sessions to finish",
		Long:  "Wait for a session to finish and print its answer. With several sessions, wait for all of them at the same time and print the answers in the order given, as a list with -o json. The exit code is not zero when a turn failed, was stopped or did not finish within --timeout.",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			timeout, err := cmdutil.ParseDurationFlag("--timeout", timeoutFlag)
			if err != nil {
				return err
			}
			ctx, stop := cmdutil.SignalContext()
			defer stop()
			watches := make([]*sessionWatch, len(args))
			conn := &runConn{more: func(h *client.EventHandlers) {
				for i := range watches {
					watches[i] = newSessionWatch()
				}
				*h = watchEach(watches)
			}}
			dctx, dcancel := context.WithTimeout(ctx, cmdutil.RequestTimeout)
			defer dcancel()
			if err := conn.dial(dctx); err != nil {
				return err
			}
			defer func() { conn.close() }()
			sessions, err := resolveSessions(dctx, conn.Client, args)
			if err != nil {
				return err
			}
			var deadline time.Time
			if timeout > 0 {
				deadline = time.Now().Add(timeout)
			}
			var results []WaitResult
			if err := conn.goOn(ctx, deadline, func(again bool) error {
				left := timeout
				if again {
					if !deadline.IsZero() {
						left = max(time.Until(deadline), time.Millisecond)
					}
					for i := range sessions {
						if sessions[i], err = conn.sinceGap(ctx, sessions[i].ID, nil); err != nil {
							return err
						}
					}
				}
				results, err = waitForSessions(ctx, conn.Client, watches, sessions, left, timeout)
				return err
			}); err != nil {
				return err
			}
			if len(args) == 1 {
				return finishWait(results[0])
			}
			return finishWaits(results)
		},
	}
	cmd.Flags().StringVar(&timeoutFlag, "timeout", "", "Maximum wait time (e.g. 30s, 5m, or seconds). Default: no limit")
	return cmd
}

// resolveSessions finds the sessions args name, each once.
func resolveSessions(ctx context.Context, cl *client.Client, args []string) ([]protocol.SessionSnapshot, error) {
	var out []protocol.SessionSnapshot
	for _, arg := range args {
		a, err := cmdutil.ResolveSession(ctx, cl, arg)
		if err != nil {
			return nil, err
		}
		if !slices.ContainsFunc(out, func(have protocol.SessionSnapshot) bool { return have.ID == a.ID }) {
			out = append(out, a)
		}
	}
	return out, nil
}

// waitForSessions waits for all sessions at the same time, each with a watch of its own, and says how each wait ended. The waits end after left, which is what is left of timeout. One whose wait breaks off, as when the connection is lost, ends the others.
func waitForSessions(ctx context.Context, cl *client.Client, watches []*sessionWatch, sessions []protocol.SessionSnapshot, left, timeout time.Duration) ([]WaitResult, error) {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	results := make([]WaitResult, len(sessions))
	var wg sync.WaitGroup
	for i, a := range sessions {
		wg.Go(func() {
			out := waitOutcome{Status: blockedOn(a), Session: a}
			if out.Status == "" {
				var err error
				if out, err = waitForSession(ctx, cl, watches[i], a.ID, "", left, nil); err != nil {
					cancel(err)
					return
				}
			}
			results[i] = describeWait(out, a.ID, timeout)
		})
	}
	wg.Wait()
	return results, context.Cause(ctx)
}

// finishWaits prints how the waits for several sessions ended and returns the error the command ends with.
func finishWaits(results []WaitResult) error {
	failed := 0
	for _, r := range results {
		if r.failure() != nil {
			failed++
		}
	}
	cmdutil.PrintOutput(results, func() {
		for i, r := range results {
			if i > 0 {
				fmt.Println()
			}
			fmt.Printf("%s [%s]\n%s\n", r.SessionID, r.Status, r.Message)
		}
	})
	if failed > 0 {
		return fmt.Errorf("%d of %d sessions did not end with an answer", failed, len(results))
	}
	return nil
}

// --- logs / attach ---

func NewLogsCmd() *cobra.Command {
	var follow bool
	var tailFlag, filter, sinceFlag string
	cmd := &cobra.Command{
		Use:   "logs <session-id>",
		Short: "Print a session's timeline transcript",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			tail := -1
			if tailFlag != "" {
				n, err := strconv.Atoi(tailFlag)
				if err != nil || n < 0 {
					return fmt.Errorf("invalid --tail value: %s", tailFlag)
				}
				tail = n
			}
			var since time.Time
			if sinceFlag != "" {
				t, err := time.Parse(time.RFC3339, sinceFlag)
				if err != nil {
					return fmt.Errorf("invalid --since value %q: use a timestamp such as 2026-01-01T00:00:00Z", sinceFlag)
				}
				since = t
			}
			ctx, stop := cmdutil.SignalContext()
			defer stop()
			conn := &runConn{}
			if follow {
				if err := cmdutil.ValidateStreamFormat("logs --follow"); err != nil {
					return err
				}
			} else {
				conn.more = func(h *client.EventHandlers) { *h = client.EventHandlers{} }
			}
			dctx, dcancel := context.WithTimeout(ctx, cmdutil.RequestTimeout)
			if err := conn.dial(dctx); err != nil {
				dcancel()
				return err
			}
			defer func() { conn.close() }()
			cl := conn.Client
			ag, err := cmdutil.ResolveSession(dctx, cl, args[0])
			if err != nil {
				dcancel()
				return err
			}
			rows, err := fetchAllTimeline(dctx, cl, ag.ID)
			dcancel()
			if err != nil {
				return err
			}
			jsonMode := cmdutil.OutputFormat() == cmdutil.FormatJSON
			if !follow {
				selected := selectRows(rows, since, filter, tail)
				items := make([]protocol.TimelineItem, len(selected))
				for i, r := range selected {
					items[i] = r.Item
				}
				cmdutil.PrintOutput(map[string]any{"sessionId": ag.ID, "items": items}, func() {
					if len(items) == 0 {
						fmt.Println("No activity to display.")
						if normalizeTimelineFilter(filter) == "permissions" {
							fmt.Printf("What people allowed and denied: kaji daemon access-log --session %s\n", ag.ID)
						}
						return
					}
					for _, it := range items {
						if s := formatTimelineItem(it); s != "" {
							fmt.Println(s)
						}
					}
				})
				return nil
			}
			if tail < 0 {
				tail = 10
			}
			tw := newTimelineWriter(cmdutil.Stdout, filter, jsonMode, false)
			tw.writeHistory(selectRows(rows, since, filter, tail))
			// Remember every persisted row so live updates of older rows are not reprinted.
			tw.rememberRows(rows)
			notice := cmdutil.Stdout
			if jsonMode {
				notice = os.Stderr
			}
			fmt.Fprintf(notice, "\n--- Following logs (last %d entries; Ctrl+C to stop) ---\n\n", tail)
			return conn.follow(ctx, ag.ID, tw, func(ev protocol.SessionStreamEvent) {
				if ev.Type == protocol.StreamTimeline && !since.IsZero() && ev.Timestamp.Before(since) {
					return
				}
				tw.handle(ev)
			})
		},
	}
	cmd.Flags().BoolVarP(&follow, "follow", "f", false, "Follow log output (streaming)")
	cmd.Flags().StringVar(&tailFlag, "tail", "", "Show the last n entries")
	cmd.Flags().StringVar(&filter, "filter", "", "Filter by type: tools, text, errors, permissions (what auto mode or a plugin decided), or an item type")
	cmd.Flags().StringVar(&sinceFlag, "since", "", "Show entries since an RFC 3339 timestamp")
	return cmd
}

// follow has onEvent take the session's stream events until Ctrl+C, also from the daemon that comes after the present one. tw writes the rows of the time between the two.
func (c *runConn) follow(ctx context.Context, sessionID string, tw *timelineWriter, onEvent func(protocol.SessionStreamEvent)) error {
	err := c.goOn(ctx, time.Time{}, func(again bool) error {
		if again {
			if _, err := c.sinceGap(ctx, sessionID, tw); err != nil {
				return err
			}
		}
		return followSession(ctx, c.watch, sessionID, onEvent, tw.closeChain)
	})
	if ctx.Err() != nil {
		// Ctrl+C is how it is meant to end, also while the daemon is away.
		return nil
	}
	return err
}

// followSession forwards the session's stream events until Ctrl+C or disconnect.
func followSession(ctx context.Context, watch *sessionWatch, sessionID string, onEvent func(protocol.SessionStreamEvent), onStop func()) error {
	for {
		if err := cmdutil.OutputError(); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			onStop()
			return nil
		case <-watch.notify:
			evs, discErr := watch.drain()
			for _, ev := range evs {
				if ev.stream != nil && ev.stream.SessionID == sessionID {
					onEvent(*ev.stream)
				}
			}
			if discErr != nil {
				onStop()
				return discErr
			}
		}
	}
}

func NewAttachCmd() *cobra.Command {
	var plain bool
	cmd := &cobra.Command{
		Use:   "attach <session-id>",
		Short: "Chat with a session in the terminal: read along, write, approve and stop",
		Long:  "Open a session as a chat in the terminal. Read what it does as it happens, send messages, answer its permissions, questions and plans, and stop it. When the connection is lost, it comes back by itself and shows what you missed. The session goes on when you leave.\n\nWith --plain, with --json, or when the output is not a terminal, the command only prints the session's output as it comes.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := cmdutil.ValidateStreamFormat("attach"); err != nil {
				return err
			}
			ctx, stop := cmdutil.SignalContext()
			defer stop()
			conn := &runConn{}
			dctx, dcancel := context.WithTimeout(ctx, cmdutil.RequestTimeout)
			if err := conn.dial(dctx); err != nil {
				dcancel()
				return err
			}
			defer func() { conn.close() }()
			cl := conn.Client
			ag, err := cmdutil.ResolveSession(dctx, cl, args[0])
			if err != nil {
				dcancel()
				return err
			}
			if !plain && chatInTerminal() {
				rows, err := fetchAllTimeline(dctx, cl, ag.ID)
				dcancel()
				if err != nil {
					return err
				}
				return runChat(ctx, cl, conn.watch, ag, rows)
			}
			// With --json stdout carries one timeline row per line, as in logs --follow.
			jsonMode := cmdutil.OutputFormat() == cmdutil.FormatJSON
			notice := cmdutil.Stdout
			if jsonMode {
				notice = os.Stderr
			}
			fmt.Fprintf(notice, "Fetching history for session %s...\n(Press Ctrl+C to detach)\n\n", ag.ID)
			rows, err := fetchAllTimeline(dctx, cl, ag.ID)
			dcancel()
			tw := newTimelineWriter(cmdutil.Stdout, "", jsonMode, true)
			if err != nil {
				fmt.Fprintf(cmdutil.Stderr, "Warning: failed to fetch existing timeline: %v\n", err)
			} else {
				tw.writeHistory(rows)
			}
			fmt.Fprintf(notice, "\nAttached to session %s.\n", ag.ID)
			err = conn.follow(ctx, ag.ID, tw, tw.handle)
			fmt.Fprintln(notice, "\nDetaching from session...")
			return err
		},
	}
	cmd.Flags().BoolVar(&plain, "plain", false, "Only print the session's output, without the chat")
	return cmd
}

// --- inspect ---

type sessionInspect struct {
	ID                 string                              `json:"id"`
	Title              string                              `json:"title"`
	Provider           string                              `json:"provider"`
	Model              string                              `json:"model"`
	Thinking           string                              `json:"thinking"`
	Mode               string                              `json:"mode"`
	Status             string                              `json:"status"`
	State              string                              `json:"state"`
	Finish             *protocol.SessionFinish             `json:"finish,omitempty"`
	Archived           bool                                `json:"archived"`
	Cwd                string                              `json:"cwd"`
	WorkspaceID        string                              `json:"workspaceId,omitempty"`
	ParentSessionID    string                              `json:"parentSessionId,omitempty"`
	Labels             map[string]string                   `json:"labels,omitempty"`
	LastError          string                              `json:"lastError,omitempty"`
	Recap              string                              `json:"recap,omitempty"`
	RecapAsk           string                              `json:"recapAsk,omitempty"`
	Usage              *protocol.SessionUsage              `json:"usage,omitempty"`
	Capabilities       *protocol.AgentCapabilityFlags      `json:"capabilities,omitempty"`
	AvailableModes     []protocol.SessionMode              `json:"availableModes,omitempty"`
	PendingPermissions []protocol.SessionPermissionRequest `json:"pendingPermissions,omitempty"`
	QueuedMessages     int                                 `json:"queuedMessages"`
	ProfileName        string                              `json:"profileName,omitempty"`
	SideChatOf         string                              `json:"sideChatOf,omitempty"`
	ReadOnly           bool                                `json:"readOnly,omitempty"`
	TurnStartedAt      *time.Time                          `json:"turnStartedAt,omitempty"`
	Activity           protocol.ActivityKind               `json:"activity"`
	QuietSince         *time.Time                          `json:"quietSince,omitempty"`
	WaitingOn          *protocol.SessionWaitingOn          `json:"waitingOn,omitempty"`
	AttentionReason    string                              `json:"attentionReason,omitempty"`
	AutoCompact        *protocol.AutoCompactSetting        `json:"autoCompact,omitempty"`
	CompactionCount    int                                 `json:"compactionCount,omitempty"`
	MoveProposal       *protocol.SessionMoveProposal       `json:"moveProposal,omitempty"`
	RuleProposals      []protocol.RuleProposal             `json:"ruleProposals,omitempty"`
	SkillProposal      *protocol.SkillProposal             `json:"skillProposal,omitempty"`
	ProviderOptions    map[string]any                      `json:"providerOptions,omitempty"`
	Goal               *protocol.SessionGoal               `json:"goal,omitempty"`
	UsageLimit         *protocol.SessionUsageLimit         `json:"usageLimit,omitempty"`
	BackgroundWork     []protocol.BackgroundWorkItem       `json:"backgroundWork,omitempty"`
	Worker             *protocol.AgentWorker               `json:"worker,omitempty"`
	Persistence        *protocol.SessionPersistenceHandle  `json:"persistence,omitempty"`
	CreatedAt          time.Time                           `json:"createdAt"`
	UpdatedAt          time.Time                           `json:"updatedAt"`
}

func providerEntry(ctx context.Context, cl *client.Client, provider string) (protocol.ProviderSnapshotEntry, bool) {
	list, err := cl.ListProviders(ctx)
	if err != nil {
		return protocol.ProviderSnapshotEntry{}, false
	}
	for _, p := range list {
		if p.Provider == provider {
			return p, true
		}
	}
	return protocol.ProviderSnapshotEntry{}, false
}

func formatCost(usd float64) string {
	switch {
	case usd == 0:
		return "$0.00"
	case usd < 0.01:
		return fmt.Sprintf("$%.4f", usd)
	default:
		return fmt.Sprintf("$%.2f", usd)
	}
}

// usageLimitLabel says when a session stopped by its account usage limit goes on; "" when none stopped it.
func usageLimitLabel(l *protocol.SessionUsageLimit) string {
	switch {
	case l == nil:
		return ""
	case l.ResetAt == nil:
		return "reached, no reset time known"
	case l.AutoResume:
		return "reached, continues at " + l.ResetAt.Local().Format(time.RFC3339)
	}
	return "reached, resets at " + l.ResetAt.Local().Format(time.RFC3339)
}

// workerRows describe the process that runs the session's sessions.
func workerRows(w *protocol.AgentWorker, now time.Time) [][]string {
	if w == nil {
		return [][]string{{"Worker", "none; a turn starts one"}}
	}
	since := func(at *time.Time) string {
		if at == nil {
			return ""
		}
		return " for " + max(now.Sub(*at), 0).Round(time.Second).String()
	}
	process := fmt.Sprintf("PID %d", w.PID)
	if w.StartedAt != nil {
		process += ", started " + w.StartedAt.Local().Format(time.DateTime)
	}
	state := w.State
	switch w.State {
	case protocol.WorkerRunning:
		state += since(w.TurnStartedAt)
	case protocol.WorkerIdle:
		state += since(w.IdleSince)
	}
	build := w.Build
	if w.Outdated {
		build += " (the next turn starts a worker of the daemon's build)"
	}
	return [][]string{
		{"Worker", state}, {"Worker turn", cmdutil.OrDash(w.TurnID)}, {"Worker process", process}, {"Worker build", build},
		{"Worker daemon", fmt.Sprintf("%s, PID %d", w.DaemonVersion, w.DaemonPID)},
	}
}

func NewInspectCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "inspect <session-id>",
		Short: "Show detailed information about a session",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := context.WithTimeout(context.Background(), cmdutil.RequestTimeout)
			defer cancel()
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			a, err := cmdutil.ResolveSession(ctx, cl, args[0])
			if err != nil {
				return err
			}
			info := sessionInspect{
				ID: a.ID, Title: a.Title, Provider: a.Provider, Model: cmdutil.OrDash(a.Model),
				Thinking: a.ThinkingOption, Mode: a.Mode, Status: string(a.Status), State: sessionState(a), Finish: a.Finish, Archived: a.Archived,
				Cwd: a.Cwd, WorkspaceID: a.WorkspaceID, ParentSessionID: a.ParentSessionID, Labels: a.Labels,
				LastError: a.LastError, Usage: a.Usage, PendingPermissions: a.PendingPermissions,
				QueuedMessages: len(a.QueuedMessages), Persistence: a.Persistence,
				ProfileName: a.ProfileName, SideChatOf: a.SideChatOf, ReadOnly: a.ReadOnly, TurnStartedAt: a.TurnStartedAt, Activity: protocol.SessionActivity(a), QuietSince: a.QuietSince, WaitingOn: a.WaitingOn, AttentionReason: a.AttentionReason,
				AutoCompact: a.AutoCompact, CompactionCount: a.CompactionCount, MoveProposal: a.MoveProposal, RuleProposals: a.RuleProposals, SkillProposal: a.SkillProposal,
				ProviderOptions: a.ProviderOptions, Goal: a.Goal, UsageLimit: a.UsageLimit, BackgroundWork: a.BackgroundWork,
				CreatedAt: a.CreatedAt, UpdatedAt: a.UpdatedAt,
			}
			if r := a.CurrentRecap(); r != nil {
				info.Recap, info.RecapAsk = r.Text, r.Ask
			}
			if info.Thinking == "" {
				info.Thinking = "auto"
			}
			if info.Mode == "" {
				info.Mode = "default"
			}
			if p, ok := providerEntry(ctx, cl, a.Provider); ok {
				info.AvailableModes = p.Modes
			}
			if cl.ServerInfo().Features.AgentWorker {
				st, err := cl.AgentWorker(ctx, a.ID)
				if err != nil {
					return err
				}
				info.Worker = st.Worker
			}
			cmdutil.PrintOutput(info, func() {
				rows := [][]string{
					{"Id", info.ID}, {"Name", cmdutil.OrDash(info.Title)}, {"Provider", info.Provider},
					{"Model", info.Model}, {"Thinking", info.Thinking}, {"Mode", info.Mode},
					{"Status", stateLabel(a)}, {"Activity", cmdutil.OrDash(activityLabel(a))}, {"Archived", strconv.FormatBool(info.Archived)},
					{"Cwd", info.Cwd}, {"Workspace", cmdutil.OrDash(info.WorkspaceID)}, {"Parent", cmdutil.OrDash(info.ParentSessionID)},
				}
				for _, row := range [][]string{
					{"Turn", turnElapsed(a)}, {"WaitingFor", waitingLabel(a.WaitingOn)}, {"Unread", info.AttentionReason}, {"Profile", info.ProfileName}, {"SideChatOf", info.SideChatOf}, {"ReadOnly", readOnlyLabel(a)}, {"AskedFor", info.RecapAsk}, {"Recap", info.Recap},
					{"Options", cmdutil.OptionsLabel(info.ProviderOptions)}, {"Goal", goalLabel(info.Goal)}, {"UsageLimit", usageLimitLabel(info.UsageLimit)},
				} {
					if row[1] != "" {
						rows = append(rows, row)
					}
				}
				if a.WaitingOn != nil && len(a.WaitingOn.SessionIDs) > 0 {
					rows = append(rows, []string{"WaitsForSessions", strings.Join(a.WaitingOn.SessionIDs, ", ")})
				}
				if p := info.MoveProposal; p != nil {
					rows = append(rows, []string{"AsksToMove", strings.TrimSpace(cmdutil.FirstNonEmpty(p.HostName, p.HostID) + " " + p.Reason)})
				}
				for _, p := range info.RuleProposals {
					rows = append(rows, []string{"ProposesRule", cmdutil.OneLine(p.Text, 200)})
				}
				if p := info.SkillProposal; p != nil {
					rows = append(rows, []string{"ProposesSkill", cmdutil.OneLine(p.Name+": "+p.Description, 200)})
				}
				for _, w := range info.BackgroundWork {
					rows = append(rows, []string{"Background", strings.TrimSpace(w.ID + " " + w.Kind + " " + cmdutil.OneLine(cmdutil.FirstNonEmpty(w.Description, w.Command), 120))})
				}
				if info.CompactionCount > 0 {
					rows = append(rows, []string{"Compactions", strconv.Itoa(info.CompactionCount)})
				}
				if len(info.Labels) > 0 {
					keys := make([]string, 0, len(info.Labels))
					for k := range info.Labels {
						keys = append(keys, k)
					}
					sort.Strings(keys)
					pairs := make([]string, len(keys))
					for i, k := range keys {
						pairs[i] = k + "=" + info.Labels[k]
					}
					rows = append(rows, []string{"Labels", strings.Join(pairs, ", ")})
				}
				if info.Usage != nil {
					cost := formatCost(info.Usage.TotalCostUSD)
					if info.Usage.TotalCostUSD == 0 && a.Work != nil && a.Work.Total.CostUnknown {
						cost = "cost unknown"
					}
					rows = append(rows, []string{"Usage", fmt.Sprintf("in %d · out %d · cached %d · %s",
						info.Usage.InputTokens, info.Usage.OutputTokens, info.Usage.CachedInputTokens, cost)})
				}
				if a.Work != nil && a.Work.Last != nil {
					rows = append(rows, []string{"LastTurn", a.Work.Last.Plain()})
				}
				if work := a.Work.Plain(); work != "" {
					rows = append(rows, []string{"Work", work})
				}
				if len(info.AvailableModes) > 0 {
					ids := make([]string, len(info.AvailableModes))
					for i, m := range info.AvailableModes {
						ids[i] = m.ID
					}
					rows = append(rows, []string{"Modes", strings.Join(ids, ", ")})
				}
				for _, p := range info.PendingPermissions {
					rows = append(rows, []string{"Permission", p.ID + " " + p.ToolName})
				}
				if info.QueuedMessages > 0 {
					rows = append(rows, []string{"Queued", strconv.Itoa(info.QueuedMessages)})
				}
				if info.LastError != "" {
					rows = append(rows, []string{"Error", cmdutil.OneLine(info.LastError, 200)})
				}
				if info.Persistence != nil {
					rows = append(rows, []string{"Session", info.Persistence.Provider + ":" + info.Persistence.ProviderSessionID})
				}
				if cl.ServerInfo().Features.AgentWorker {
					rows = append(rows, workerRows(info.Worker, time.Now())...)
				}
				rows = append(rows,
					[]string{"CreatedAt", info.CreatedAt.Local().Format(time.DateTime)},
					[]string{"UpdatedAt", info.UpdatedAt.Local().Format(time.DateTime)})
				cmdutil.PrintTable([]string{"KEY", "VALUE"}, rows)
			})
			return nil
		},
	}
}

// --- delete / archive / mode / update / import / reload / detach ---

func NewDeleteSessionCmd() *cobra.Command {
	var all bool
	var cwd string
	cmd := &cobra.Command{
		Use:   "delete [session-id]",
		Short: "Delete a session (interrupts it if running, then hard-deletes)",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 && !all && cwd == "" {
				return errors.New("session ID required unless --all or --cwd is specified")
			}
			if len(args) > 0 && (all || cwd != "") {
				return errors.New("pass either a session ID or --all/--cwd, not both")
			}
			ctx, cancel := context.WithTimeout(context.Background(), cmdutil.RequestTimeout)
			defer cancel()
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			var targets []protocol.SessionSnapshot
			if len(args) == 1 {
				a, err := cmdutil.ResolveSession(ctx, cl, args[0])
				if err != nil {
					return err
				}
				targets = append(targets, a)
			} else {
				list, err := cl.ListSessions(ctx, "", true)
				if err != nil {
					return err
				}
				root := ""
				if cwd != "" {
					if root, err = cmdutil.WorkingDir(cwd); err != nil {
						return err
					}
				}
				for _, a := range list {
					if root == "" || isSameOrDescendant(root, a.Cwd) {
						targets = append(targets, a)
					}
				}
			}
			type deleted struct {
				SessionID string `json:"sessionId"`
				Status    string `json:"status"`
			}
			var results []deleted
			var failed error
			for i, a := range targets {
				if err := cl.DeleteSession(ctx, a.ID); err != nil {
					failed = cmdutil.StoppedAt("delete "+a.ID, err, len(targets)-i-1)
					break
				}
				results = append(results, deleted{SessionID: a.ID, Status: "deleted"})
			}
			if failed != nil && len(results) == 0 {
				return failed
			}
			cmdutil.PrintOutput(results, func() {
				if len(results) == 0 {
					fmt.Println("No sessions to delete.")
					return
				}
				for _, r := range results {
					fmt.Printf("Deleted %s\n", r.SessionID)
				}
			})
			return failed
		},
	}
	cmd.Flags().BoolVar(&all, "all", false, "Delete all sessions")
	cmdutil.NamedVar(cmd.Flags(), &cwd, "cwd", "Delete all sessions in this directory or below")
	return cmd
}

func NewArchiveSessionCmd() *cobra.Command {
	var force, unarchive bool
	cmd := &cobra.Command{
		Use:   "archive <session-id>...",
		Short: "Archive one or more sessions (soft-delete)",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := context.WithTimeout(context.Background(), cmdutil.RequestTimeout)
			defer cancel()
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			sessions, err := resolveSessions(ctx, cl, args)
			if err != nil {
				return err
			}
			running := func(a protocol.SessionSnapshot) bool { return !unarchive && a.Status == protocol.SessionStatusRunning }
			if i := slices.IndexFunc(sessions, running); i >= 0 && !force {
				return fmt.Errorf("session %s is running; use --force to interrupt it and archive", sessions[i].ID)
			}
			status := "archived"
			if unarchive {
				status = "unarchived"
			}
			archive := func(a protocol.SessionSnapshot) error {
				if running(a) {
					if err := cl.AbortSession(ctx, a.ID); err != nil {
						return err
					}
				}
				_, err := cl.ArchiveSession(ctx, a.ID, !unarchive)
				return err
			}
			type archived struct {
				SessionID string `json:"sessionId"`
				Status    string `json:"status"`
			}
			var results []archived
			for i, a := range sessions {
				if err = archive(a); err != nil {
					if len(args) > 1 {
						err = cmdutil.StoppedAt("archive "+a.ID, err, len(sessions)-i-1)
					}
					break
				}
				results = append(results, archived{SessionID: a.ID, Status: status})
			}
			if len(results) == 0 {
				return err
			}
			var data any = results
			if len(args) == 1 {
				data = results[0]
			}
			cmdutil.PrintOutput(data, func() {
				for _, r := range results {
					fmt.Printf("%s %s\n", strings.ToUpper(status[:1])+status[1:], r.SessionID)
				}
			})
			return err
		},
	}
	cmd.Flags().BoolVar(&force, "force", false, "Interrupt a running session before archiving")
	cmd.Flags().BoolVar(&unarchive, "undo", false, "Unarchive the sessions instead")
	return cmd
}

func newModeCmd() *cobra.Command {
	var list bool
	cmd := &cobra.Command{
		Use:   "mode <session-id> [mode]",
		Short: "Change a session's operational mode (or --list the available modes)",
		Args:  cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !list && (len(args) < 2 || strings.TrimSpace(args[1]) == "") {
				return errors.New("mode argument required unless --list is specified")
			}
			ctx, cancel := context.WithTimeout(context.Background(), cmdutil.ProviderCheckTimeout)
			defer cancel()
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			a, err := cmdutil.ResolveSession(ctx, cl, args[0])
			if err != nil {
				return err
			}
			if list {
				p, err := cmdutil.FindProvider(ctx, cl, a.Provider)
				if err != nil {
					return err
				}
				modes := p.Modes
				cmdutil.PrintOutput(modes, func() {
					rows := make([][]string, len(modes))
					for i, m := range modes {
						id := m.ID
						if m.ID == a.Mode {
							id += " *"
						}
						rows[i] = []string{id, m.Label, cmdutil.OrDash(m.Description)}
					}
					cmdutil.PrintList([]string{"MODE", "LABEL", "DESCRIPTION"}, rows, "This provider has no modes.")
				})
				return nil
			}
			mode := protocol.SessionModeNamed(strings.TrimSpace(args[1]))
			p, err := cmdutil.FindProvider(ctx, cl, a.Provider)
			if err != nil {
				return err
			}
			if _, err := cmdutil.CheckProviderChoice(ctx, cl, p, cmdutil.ProviderChoice{Mode: mode, CurrentModel: a.Model, Dir: a.Cwd}); err != nil {
				return err
			}
			saved, err := cl.UpdateSession(ctx, protocol.UpdateSessionRequest{SessionID: a.ID, Mode: mode})
			if err != nil {
				return err
			}
			cmdutil.PrintOutput(map[string]any{"sessionId": saved.ID, "mode": saved.Mode}, func() {
				fmt.Printf("%s mode set to %s\n", saved.ID, saved.Mode)
			})
			return nil
		},
	}
	cmd.Flags().BoolVar(&list, "list", false, "List the modes available for this session's provider")
	return cmd
}

func newUpdateSessionCmd() *cobra.Command {
	var name, provider, model, thinking string
	var labels, options []string
	var resetName, readOnly bool
	cmd := &cobra.Command{
		Use:   "update <session-id>",
		Short: "Update a session's name, provider, model, thinking option, provider options or labels",
		Long:  "Update a session's name, provider, model, thinking option, provider options or labels. A session that changes its provider keeps its conversation, takes the new provider's default model unless --model names one, and keeps its mode when the new provider has it. While a turn runs, the change applies to the next one.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			req := protocol.UpdateSessionRequest{ResetTitle: resetName}
			if resetName && cmd.Flags().Changed("name") {
				return errors.New("pass either --name or --reset-name")
			}
			if cmd.Flags().Changed("name") {
				if strings.TrimSpace(name) == "" {
					return errors.New("--name cannot be empty")
				}
				req.Title = strings.TrimSpace(name)
			}
			if cmd.Flags().Changed("thinking") {
				if strings.TrimSpace(thinking) == "" {
					return errors.New("--thinking cannot be empty")
				}
				req.ThinkingOption = strings.TrimSpace(thinking)
			}
			if cmd.Flags().Changed("provider") {
				if req.Provider, req.Model = cmdutil.SplitProviderModel(provider); req.Provider == "" {
					return errors.New("--provider cannot be empty")
				}
			}
			if cmd.Flags().Changed("model") {
				if req.Model = strings.TrimSpace(model); req.Model == "" {
					return errors.New("--model cannot be empty")
				}
			}
			if cmd.Flags().Changed("read-only") {
				req.ReadOnly = &readOnly
			}
			timeout := cmdutil.RequestTimeout
			runs := req.Provider != "" || req.Model != "" || req.ThinkingOption != "" || len(options) > 0
			if runs {
				timeout = cmdutil.ProviderCheckTimeout
			}
			lbls, err := parseKeyValues("--label", labels)
			if err != nil {
				return err
			}
			req.Labels = lbls
			if req.Title == "" && !req.ResetTitle && !runs && len(req.Labels) == 0 && req.ReadOnly == nil {
				return errors.New("nothing to update: pass --name, --reset-name, --provider, --model, --thinking, --option, --label or --read-only")
			}
			ctx, cancel := context.WithTimeout(context.Background(), timeout)
			defer cancel()
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			a, err := cmdutil.ResolveSession(ctx, cl, args[0])
			if err != nil {
				return err
			}
			req.SessionID = a.ID
			if runs {
				if err := checkSessionChange(ctx, cl, a, &req, options); err != nil {
					return err
				}
			}
			saved, err := cl.UpdateSession(ctx, req)
			if err != nil {
				return err
			}
			cmdutil.PrintOutput(saved, func() { fmt.Printf("Updated %s\n", saved.ID) })
			return nil
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "New display name")
	cmd.Flags().BoolVar(&resetName, "reset-name", false, "Go back to the name cut from the first prompt, which Kaji may regenerate")
	cmd.Flags().StringVar(&provider, "provider", "", "Provider or provider/model to go on with (see kaji provider ls)")
	cmd.Flags().StringVar(&model, "model", "", "Model ID (see kaji provider models)")
	cmd.Flags().StringVar(&thinking, "thinking", "", "Thinking option ID")
	cmd.Flags().StringArrayVar(&options, "option", nil, "Provider option key=value, on or off for a toggle; key= takes it away (repeatable; see kaji provider models --options)")
	cmd.Flags().StringArrayVar(&labels, "label", nil, "Add or set label key=value (repeatable or comma-separated; key= removes it)")
	cmd.Flags().BoolVar(&readOnly, "read-only", false, "Hold a side chat to reading, or let it change files and run commands with --read-only=false")
	return cmd
}

// readOnlyLabel says whether a side chat only reads; other sessions have no such line.
func readOnlyLabel(a protocol.SessionSnapshot) string {
	if a.SideChatOf == "" {
		return ""
	}
	return strconv.FormatBool(a.ReadOnly)
}

// checkSessionChange checks the provider, model, thinking option and provider options of req against the catalog and adds what goes with them: on another provider its default model, and its default mode when it does not have the session's; on another model its default thinking option when it does not have the session's.
func checkSessionChange(ctx context.Context, cl *client.Client, a protocol.SessionSnapshot, req *protocol.UpdateSessionRequest, options []string) error {
	switched := req.Provider != "" && req.Provider != a.Provider
	p, err := cmdutil.FindProvider(ctx, cl, cmdutil.FirstNonEmpty(req.Provider, a.Provider))
	if err != nil {
		return err
	}
	if switched {
		if err := cmdutil.CheckProviderReady(p); err != nil {
			return err
		}
	}
	needsDefaults := switched || req.Model != ""
	if needsDefaults {
		// The defaults below come from the catalog, and the models known before it is there are only guesses.
		p = cmdutil.WithCatalog(ctx, cl, p)
	}
	choice := cmdutil.ProviderChoice{Model: req.Model, Thinking: req.ThinkingOption, Options: options, RemoveOptions: true, Dir: a.Cwd, CatalogAsked: needsDefaults}
	if !switched {
		choice.CurrentModel = a.Model
	}
	if req.ProviderOptions, err = cmdutil.CheckProviderChoice(ctx, cl, p, choice); err != nil {
		return err
	}
	if !needsDefaults {
		return nil
	}
	i := slices.IndexFunc(p.Models, func(m protocol.AgentModelDefinition) bool {
		if req.Model == "" {
			return m.IsDefault && !p.CatalogPending
		}
		return m.ID == req.Model || slices.Contains(m.Aliases, req.Model)
	})
	if i >= 0 {
		m := p.Models[i]
		req.Model = cmdutil.FirstNonEmpty(req.Model, m.ID)
		if req.ThinkingOption == "" && a.ThinkingOption != "" {
			req.ThinkingOption = m.DefaultThinkingOptionID
			if slices.ContainsFunc(m.ThinkingOptions, func(o protocol.AgentSelectOption) bool { return o.ID == a.ThinkingOption }) {
				req.ThinkingOption = a.ThinkingOption
			}
		}
	}
	if switched && a.Mode != "" && len(p.Modes) > 0 && protocol.ResolveSessionMode(p.Modes, a.Mode) == "" {
		req.Mode = cmdutil.FirstNonEmpty(p.DefaultModeID, p.Modes[0].ID)
	}
	return nil
}

func NewImportCmd() *cobra.Command {
	var provider, cwd, title string
	var labels []string
	cmd := &cobra.Command{
		Use:   "import <provider-session-id>",
		Short: "Import an existing provider session as a Kaji session",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			providerSessionID := strings.TrimSpace(args[0])
			if providerSessionID == "" {
				return errors.New("provider session ID is required")
			}
			if strings.TrimSpace(provider) == "" {
				return errors.New("--provider is required")
			}
			lbls, err := parseKeyValues("--label", labels)
			if err != nil {
				return err
			}
			if cwd, err = cmdutil.WorkingDir(cwd); err != nil {
				return err
			}
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			if title == "" {
				if sessions, err := cl.ListProviderSessions(ctx, cwd); err == nil {
					for _, s := range sessions {
						// A provider that shares the sessions of another, as everyapi-claude those of claude, does not list them itself.
						if s.ProviderSessionID == providerSessionID {
							title = s.Title
							break
						}
					}
				}
			}
			ws, err := workspaceForDir(ctx, cl, cwd)
			if err != nil {
				return err
			}
			ag, err := cl.CreateSession(ctx, protocol.CreateSessionRequest{
				WorkspaceID: ws.ID,
				Cwd:         cwd,
				Config:      protocol.SessionConfig{Provider: provider, Title: title, Labels: lbls},
				ResumeFrom:  &protocol.SessionPersistenceHandle{Provider: provider, ProviderSessionID: providerSessionID},
			})
			if err != nil {
				return err
			}
			printRunResult(toRunResult(ag, "created"))
			return nil
		},
	}
	cmd.Flags().StringVar(&provider, "provider", "", "Agent provider ID (required)")
	cmd.Flags().StringVar(&cwd, "cwd", "", "Working directory of the session (default: current)")
	cmd.Flags().StringVar(&title, "title", "", "Session title (default: the provider session's title)")
	cmd.Flags().StringArrayVar(&labels, "label", nil, "Label key=value (repeatable)")
	return cmd
}

// workspaceForDir reuses an active workspace rooted at dir, or registers a new local workspace for it.
func workspaceForDir(ctx context.Context, cl *client.Client, dir string) (protocol.Workspace, error) {
	list, err := cl.ListWorkspaces(ctx, false)
	if err != nil {
		return protocol.Workspace{}, err
	}
	for _, w := range list {
		if !w.Archived && filepath.Clean(w.Cwd) == filepath.Clean(dir) {
			return w, nil
		}
	}
	resp, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: dir})
	if err != nil {
		return protocol.Workspace{}, err
	}
	return resp.Workspace, nil
}

func newReloadCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "reload <session-id>",
		Short: "Reload a session (restarts its provider session)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			a, err := cmdutil.ResolveSession(ctx, cl, args[0])
			if err != nil {
				return err
			}
			res, err := cl.ReloadSession(ctx, a.ID)
			if err != nil {
				return err
			}
			out := map[string]any{"sessionId": res.Session.ID, "status": "reloaded", "timelineSize": res.TimelineSize}
			cmdutil.PrintOutput(out, func() {
				cmdutil.PrintTable([]string{"SESSION ID", "STATUS", "TIMELINE"}, [][]string{{res.Session.ID, "reloaded", strconv.Itoa(res.TimelineSize)}})
			})
			return nil
		},
	}
}

func newDetachCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "detach <session-id>",
		Short: "Make a subagent independent without stopping or moving it",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := context.WithTimeout(context.Background(), cmdutil.RequestTimeout)
			defer cancel()
			cl, err := cmdutil.DialClient(ctx, client.EventHandlers{})
			if err != nil {
				return err
			}
			defer cl.Close()
			a, err := cmdutil.ResolveSession(ctx, cl, args[0])
			if err != nil {
				return err
			}
			prev := a.ParentSessionID
			if prev != "" {
				if a, err = cl.DetachSession(ctx, a.ID); err != nil {
					return err
				}
			}
			out := map[string]any{"sessionId": a.ID, "status": "detached", "previousParentSessionId": prev}
			cmdutil.PrintOutput(out, func() {
				if prev == "" {
					fmt.Printf("%s has no parent session\n", a.ID)
					return
				}
				fmt.Printf("Detached %s from %s\n", a.ID, prev)
			})
			return nil
		},
	}
}

// NewSessionCmd builds `kaji session`; `kaji session`, its name before sessions were called that, keeps working as an alias.
func NewSessionCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "session", Short: "Session management commands"}
	cmd.AddCommand(
		NewListSessionsCmd("ls"), NewRunCmd(), NewImportCmd(), NewAttachCmd(), NewLogsCmd(),
		NewStopCmd(), NewDeleteSessionCmd(), NewSendCmd(), NewInspectCmd(), NewWaitCmd(),
		newModeCmd(), NewArchiveSessionCmd(), newReloadCmd(), newResumeCmd(), newLimitsCmd(), newDetachCmd(), newUpdateSessionCmd(),
	)
	cmd.AddCommand(newSessionBackgroundCmd(), newSessionSubagentsCmd(), newSessionGoalCmd(), newSessionProgressCmd(), newSessionCompactCmd(), newSessionTitleCmd(), newSessionReadCmd(), newSessionMuteCmd())
	cmd.AddCommand(newSessionMoveCmd(protocol.SessionMoveModeMove), newSessionMoveCmd(protocol.SessionMoveModeCopy))
	cmd.AddCommand(newSessionPromptsCmd(), newSessionRewindCmd(), newSessionForkCmd(), newSessionExportCmd(), newSessionSideChatCmd(), newSessionQueueCmd(), newSessionLaterCmd(), newSessionAutoCompactCmd(), newSessionMarkReadCmd(), newSessionMarkUnreadCmd(), newSessionMovesCmd(), newSessionBriefCmd(), newSessionFilesCmd(), newSessionPreferencesCmd())
	cmdutil.AddOnFlag(cmd)
	return cmd
}
