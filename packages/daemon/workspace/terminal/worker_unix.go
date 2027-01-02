//go:build unix && !ios && !android

package terminal

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/internal/childenv"
	"github.com/yldm-ai/kaji/packages/daemon/internal/workerfiles"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	frameOutput   byte = 1
	frameInput    byte = 2
	frameResize   byte = 3
	frameKill     byte = 4
	frameExit     byte = 5
	frameSnapshot byte = 6
)

// WorkerOptions configures a detached PTY worker process.
type WorkerOptions struct {
	SocketPath string
	MetaPath   string
	Shell      string
	Args       []string
	Cwd        string
	Env        []string
	Rows       int
	Cols       int
}

type workerMeta struct {
	Info       protocol.TerminalInfo `json:"info"`
	SocketPath string                `json:"socketPath"`
	workerState
}

// workerState is what a restarted daemon needs of a detached terminal beyond its info.
type workerState struct {
	// Token authenticates the activity reports of the agent hooks in the terminal, whose environment keeps it across daemon restarts.
	Token       string `json:"token,omitempty"`
	ManualTitle bool   `json:"manualTitle,omitempty"`
	// ShellPID is the worker's shell, which the worker records once it starts; resource sampling attributes the terminal's processes from it.
	ShellPID int `json:"shellPid,omitempty"`
}

// workerMetaMu serializes metadata read-modify-writes, so a rename and a resize landing together do not drop one another's change.
var workerMetaMu sync.Mutex

// updateWorkerMeta rewrites a detached worker's metadata file with fn's changes.
func updateWorkerMeta(metaPath string, fn func(meta *workerMeta)) {
	workerMetaMu.Lock()
	defer workerMetaMu.Unlock()
	b, err := os.ReadFile(metaPath)
	if err != nil {
		return
	}
	var meta workerMeta
	if json.Unmarshal(b, &meta) != nil {
		return
	}
	fn(&meta)
	if out, err := json.Marshal(meta); err == nil {
		_ = writeFileAtomic(metaPath, out, 0o600)
	}
}

// maxFrame is the largest payload that readFrame takes.
const maxFrame = 8 << 20

func writeFrame(w io.Writer, kind byte, payload []byte) error {
	var hdr [5]byte
	hdr[0] = kind
	binary.BigEndian.PutUint32(hdr[1:5], uint32(len(payload)))
	if len(payload) == 0 {
		_, err := w.Write(hdr[:])
		return err
	}
	// Use writev on net.Conn (Unix domain socket) to coalesce header+payload into one syscall.
	bufs := net.Buffers{hdr[:], payload}
	_, err := bufs.WriteTo(w)
	return err
}

func readFrame(r io.Reader) (byte, []byte, error) {
	var hdr [5]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return 0, nil, err
	}
	kind := hdr[0]
	n := binary.BigEndian.Uint32(hdr[1:5])
	if n > maxFrame {
		return 0, nil, fmt.Errorf("worker frame too large: %d", n)
	}
	if n == 0 {
		return kind, nil, nil
	}
	buf := make([]byte, n)
	if _, err := io.ReadFull(r, buf); err != nil {
		return 0, nil, err
	}
	return kind, buf, nil
}

// workerExitGrace is how long a worker whose program ended before the daemon connected waits to hand over the output and the exit code. It outlasts the daemon's own wait for the worker, after which the daemon would start the program a second time.
const workerExitGrace = 5 * time.Second

var workerCheckInterval = workerfiles.CheckInterval

