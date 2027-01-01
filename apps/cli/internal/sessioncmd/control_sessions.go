//go:build !js

package sessioncmd

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func newControlSessionsCmd() *cobra.Command {
	var req protocol.ControlSessionsRequest
	// Archived sessions are not asked for here.
	states := slices.DeleteFunc(slices.Clone(sessionStates), func(s string) bool { return s == protocol.HookStateArchived })
	cmd := &cobra.Command{
		Use:   "sessions [session-id]...",
		Short: "Show how the work of every session goes and what it needs",
		Long: "Show for every session of all hosts, or the given ones: its host, provider and model, branch and worktree, state, phase and progress, when it last did something, what it needs and for how long, its pull requests with their checks, and its commits and changed files. The sessions that are stuck or wait for somebody come first. On a daemon that is no control center these are its own sessions.\n\n" +
			"A session is stuck when it has waited for an answer for control_center.needs_input_after, or when it is unfinished and has shown no progress for control_center.no_progress_after. With --json everything is printed; without it, name sessions to see all of their details.",
		Example: "  kaji control sessions\n  kaji control sessions --stuck --json\n  kaji control sessions se-1a2b3c4d",
		RunE: func(_ *cobra.Command, args []string) error {
			for _, state := range req.States {
				if !slices.Contains(states, state) {
					return fmt.Errorf("--state must be one of %s", strings.Join(states, ", "))
				}
			}
			// A filter can leave out a session that is there.
			filtered := req.Host != "" || len(req.States) > 0 || req.Stuck || req.NeedsInput
			// The daemon compares beginnings of whole IDs, while other commands also take an ID without its "se-".
			req.SessionIDs = nil
			for _, id := range args {
				req.SessionIDs = append(req.SessionIDs, id, "se-"+id)
			}
			return withControlCenter(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				res, err := cl.ControlSessions(ctx, req)
				if protocol.IsUnsupportedRPCError(err) {
					return fmt.Errorf("the daemon %s is too old for kaji control sessions; update it first", cl.ServerInfo().Version)
				}
				if err != nil {
					return err
				}
				ids := make([]string, len(res.Sessions))
				for i, r := range res.Sessions {
					ids[i] = r.SessionID
				}
				cmdutil.PrintOutputIDs(res, ids, func() {
					if len(args) == 0 {
						printSessionReports(res.Sessions)
						return
					}
					if filtered && len(res.Sessions) == 0 {
						fmt.Println("None of these sessions matches.")
					}
					for i, r := range res.Sessions {
						if i > 0 {
							fmt.Println()
						}
						printSessionReport(r)
					}
				})
				if filtered {
					return nil
				}
				return missingSessions(args, res.Sessions)
			})
		},
	}
	f := cmd.Flags()
	f.StringVar(&req.Host, "from", "", "Only the sessions of this host, by name or ID")
	f.StringSliceVar(&req.States, "state", nil, "Only sessions in these states: "+strings.Join(states, ", "))
	f.BoolVar(&req.Stuck, "stuck", false, "Only sessions that are stuck")
	f.BoolVar(&req.NeedsInput, "needs-input", false, "Only sessions with a permission request or a question open; --state blocked has those that said what they need")
	return cmd
}

// missingSessions names the IDs of args that no session of found has.
func missingSessions(args []string, found []protocol.ControlSessionReport) error {
	missing := slices.DeleteFunc(slices.Clone(args), func(id string) bool {
		return slices.ContainsFunc(found, func(r protocol.ControlSessionReport) bool {
			return strings.HasPrefix(r.SessionID, id) || strings.HasPrefix(r.SessionID, "se-"+id)
		})
	})
	if len(missing) == 0 {
		return nil
	}
	return fmt.Errorf("no such session, or it is archived: %s", strings.Join(missing, ", "))
}

