//go:build !js

package sessioncmd

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"github.com/yldm-ai/kaji/apps/cli/internal/cmdutil"
	"github.com/yldm-ai/kaji/packages/daemon/eventhooks"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// followPoll is how often the file is looked at. Looking works on network disks too, which report no changes.
const followPoll = 250 * time.Millisecond

func newControlFollowCmd() *cobra.Command {
	var file, cursor string
	cmd := &cobra.Command{
		Use:   "follow",
		Short: "Print each event that kaji control receive keeps, once and over restarts",
		Long:  "Print the events from the file of kaji control receive as they arrive, one line each: how long it took from the event to this line, its severity, its type and its summary, or with --json the whole event. A cursor file remembers the last printed event, so that a restart goes on after it and repeats nothing; the first start begins with what arrives from then on. The most severe event comes first, also before older ones that are still to print: critical, error, warning, info, debug. Events that are over 30 minutes old when their turn comes are counted in one line of the type events.backlog, except warnings and worse, which are always printed. At the end the latency of the printed events goes to stderr.",
		Example: "  kaji control follow --file ~/events.jsonl\n" +
			"  kaji control follow --file ~/events.jsonl --cursor ~/manager.cursor --json",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := cmdutil.ValidateStreamFormat("kaji control follow"); err != nil {
				return err
			}
			if file == "" {
				return errors.New("--file names the file of kaji control receive")
			}
			path, err := filepath.Abs(file)
			if err != nil {
				return err
			}
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			return followEvents(ctx, path, cmp.Or(cursor, path+".cursor"), cmdutil.StructuredOutput(), os.Stdout, os.Stderr)
		},
	}
	cmd.Flags().StringVar(&file, "file", "", "File that kaji control receive appends to")
	cmd.Flags().StringVar(&cursor, "cursor", "", "File that remembers the last printed event; each reader needs its own (default: the name of --file with .cursor)")
	return cmd
}

// followEvents prints events until ctx ends.
func followEvents(ctx context.Context, path, cursor string, asJSON bool, out, log io.Writer) error {
	f, err := eventhooks.OpenFollower(path, cursor)
	if err != nil {
		return err
	}
	defer f.Close()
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
			lineBuf = fmt.Appendf(lineBuf, "  %-8s  ", strings.ToUpper(e.Event.Severity))
			lineBuf = append(lineBuf, e.Event.Type...)
			lineBuf = append(lineBuf, "  "...)
			lineBuf = append(lineBuf, cmdutil.PlainText(cmdutil.OneLine(e.Event.Summary, 1000))...)
			lineBuf = append(lineBuf, '\n')
			_, err := out.Write(lineBuf)
			return err
		})
		if ctx.Err() != nil {
			return nil
		}
		if err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
		}
	}
}
