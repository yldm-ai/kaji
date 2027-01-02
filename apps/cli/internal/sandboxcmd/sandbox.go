//go:build !js

// Package sandboxcmd has kaji sandbox, which runs the commands of a local checkout on a cloud node.
package sandboxcmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
	"mvdan.cc/sh/v3/syntax"
)

// NewSandboxCmd runs builds and tests away from the computer where the agent works.
func NewSandboxCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "sandbox",
		Short: "Build and test this checkout on a cloud node, while the agent and its sign-in stay here",
		Long: `Run a command on a cloud node with the files of this checkout, as they are now: commits that are not pushed, changes that are not committed and new files come along, files that Git ignores do not. The output and the exit code come back as if the command ran here.

The node gets no sign-in of an agent, and refuses to run anything when it finds one. The command sees only a few variables of the node and those of --env.

When the connection breaks or this computer sleeps, the command goes on there, and the output continues where it stopped.`,
	}
	cmd.AddCommand(newRunCmd(), newAttachCmd(), newLsCmd(), newStopCmd())
	return cmd
}

func newRunCmd() *cobra.Command {
	var on, dir string
	var env []string
	var limit time.Duration
	var detach bool
	cmd := &cobra.Command{
		Use:   "run [flags] -- <command> [args...]",
		Short: "Run a command with the files of this checkout on a cloud node",
		Long:  "Run a command with the files of this checkout on a cloud node and print its output. One argument is a line for the shell; several are a program and its arguments. Ctrl+C stops the command. When this program is ended in another way, the command goes on, and kaji sandbox attach shows the rest.",
		Example: `  kaji sandbox run -- go test ./...
  kaji sandbox run --timeout 20m -- 'make build && make test'`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if limit < 0 || limit > 0 && limit < time.Second {
				return errors.New("--timeout has to be at least 1s")
			}
			vars := map[string]string{}
			for _, kv := range env {
				name, value, ok := strings.Cut(kv, "=")
				if !ok {
					// As docker run -e does: the value is that of this computer.
					if value, ok = os.LookupEnv(name); !ok {
						return fmt.Errorf("--env %s: the variable is not set here; write %s=value", name, name)
					}
				}
				vars[name] = value
			}
			if dir == "" {
				var err error
				if dir, err = os.Getwd(); err != nil {
					return err
				}
			}
			command := args
			if len(args) == 1 {
				command = []string{"/bin/sh", "-c", args[0]}
			}
			return run(runOptions{on: on, dir: dir, detach: detach, request: protocol.SandboxStartRequest{Command: command, Env: vars, TimeoutSeconds: int(limit / time.Second)}})
		},
	}
	f := cmd.Flags()
	// What follows the command belongs to it.
	f.SetInterspersed(false)
	cmdutil.NamedVar(f, &on, "on", "Run on this connected host (ID or name, see kaji host ls) instead of the cloud node with the most room")
	f.StringVar(&dir, "dir", "", "Folder of the checkout to run in (default: the current one)")
	f.StringArrayVarP(&env, "env", "e", nil, "Variable for the command, as NAME=value, or NAME for the value it has here; repeat it for more")
	f.DurationVar(&limit, "timeout", 0, "End the command after this long, such as 20m (default: never)")
	f.BoolVar(&detach, "detach", false, "Print the ID once the command is accepted, and do not wait")
	return cmd
}

// splitRef takes a job apart as the other commands name it: the host and the ID there.
func splitRef(ref string) (host, id string, err error) {
	i := strings.LastIndexByte(ref, '/')
	if i <= 0 || i == len(ref)-1 {
		return "", "", fmt.Errorf("%q is no command of a sandbox; write it as <host>/<id>, see kaji sandbox ls", ref)
	}
	return ref[:i], ref[i+1:], nil
}

func newAttachCmd() *cobra.Command {
	var from int64
	cmd := &cobra.Command{
		Use:   "attach <host>/<id>",
		Short: "Print the output of a command in a sandbox and wait for its end",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			host, id, err := splitRef(args[0])
			if err != nil {
				return err
			}
			if from < 0 {
				return errors.New("--from is negative")
			}
			r := &remote{host: host}
			defer r.close()
			return follow(r, id, from)
		},
	}
	cmd.Flags().Int64Var(&from, "from", 0, "Leave out this many bytes of output")
	return cmd
}

