//go:build !js

package scripts

import (
	"io"
	"os"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// A daemon that is replaced becomes the next one: the process stays and only its program changes (see package selfupdate). So the scripts stay its children, and the next daemon needs only what the last one kept in memory about them and the pipes they write to.

// Handed is a running script on its way from one daemon to the next. Output is not redacted and must stay between daemons of one home.
type Handed struct {
	Status protocol.ScriptStatus `json:"status"`
	Config protocol.ScriptConfig `json:"config"`
	Output []byte                `json:"output,omitempty"`
	// Written is how many bytes the script wrote so far, of which Output holds the last.
	Written int64 `json:"written,omitempty"`
	// Pipe is what the script writes to. What it wrote since is still in it.
	Pipe *os.File `json:"-"`
}

// HandOver stops reading, reporting and probing the running scripts, which go on.
func (m *Manager) HandOver() {
	m.handedOver.Store(true)
	m.closeOnce.Do(func() { close(m.done) })
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, rs := range m.running {
		_ = rs.out.SetReadDeadline(time.Now())
	}
}

// Handed returns the scripts that ran at the time of HandOver. One that has ended meanwhile is among them with its exit code.
func (m *Manager) Handed() []Handed {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out []Handed
	for _, rs := range m.running {
		if closed(rs.ended) {
			continue
		}
		<-rs.read
		rs.mu.Lock()
		st := rs.status
		st.OutputTail = ""
		out = append(out, Handed{Status: st, Config: rs.config, Output: rs.output, Written: rs.written, Pipe: rs.out})
		rs.mu.Unlock()
	}
	return out
}

func closed(ch chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

// Adopt goes on with the scripts of the daemon this process was before.
func (m *Manager) Adopt(list []Handed) {
	for _, h := range list {
		st := h.Status
		scope := scopeOf(st.WorkspaceID, st.Cwd)
		key := scope + ":" + st.ScriptID
		rs := &runningScript{config: h.Config, status: st, plain: st.WorkspaceID == "", outputBuf: h.Output, output: h.Output, written: h.Written, tailDirty: true,
			out: h.Pipe, read: make(chan struct{}), exited: make(chan struct{}), stopped: make(chan struct{}), ended: make(chan struct{})}
		if st.StartedAt != nil {
			rs.startedAt = *st.StartedAt
		}
		// One that ended meanwhile is told as ended once its last output is read.
		rs.status.Running, rs.status.ExitCode = true, nil
		_ = rs.out.SetReadDeadline(time.Time{})
		m.mu.Lock()
		m.running[key] = rs
		// Peers started later must be told the port the script really has.
		if st.Port > 0 {
			m.ports[key] = st.Port
			if st.Service {
				if m.servicePlans[scope] == nil {
					m.servicePlans[scope] = make(map[string]int)
				}
				m.servicePlans[scope][st.ScriptID] = st.Port
			}
		}
		m.mu.Unlock()
		if st.Health != "" {
			m.monitorOnce.Do(func() { go m.monitor() })
		}
		go m.follow(rs, func() *int {
			if !st.Running {
				return st.ExitCode
			}
			p, err := os.FindProcess(st.PID)
			if err != nil {
				return nil
			}
			state, err := p.Wait()
			if err != nil {
				// It ended while the program of this process changed, and nobody kept its exit code.
				return nil
			}
			code := state.ExitCode()
			return &code
		})
	}
}

// follow reads what rs writes until it ends, which wait tells with the exit code if that is known.
func (m *Manager) follow(rs *runningScript, wait func() *int) {
	go func() {
		defer close(rs.read)
		_, _ = io.Copy(&scriptLogWriter{m: m, rs: rs}, rs.out)
	}()
	code := wait()
	select {
	case <-rs.read:
	case <-time.After(stopForceTimeout):
		// A detached grandchild keeps the pipe open after the script is gone.
		_ = rs.out.SetReadDeadline(time.Now())
		<-rs.read
	}
	close(rs.exited)
	rs.mu.Lock()
	rs.groupGone = !groupAlive(rs.status.PID)
	rs.status.Running, rs.status.Healthy, rs.status.Health = false, false, ""
	rs.status.ExitCode = code
	rs.status.OutputTail = m.outputTail(rs)
	st := rs.status
	rs.mu.Unlock()
	if m.handedOver.Load() {
		return
	}
	close(rs.ended)
	_ = rs.out.Close()
	m.notify(st)
	rs.watchGroup()
}
