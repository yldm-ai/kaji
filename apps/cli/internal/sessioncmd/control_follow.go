//go:build !js

package sessioncmd

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/apps/cli/internal/daemoncmd"
	"github.com/yldm-ai/kaji/packages/daemon/automation/eventhooks"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// followPoll is how often the file is looked at. Looking works on network disks too, which report no changes.
const followPoll = 250 * time.Millisecond

var (
	// followAwait is how often a full output is looked at.
	followAwait = 5 * time.Millisecond
	// followUpdate is how often it is looked whether the daemon updated itself.
	followUpdate = time.Minute
)

func newControlFollowCmd() *cobra.Command {
	var file, cursor string
	cmd := &cobra.Command{
		Use:   "follow",
		Short: "Print each event of the control center as it happens, once and over restarts",
		Long:  "Print the events of the control center as they happen, one line each. Without --file they come from the control computer of the fleet through the daemon of this computer: no webhook or receiver is needed, and when another computer takes the control over, the command goes on there. What happened while the command was away is printed when it is back, for up to three days. With --file they come from the file of kaji control receive, which gets nothing more once another computer has the control. A line has how long it took from the event to this line, its severity, its type and its summary, or with --json the whole event. A cursor file remembers the last printed event, so that a restart goes on after it and repeats nothing; the first start begins with what arrives from then on. The most severe event comes first, also before older ones that are still to print: critical, error, warning, info, debug. Warnings and worse that are over 30 minutes old come after the newer ones and take turns with new events below warning, so that a reader with a lot to catch up on still hears at once of what happens now. In a pipe on Linux, the next event is chosen when the reader took the last. When the daemon updated itself, the command goes on in the new build. Events that are over 30 minutes old when their turn comes are counted in one line of the type events.backlog, except warnings and worse, which are always printed. At the end the latency of the printed events goes to stderr.",
		Example: "  kaji control follow\n" +
			"  kaji control follow --cursor ~/manager.cursor --json\n" +
			"  kaji control follow --file ~/events.jsonl\n" +
			"  kaji control follow --file ~/events.jsonl --cursor ~/manager.cursor --json",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := cmdutil.ValidateStreamFormat("kaji control follow"); err != nil {
				return err
			}
			path, err := "", error(nil)
			if file != "" {
				path, err = filepath.Abs(file)
				cursor = cmp.Or(cursor, path+".cursor")
			} else if cursor == "" {
				cursor, err = feedCursor()
			}
			if err != nil {
				return err
			}
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			newer := func() string { return daemoncmd.NewerDaemonBuild(os.Args[1:]) }
			for {
				binary, err := followEvents(ctx, path, cursor, cmdutil.StructuredOutput(), os.Stdout, os.Stderr, newer)
				if binary == "" || err != nil {
					return err
				}
				// The cursor is saved and unlocked, so the other build goes on after the last event.
				err = daemoncmd.ContinueIn(binary)
				slog.Warn("follow the events in the daemon's build", "binary", binary, "error", err)
				newer = nil
			}
		},
	}
	cmd.Flags().StringVar(&file, "file", "", "File of kaji control receive to read instead of asking the control computer")
	cmd.Flags().StringVar(&cursor, "cursor", "", "File that remembers the last printed event; each reader needs its own (default: control-follow.cursor in the Kaji home, or the name of --file with .cursor)")
	return cmd
}

// errNewerBuild ends a follower that goes on in another build.
var errNewerBuild = errors.New("the daemon updated itself")

// followEvents prints the events in the file at path, or those of the control computer without one, until ctx ends or newer, unless it is nil, names a build to go on in, which it returns.
func followEvents(ctx context.Context, path, cursor string, asJSON bool, out, log io.Writer, newer func() string) (string, error) {
	var f *eventhooks.Follower
	var err error
	if path == "" {
		var end func()
		if f, end, err = openFeed(ctx, cursor, log); err != nil {
			return "", err
		}
		defer end()
	} else {
		if f, err = eventhooks.OpenFollower(path, cursor); err != nil {
			return "", err
		}
		defer f.Close()
	}
	looked, binary := time.Now(), ""
	pipe, _ := out.(*os.File)
	// Poll returns only when nothing waits, which can take days behind a slow output, so the new build is looked for between two events.
	f.Await = func() (waited bool, err error) {
		for {
			if newer != nil && time.Since(looked) >= followUpdate {
				looked = time.Now()
				if binary = newer(); binary != "" {
					return waited, errNewerBuild
				}
			}
			if pipe == nil || eventhooks.Unread(pipe) == 0 {
				return waited, nil
			}
			waited = true
			select {
			case <-ctx.Done():
				return waited, ctx.Err()
			case <-time.After(followAwait):
			}
		}
	}
	var tookBuf [1000]time.Duration
	tookCount := 0
	tookHead := 0
	defer func() {
		var took []time.Duration
		if tookCount == len(tookBuf) {
			took = tookBuf[:]
		} else {
			took = tookBuf[:tookCount]
		}
		if l := protocol.NewEventLatency(took); l != nil {
			_, _ = fmt.Fprintf(log, "From event to this output: %s\n", l)
		}
	}()
	var lineBuf []byte
	tick := time.NewTicker(followPoll)
	defer tick.Stop()
	for {
		err := f.Poll(time.Now(), func(e eventhooks.FollowedEvent) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			d := max(0, time.Since(e.Event.Time))
			if e.Event.Backlog == nil && !e.Event.Time.IsZero() {
				tookBuf[tookHead] = d
				tookHead = (tookHead + 1) % len(tookBuf)
				if tookCount < len(tookBuf) {
					tookCount++
				}
			}
			if asJSON {
				lineBuf = append(lineBuf[:0], e.Body...)
				lineBuf = append(lineBuf, '\n')
				_, err := out.Write(lineBuf)
				return err
			}
			lineBuf = e.Event.Time.Local().AppendFormat(lineBuf[:0], "2006-01-02 15:04:05")
			lineBuf = append(lineBuf, "  +"...)
			lineBuf = append(lineBuf, d.Round(time.Millisecond).String()...)
			lineBuf = append(lineBuf, "  "...)
			sev := e.Event.Severity
			for i := 0; i < len(sev); i++ {
				c := sev[i]
				if c >= 'a' && c <= 'z' {
					c -= 'a' - 'A'
				}
				lineBuf = append(lineBuf, c)
			}
			for pad := 8 - len(sev); pad > 0; pad-- {
				lineBuf = append(lineBuf, ' ')
			}
			lineBuf = append(lineBuf, "  "...)
			lineBuf = append(lineBuf, e.Event.Type...)
			lineBuf = append(lineBuf, "  "...)
			summaryStart := len(lineBuf)
			lineBuf = cmdutil.AppendOneLine(lineBuf, e.Event.Summary, 1000)
			if cmdutil.NeedsPlainTextBytes(lineBuf[summaryStart:]) {
				plain := cmdutil.PlainText(string(lineBuf[summaryStart:]))
				lineBuf = append(lineBuf[:summaryStart], plain...)
			}
			lineBuf = append(lineBuf, '\n')
			_, err := out.Write(lineBuf)
			return err
		})
		if ctx.Err() != nil {
			return "", nil
		}
		if err == nil {
			_, err = f.Await()
		}
		if errors.Is(err, errNewerBuild) {
			return binary, nil
		}
		if err != nil && ctx.Err() == nil {
			return "", err
		}
		select {
		case <-ctx.Done():
			return "", nil
		case <-tick.C:
		}
	}
}