// RunWorker runs a detached PTY owner process listening on opts.SocketPath.
// The PTY and child shell survive parent daemon restarts until the shell exits, frameKill is received, or no daemon can find the worker any more (workerfiles).
func RunWorker(opts WorkerOptions) error {
	if opts.SocketPath == "" {
		return errors.New("socket path is required")
	}
	if err := os.MkdirAll(filepath.Dir(opts.SocketPath), 0o755); err != nil {
		return err
	}
	_ = os.Remove(opts.SocketPath)

	proc, err := startPTY(opts.Shell, opts.Args, opts.Cwd, opts.Env, opts.Rows, opts.Cols)
	if err != nil {
		return err
	}
	// Recorded before the socket listens, so the daemon reads it when it first connects.
	if opts.MetaPath != "" {
		updateWorkerMeta(opts.MetaPath, func(meta *workerMeta) { meta.ShellPID = proc.PID })
	}

	// Opened before a daemon can connect, after which the home may go at any time.
	files, filesErr := workerfiles.Open(opts.SocketPath, opts.MetaPath)
	if filesErr == nil {
		defer files.Close()
	}
	ln, err := workerfiles.Listen(opts.SocketPath)
	if err != nil {
		_ = proc.Kill()
		_ = proc.RW.Close()
		return err
	}
	defer func() {
		_ = ln.Close()
		_ = os.Remove(opts.SocketPath)
		if opts.MetaPath != "" {
			_ = os.Remove(opts.MetaPath)
		}
	}()

	var (
		mu         sync.Mutex
		scrollback scrollbackRing
		activeConn net.Conn
		connected  bool // a daemon has connected at least once
		writeMu    sync.Mutex
		exited     bool
		exitCode   int
	)
	handedOver := make(chan struct{}, 1) // a daemon that connected after the end was told of it
	// The worker's emulator gives a reattaching daemon the screen as it is rather than raw output cut at the scrollback bound.
	emu := newScreenEmulator(opts.Cols, opts.Rows, nil)
	if emu != nil {
		defer emu.Close()
	}

	sendToConn := func(c net.Conn, kind byte, payload []byte) {
		if c == nil {
			return
		}
		writeMu.Lock()
		_ = writeFrame(c, kind, payload)
		writeMu.Unlock()
	}

	done := make(chan struct{})

	// Read PTY output -> scrollback + current daemon connection.
	go func() {
		defer close(done)
		buf := make([]byte, 32*1024)
		for {
			n, rerr := proc.RW.Read(buf)
			if n > 0 {
				chunk := buf[:n]
				mu.Lock()
				scrollback.Write(chunk)
				if emu != nil {
					emu.Feed(chunk)
				}
				c := activeConn
				mu.Unlock()
				sendToConn(c, frameOutput, chunk)
			}
			if rerr != nil {
				break
			}
		}
		code := proc.Wait()
		mu.Lock()
		exited = true
		exitCode = code
		c, known := activeConn, connected
		mu.Unlock()
		if !known {
			select {
			case <-handedOver:
			case <-time.After(workerExitGrace):
			}
		}
		var codeBuf [4]byte
		binary.BigEndian.PutUint32(codeBuf[:], uint32(code))
		sendToConn(c, frameExit, codeBuf[:])
		mu.Lock()
		_ = ln.Close()
		mu.Unlock()
	}()

	// Accept manager attach/re-attach connections over the Unix socket.
	accept := func(ln net.Listener) {
		for {
			conn, aerr := ln.Accept()
			if aerr != nil {
				return
			}
			mu.Lock()
			if activeConn != nil {
				// This also ends a write that waits for the old daemon to read.
				_ = activeConn.Close()
				activeConn = nil
			}
			mu.Unlock()
			// Held until the snapshot is sent, so that neither newer output nor the exit code overtakes it.
			writeMu.Lock()
			mu.Lock()
			activeConn, connected = conn, true
			var snap []byte
			if emu != nil {
				snap = emu.Snapshot()
			}
			if snap == nil {
				snap = scrollback.Bytes()
			}
			isExited := exited
			code := exitCode
			mu.Unlock()

			if len(snap) > 0 {
				_ = writeFrame(conn, frameSnapshot, snap)
			}
			if isExited {
				var codeBuf [4]byte
				binary.BigEndian.PutUint32(codeBuf[:], uint32(code))
				_ = writeFrame(conn, frameExit, codeBuf[:])
			}
			writeMu.Unlock()
			if isExited {
				_ = conn.Close()
				select {
				case handedOver <- struct{}{}:
				default:
				}
				continue
			}

			go func(c net.Conn) {
				defer func() {
					_ = c.Close()
					mu.Lock()
					if activeConn == c {
						activeConn = nil
					}
					mu.Unlock()
				}()
				br := bufio.NewReaderSize(c, 32*1024)
				for {
					kind, payload, rerr := readFrame(br)
					if rerr != nil {
						return
					}
					switch kind {
					case frameInput:
						_, _ = proc.RW.Write(payload)
					case frameResize:
						if len(payload) == 4 && proc.Resize != nil {
							r := int(binary.BigEndian.Uint16(payload[0:2]))
							co := int(binary.BigEndian.Uint16(payload[2:4]))
							_ = proc.Resize(r, co)
							if emu != nil {
								mu.Lock()
								emu.Resize(co, r)
								mu.Unlock()
							}
						}
					case frameKill:
						_ = proc.Kill()
						_ = proc.RW.Close()
						return
					}
				}
			}(conn)
		}
	}
	go accept(ln)

	if filesErr == nil {
		go files.Watch(workerCheckInterval, done, func() bool {
			mu.Lock()
			defer mu.Unlock()
			return activeConn != nil
		}, func() {
			mu.Lock()
			defer mu.Unlock()
			if exited {
				return
			}
			// Its file is gone already, and closing it must not remove the next one.
			ln.SetUnlinkOnClose(false)
			_ = ln.Close()
			if next, err := workerfiles.Listen(opts.SocketPath); err == nil {
				ln = next
				go accept(next)
			}
		}, func() {
			_ = proc.Kill()
			_ = proc.RW.Close()
		})
	}

	<-done
	return nil
}