// stopWait is how long kaji sandbox stop waits for the end of a command, which is killed at once.
const stopWait = 5 * time.Second

// behindAll is an offset that no output reaches. A larger one would overflow when the node reads a block there.
const behindAll = 1 << 62

func newStopCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "stop <host>/<id>",
		Short: "Stop a command in a sandbox and everything it started",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			host, id, err := splitRef(args[0])
			if err != nil {
				return err
			}
			cmdutil.FlagOn = host
			return cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
				job, err := cl.StopSandbox(ctx, id)
				if err != nil {
					return err
				}
				if !job.Ended() {
					// The answer comes before the command is gone. Reading behind all output waits for its end.
					if res, err := cl.ReadSandbox(ctx, protocol.SandboxReadRequest{ID: id, Offset: behindAll, WaitMs: int(stopWait / time.Millisecond)}); err == nil {
						job = res.Job
					}
				}
				cmdutil.PrintOutputIDs(job, []string{args[0]}, func() {
					if !job.Ended() {
						fmt.Println("stopping; kaji sandbox ls says when it has ended")
						return
					}
					fmt.Println(stateWords(job))
				})
				return nil
			})
		},
	}
}

// hostJob is a job with the host that has it.
type hostJob struct {
	Host string `json:"host"`
	protocol.SandboxJob
}

func newLsCmd() *cobra.Command {
	var on string
	cmd := &cobra.Command{
		Use:   "ls",
		Short: "List the commands that cloud nodes run, and ran in the last 3 days",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			hosts := []string{on}
			if on == "" {
				found, err := nodes()
				if err != nil {
					return err
				}
				hosts = order(found, "", nil)
			}
			list := []hostJob{}
			var ids []string
			for _, host := range hosts {
				cmdutil.FlagOn = host
				err := cmdutil.WithClient(cmdutil.RequestTimeout, func(ctx context.Context, cl *client.Client) error {
					jobs, err := cl.ListSandbox(ctx)
					for _, j := range jobs {
						list = append(list, hostJob{host, j})
						ids = append(ids, host+"/"+j.ID)
					}
					return err
				})
				if protocol.IsUnsupportedRPCError(err) && on == "" {
					continue
				}
				if err != nil {
					fmt.Fprintf(cmdutil.Stderr, "%s did not say what it runs: %v\n", host, err)
				}
			}
			cmdutil.PrintOutputIDs(list, ids, func() {
				rows := make([][]string, len(list))
				for i, j := range list {
					rows[i] = []string{ids[i], stateWords(j.SandboxJob), took(j.SandboxJob), cmdutil.OrDash(j.Source), commandLine(j.Command)}
				}
				cmdutil.PrintList([]string{"ID", "STATE", "TIME", "FILES OF", "COMMAND"}, rows, "No cloud node ran a command in the last 3 days.")
			})
			return nil
		},
	}
	cmdutil.NamedVar(cmd.Flags(), &on, "on", "Only this connected host")
	return cmd
}

// commandLine is the command as it was written.
func commandLine(command []string) string {
	if len(command) == 3 && command[0] == "/bin/sh" && command[1] == "-c" {
		return command[2]
	}
	words := make([]string, len(command))
	for i, w := range command {
		words[i] = w
		if quoted, err := syntax.Quote(w, syntax.LangPOSIX); err == nil {
			words[i] = quoted
		}
	}
	return strings.Join(words, " ")
}

func took(j protocol.SandboxJob) string {
	if j.StartedAt == nil {
		return "-"
	}
	end := time.Now()
	if j.EndedAt != nil {
		end = *j.EndedAt
	}
	return end.Sub(*j.StartedAt).Round(100 * time.Millisecond).String()
}

func stateWords(j protocol.SandboxJob) string {
	switch {
	case j.State == protocol.SandboxDone && j.ExitCode != nil:
		return fmt.Sprintf("ended with exit code %d", *j.ExitCode)
	case j.State == protocol.SandboxTimedOut:
		return "ended at its time limit"
	case j.Error != "":
		return j.State + ": " + j.Error
	}
	return j.State
}
