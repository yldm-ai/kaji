//go:build !js

package providers

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// leftOutputTail is how much of the end of a command's output the next turn is told, in characters.
	leftOutputTail = 1000
	// leftFinishedMost is how many ended commands the next turn is told of, the last ones.
	leftFinishedMost = 10
)

// leftRunning keeps the commands that outlive the turn that started them, for an agent whose process serves one turn. Claude Code needs none of it, as its process stays between turns.
type leftRunning struct {
	mu        sync.Mutex
	bySession map[string]*leftSession
}

type leftSession struct {
	commands []*leftCommand
	reporter BackgroundReporter
	// finished says of the commands that ended since the last turn how they did.
	finished []string
	// telling is held while the reporter hears of a change, so that it hears of them in order. It is taken before leftRunning.mu.
	telling sync.Mutex
}

// leftCommand is one command that goes on.
type leftCommand struct {
	id, command string
	// end ends it, together with every other command of the same process, and returns without waiting.
	end func()
	// process is what the commands have in common that only end together, nil for one that ends alone.
	process any
	// busy, when set, reports that ending it would end more than commands for now.
	busy func() bool
	// kept is set once it outlived its turn. Whoever runs the command guards it.
	kept bool
}

// aloneLocked reports whether ending c ends nothing else.
func (s *leftSession) aloneLocked(c *leftCommand) bool {
	return (c.busy == nil || !c.busy()) && (c.process == nil || !slices.ContainsFunc(s.commands, func(o *leftCommand) bool { return o != c && o.process == c.process }))
}

// keep takes over commands of the session and tells reporter.
func (l *leftRunning) keep(sessionID string, reporter BackgroundReporter, commands ...*leftCommand) {
	l.mu.Lock()
	if l.bySession == nil {
		l.bySession = make(map[string]*leftSession)
	}
	s := l.bySession[sessionID]
	if s == nil {
		s = &leftSession{}
		l.bySession[sessionID] = s
	}
	s.commands = append(s.commands, commands...)
	if reporter != nil {
		s.reporter = reporter
	}
	l.mu.Unlock()
	l.tell(s)
}

// ended forgets a command that is over and keeps how it ended for the next turn.
func (l *leftRunning) ended(sessionID string, command *leftCommand, how, output string) {
	l.mu.Lock()
	s := l.bySession[sessionID]
	if s == nil {
		l.mu.Unlock()
		return
	}
	before := len(s.commands)
	s.commands = slices.DeleteFunc(s.commands, func(c *leftCommand) bool { return c == command })
	changed := len(s.commands) != before
	if changed {
		line := protocol.PreviewText(command.command) + ": " + how
		if output = strings.TrimSpace(output); output != "" {
			if r := []rune(output); len(r) > leftOutputTail {
				output = "…" + string(r[len(r)-leftOutputTail:])
			}
			line += "\n" + output
		}
		s.finished = append(s.finished, line)
		s.finished = s.finished[max(0, len(s.finished)-leftFinishedMost):]
	}
	l.mu.Unlock()
	if changed {
		l.tell(s)
	}
}

// refresh tells the reporter of the session again, as what can be stopped has changed.
func (l *leftRunning) refresh(sessionID string) {
	l.mu.Lock()
	s := l.bySession[sessionID]
	l.mu.Unlock()
	if s != nil {
		l.tell(s)
	}
}

func (l *leftRunning) tell(s *leftSession) {
	s.telling.Lock()
	defer s.telling.Unlock()
	l.mu.Lock()
	items := make([]BackgroundWorkInput, len(s.commands))
	for i, c := range s.commands {
		items[i] = BackgroundWorkInput{ID: c.id, Kind: protocol.BackgroundWorkKindShell, Description: c.command, Command: c.command, CanStop: s.aloneLocked(c)}
	}
	reporter := s.reporter
	l.mu.Unlock()
	if reporter != nil {
		reporter.OnBackgroundWork(items)
	}
}

// note tells the agent at the start of a turn what became of the commands it left running, empty without any. Its new process does not know them, and would take one that still waits for a sign-in for lost and start it again.
func (l *leftRunning) note(sessionID string) string { return l.noteOf(sessionID, true) }

// noteEnded is note for an agent that still knows the commands that run.
func (l *leftRunning) noteEnded(sessionID string) string { return l.noteOf(sessionID, false) }

func (l *leftRunning) noteOf(sessionID string, running bool) string {
	l.mu.Lock()
	defer l.mu.Unlock()
	s := l.bySession[sessionID]
	if s == nil {
		return ""
	}
	var b strings.Builder
	if running && len(s.commands) > 0 {
		b.WriteString("[Kaji: these commands from an earlier turn are still running. You cannot read or write to them any more, so look at what they do, such as files or a status command. Do not start them again while they run.]")
		for _, c := range s.commands {
			b.WriteString("\n- " + protocol.PreviewText(c.command))
		}
		b.WriteString("\n\n")
	}
	if len(s.finished) > 0 {
		b.WriteString("[Kaji: these commands, which you had left running, have ended since.]")
		for _, f := range s.finished {
			b.WriteString("\n- " + f)
		}
		b.WriteString("\n\n")
		s.finished = nil
	}
	return b.String()
}

// stop ends one command and waits until it is over.
func (l *leftRunning) stop(ctx context.Context, sessionID, id string) error {
	find := func() (*leftCommand, bool) {
		l.mu.Lock()
		defer l.mu.Unlock()
		if s := l.bySession[sessionID]; s != nil {
			for _, c := range s.commands {
				if c.id == id {
					return c, s.aloneLocked(c)
				}
			}
		}
		return nil, false
	}
	c, alone := find()
	if !alone {
		return errors.New("background work is no longer available")
	}
	c.end()
	ctx, cancel := context.WithTimeout(ctx, claudeStopTimeout)
	defer cancel()
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	for {
		if now, _ := find(); now != c {
			return nil
		}
		select {
		case <-tick.C:
		case <-ctx.Done():
			return errors.New("background task stop was not confirmed in time")
		}
	}
}

// close ends what the session, or every one for "", left running. The caller knows that it is over, so nobody is told.
func (l *leftRunning) close(sessionID string) {
	l.mu.Lock()
	var ends []func()
	for id, s := range l.bySession {
		if sessionID != "" && id != sessionID {
			continue
		}
		for _, c := range s.commands {
			ends = append(ends, c.end)
		}
		s.commands, s.reporter = nil, nil
		delete(l.bySession, id)
	}
	l.mu.Unlock()
	for _, end := range ends {
		end()
	}
}

// EndedWorkNote tells an agent which commands ended with its former process although nobody stopped them, empty for none. Without it the agent goes on waiting for a sign-in or a build that is gone.
func EndedWorkNote(commands []string) string {
	if len(commands) == 0 {
		return ""
	}
	const most = 10
	more := ""
	if len(commands) > most {
		commands, more = commands[:most], "\n- and others"
	}
	var b strings.Builder
	for _, c := range commands {
		b.WriteString("\n- " + protocol.PreviewText(c))
	}
	return "[Kaji: these commands, which you had left running in the background, ended when your process was replaced. They did not finish. Check what they got done and start again what is still needed. Do not ask for an approval again before you have checked that the last one did not go through.]" + b.String() + more + "\n\n"
}