type workerClientRW struct {
	conn       net.Conn
	writeMu    sync.Mutex
	pr         *io.PipeReader
	pw         *io.PipeWriter
	exitCh     chan int
	exitOnce   sync.Once
	closeOnce  sync.Once
	metaPath   string
	socketPath string
}

func dialWorkerProcess(socketPath, metaPath, shell string) (*ptyProcess, error) {
	conn, err := net.DialTimeout("unix", socketPath, 2*time.Second)
	if err != nil {
		return nil, err
	}
	pr, pw := io.Pipe()
	wc := &workerClientRW{
		conn:       conn,
		pr:         pr,
		pw:         pw,
		exitCh:     make(chan int, 1),
		metaPath:   metaPath,
		socketPath: socketPath,
	}

	go func() {
		// A connection that ends without an exit code, because the worker died, says nothing about how the program ended: like for a program that a signal ended, that is -1.
		defer wc.finishExit(-1)
		defer pw.Close()
		br := bufio.NewReaderSize(conn, 32*1024)
		for {
			kind, payload, rerr := readFrame(br)
			if rerr != nil {
				return
			}
			switch kind {
			case frameSnapshot, frameOutput:
				if len(payload) > 0 {
					if _, werr := pw.Write(payload); werr != nil {
						return
					}
				}
			case frameExit:
				code := 0
				if len(payload) == 4 {
					code = int(int32(binary.BigEndian.Uint32(payload)))
				}
				wc.finishExit(code)
				return
			}
		}
	}()

	return &ptyProcess{
		Shell:    shell,
		RW:       wc,
		MetaPath: metaPath,
		PID:      workerShellPID(metaPath),
		Resize: func(rows, cols int) error {
			if rows <= 0 || cols <= 0 {
				return nil
			}
			var b [4]byte
			binary.BigEndian.PutUint16(b[0:2], uint16(rows))
			binary.BigEndian.PutUint16(b[2:4], uint16(cols))
			wc.writeMu.Lock()
			defer wc.writeMu.Unlock()
			return writeFrame(wc.conn, frameResize, b[:])
		},
		Wait: func() int {
			return <-wc.exitCh
		},
		Kill: func() error {
			wc.writeMu.Lock()
			_ = writeFrame(wc.conn, frameKill, nil)
			wc.writeMu.Unlock()
			_ = wc.Close()
			if metaPath != "" {
				_ = os.Remove(metaPath)
			}
			return nil
		},
		Detach: func() error {
			// Close the Unix socket without sending frameKill so the detached worker keeps running.
			return wc.Close()
		},
	}, nil
}

func (wc *workerClientRW) finishExit(code int) {
	wc.exitOnce.Do(func() {
		wc.exitCh <- code
		close(wc.exitCh)
	})
}

func (wc *workerClientRW) Read(p []byte) (int, error) { return wc.pr.Read(p) }

func (wc *workerClientRW) Write(p []byte) (int, error) {
	wc.writeMu.Lock()
	defer wc.writeMu.Unlock()
	// A worker takes a frame that is too large for a broken connection.
	written := 0
	for written < len(p) {
		part := p[written:min(written+maxFrame, len(p))]
		if err := writeFrame(wc.conn, frameInput, part); err != nil {
			return written, err
		}
		written += len(part)
	}
	return written, nil
}

func (wc *workerClientRW) Close() error {
	wc.closeOnce.Do(func() {
		_ = wc.conn.Close()
		_ = wc.pr.Close()
		_ = wc.pw.Close()
	})
	return nil
}