// printSessionReports lists one session a row, with what it needs or why it is stuck below the table.
func printSessionReports(list []protocol.ControlSessionReport) {
	if len(list) == 0 {
		fmt.Println("No sessions.")
		return
	}
	rows := make([][]string, 0, len(list))
	var notes []string
	for _, r := range list {
		host, phase, pr := r.HostName, cmdutil.OrDash(r.Phase), "-"
		if r.HostOffline {
			host += " (offline)"
		}
		if r.Phase != "" && !r.PhaseReported {
			phase += "?"
		}
		if len(r.PullRequests) > 0 {
			pr = pullText(r.PullRequests[0])
		}
		rows = append(rows, []string{r.SessionID, cmdutil.OrDash(cmdutil.OneLine(r.Title, 40)), host, r.State, phase, cmdutil.OrDash(r.ProgressText()), agoText(r.ProgressAgeSeconds), pr, cmdutil.OrDash(r.Work.Plain())})
		if len(r.Needs) > 0 || r.Stuck != nil || r.State == protocol.HookStateFailed {
			notes = append(notes, r.SessionID+": "+r.Summary)
		}
	}
	cmdutil.PrintTable([]string{"SESSION", "TITLE", "HOST", "STATE", "PHASE", "PROGRESS", "LAST PROGRESS", "PULL REQUEST", "WORK"}, rows)
	if len(notes) > 0 {
		fmt.Println("\nNeeds attention:")
		for _, n := range notes {
			fmt.Println("  " + n)
		}
	}
}

func pullText(p protocol.ControlSessionPullRequest) string {
	s := fmt.Sprintf("#%d %s", p.Number, p.State)
	if p.State == "open" && p.Checks != "" && p.Checks != protocol.ChecksNone {
		s += ", checks " + p.Checks
	}
	return strings.TrimSpace(s)
}

func agoText(age *int64) string {
	if age == nil {
		return "-"
	}
	return protocol.PlainAge(time.Duration(*age)*time.Second) + " ago"
}

// printSessionReport prints everything known of one session.
func printSessionReport(r protocol.ControlSessionReport) {
	fmt.Printf("%s  %s\n%s\n", r.SessionID, cmp.Or(r.Title, "Untitled session"), r.Summary)
	line := func(name, value string) {
		if value != "" {
			fmt.Printf("  %-14s %s\n", name, value)
		}
	}
	host := r.HostName
	if r.HostOffline {
		host += " (offline, last known state)"
	}
	line("Host", host)
	line("Task", r.TaskKey)
	line("Started by", r.ParentSessionID)
	line("Provider", strings.TrimSuffix(r.Provider+"/"+r.Model, "/"))
	branch := r.Branch
	if r.BaseBranch != "" && branch != "" {
		branch += " (from " + r.BaseBranch + ")"
	}
	line("Repository", r.Repository)
	line("Branch", branch)
	if r.Worktree {
		line("Worktree", r.Directory)
	} else {
		line("Directory", r.Directory)
	}
	line("State", r.State)
	phase := r.Phase
	if phase != "" && !r.PhaseReported {
		phase += " (judged by its tool calls, not reported)"
	}
	line("Phase", phase)
	line("Progress", r.ProgressText())
	line("Now", r.Activity)
	if r.ProgressAgeSeconds != nil {
		line("Last progress", agoText(r.ProgressAgeSeconds))
	}
	if r.LastActivitySeconds != nil {
		line("Last activity", agoText(r.LastActivitySeconds))
	}
	for _, n := range r.Needs {
		text := fmt.Sprintf("%s for %s: %s", n.Kind, protocol.PlainAge(time.Duration(n.AgeSeconds)*time.Second), n.Text)
		if n.RequestID != "" {
			text += " (request " + n.RequestID + ")"
		}
		line("Needs", text)
	}
	for _, p := range r.PullRequests {
		text := strings.TrimSpace(pullText(p) + " " + p.Title)
		if len(p.FailedChecks) > 0 {
			text += " (failed: " + strings.Join(p.FailedChecks, ", ") + ")"
		}
		if p.Conflict {
			text += " (conflicts with its base branch)"
		}
		if p.State == "open" && p.BehindBase {
			text += " (behind its base branch)"
		}
		line("Pull request", text)
		line("", p.URL)
	}
	if g := r.Git; g != nil {
		line("Changes", fmt.Sprintf("%d commits ahead, %d files changed (+%d -%d), %d not committed", g.CommitsAhead, g.FilesChanged, g.Additions, g.Deletions, g.Uncommitted))
	}
	if r.Tests != nil {
		line("Tests", r.Tests.Plain())
	}
	if r.Work != nil && r.Work.Last != nil {
		line("Last turn", r.Work.Last.Plain())
	}
	line("Work", r.Work.Plain())
	line("Error", r.Error)
	line("Incomplete", r.Incomplete)
}