func spawnDetachedWorker(workerBin string, workerBaseArgs []string, stateDir string, info protocol.TerminalInfo, args, env []string, state workerState) (*ptyProcess, error) {
	termDir := filepath.Join(stateDir, "terminals")
	if err := os.MkdirAll(termDir, 0o755); err != nil {
		return nil, err
	}
	sockPath := filepath.Join(termDir, info.ID+".sock")
	// Unix domain sockets are limited to ~104 bytes on macOS / 108 bytes on Linux.
	if len(sockPath) > 92 {
		sockPath = filepath.Join("/tmp", "kaji-"+info.ID+".sock")
	}
	metaPath := filepath.Join(termDir, info.ID+".json")

	meta := workerMeta{Info: info, SocketPath: sockPath, workerState: state}
	if b, err := json.Marshal(meta); err == nil {
		_ = os.WriteFile(metaPath, b, 0o600)
	}

	cmdArgs := append([]string(nil), workerBaseArgs...)
	cmdArgs = append(cmdArgs,
		"--socket", sockPath,
		"--meta", metaPath,
		"--cwd", info.Cwd,
		"--rows", strconv.Itoa(info.Rows),
		"--cols", strconv.Itoa(info.Cols),
	)
	if info.Shell != "" {
		cmdArgs = append(cmdArgs, "--shell", info.Shell)
	}
	for _, a := range args {
		cmdArgs = append(cmdArgs, "--arg", a)
	}
	cmd := exec.Command(workerBin, cmdArgs...)
	cmd.Dir = info.Cwd
	cmd.Env = append(childenv.Environ(), env...)
	// Detach into its own POSIX session so parent daemon shutdown/restart does not kill the PTY.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		_ = os.Remove(metaPath)
		return nil, err
	}
	// Reap child asynchronously if it exits while we're alive, never blocking Create.
	exited := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(exited)
	}()

	// A busy machine can delay both the worker and this goroutine. Try the socket after every wake, even the last one, before giving up on a shell that may already be running. Leave time for the reply within the desktop's ten-second request.
	deadline := time.Now().Add(8 * time.Second)
	for {
		proc, err := dialWorkerProcess(sockPath, metaPath, info.Shell)
		if err == nil {
			return proc, nil
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			_ = cmd.Process.Kill()
			<-exited
			_ = os.Remove(metaPath)
			_ = os.Remove(sockPath)
			return nil, fmt.Errorf("timed out waiting for detached PTY worker socket: %w", err)
		}
		select {
		case <-exited:
			_ = os.Remove(metaPath)
			_ = os.Remove(sockPath)
			return nil, fmt.Errorf("the detached PTY worker ended before it could be reached: %s", cmd.ProcessState)
		case <-time.After(min(remaining, 25*time.Millisecond)):
		}
	}
}

// RestoreDetached scans stateDir/terminals for surviving detached PTY workers
// from a previous daemon run and seamlessly re-attaches them with scrollback intact.
func (m *Manager) RestoreDetached() int {
	m.mu.RLock()
	stateDir := m.stateDir
	m.mu.RUnlock()
	if stateDir == "" {
		return 0
	}
	termDir := filepath.Join(stateDir, "terminals")
	entries, err := os.ReadDir(termDir)
	if err != nil {
		return 0
	}
	restored := 0
	for _, e := range entries {
		if e.IsDir() || filepath.Ext(e.Name()) != ".json" {
			continue
		}
		metaPath := filepath.Join(termDir, e.Name())
		b, err := os.ReadFile(metaPath)
		if err != nil {
			continue
		}
		var meta workerMeta
		if json.Unmarshal(b, &meta) != nil || meta.Info.ID == "" || meta.SocketPath == "" {
			_ = os.Remove(metaPath)
			continue
		}
		proc, err := dialWorkerProcess(meta.SocketPath, metaPath, meta.Info.Shell)
		if err != nil && !errors.Is(err, syscall.ECONNREFUSED) && !errors.Is(err, os.ErrNotExist) {
			// The worker may be alive, and without its files nobody would find it again.
			m.log.Warn("a detached terminal was not taken up again", "terminal", meta.Info.ID, "error", err)
			continue
		}
		if err != nil {
			// Worker no longer alive: clean up stale metadata and socket.
			_ = os.Remove(metaPath)
			_ = os.Remove(meta.SocketPath)
			continue
		}
		m.mu.Lock()
		if _, exists := m.sessions[meta.Info.ID]; exists {
			m.mu.Unlock()
			if proc.Detach != nil {
				_ = proc.Detach()
			}
			continue
		}
		info := meta.Info
		if info.Slot, err = m.takeSlotLocked(info.Slot); err != nil {
			m.mu.Unlock()
			if proc.Detach != nil {
				_ = proc.Detach()
			}
			continue
		}
		info.Active = true
		info.Activity = nil
		info.Busy = false
		info.CommandRunning = false
		info.Named = meta.ManualTitle
		s := m.newSession(info, proc, meta.Token)
		m.sessions[info.ID] = s
		if m.slots[info.Slot] == nil {
			m.slotCount++
		}
		m.slots[info.Slot] = s
		m.mu.Unlock()

		go m.readLoop(s)
		if m.onUpdate != nil {
			m.onUpdate(info)
		}
		restored++
	}
	return restored
}

// workerShellPID reads the shell PID a detached worker recorded in its metadata; 0 when it has not.
func workerShellPID(metaPath string) int {
	b, err := os.ReadFile(metaPath)
	if err != nil {
		return 0
	}
	var meta workerMeta
	if json.Unmarshal(b, &meta) != nil {
		return 0
	}
	return meta.ShellPID
}
