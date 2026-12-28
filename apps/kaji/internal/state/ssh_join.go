package state

import (
	"context"
	"errors"
	"runtime"
	"time"

	"github.com/yldm-ai/kaji/packages/sshtunnel"
)

// sshJoinTimeout bounds one step of the add dialog, such as signing in through a jump host.
const sshJoinTimeout = time.Minute

// SSHJoin is the first connection to the SSH host the add dialog has saved. It outlives the dials in the background, which go on after one has failed.
type SSHJoin struct {
	HostID     string
	Name       string
	Connecting bool
	Connected  bool
	// ErrCode is the typed failure (sshtunnel.BootstrapErrorCode), Help what brings the host back when ErrCode does not tell, and Err what ssh or the daemon said.
	ErrCode string
	Help    string
	Err     string
	// PasswordRefused is on when the daemon answered and does not take the password.
	PasswordRefused bool
	// HostKey is the key of the host, or of a jump host before it, that this computer does not know: the user decides whether to trust it.
	HostKey sshtunnel.HostKey
	// SignInRefused is on when the host does not take the SSH password.
	SignInRefused bool
	// Command lets ssh sign in to a host that refused it: it installs the public key of this computer there, or makes one first when KeyMissing is on.
	Command    string
	KeyMissing bool
}

// Failed reports a connection that did not come about.
func (j SSHJoin) Failed() bool { return j.HostID != "" && !j.Connecting && !j.Connected }

// AsksHostKey reports a host whose key the user has to look at first.
func (j SSHJoin) AsksHostKey() bool { return j.HostKey != sshtunnel.HostKey{} }

// CanSignIn reports a host that did not take the keys of this computer. Its SSH password brings one there.
func (j SSHJoin) CanSignIn() bool { return j.ErrCode == string(sshtunnel.ErrAuthFailed) }

// NeedsInstall reports a host that ssh reaches and that does not run Kaji.
func (j SSHJoin) NeedsInstall() bool {
	return j.ErrCode == string(sshtunnel.ErrDaemonNotRunning)
}

// JoinSSHHost is AddSSHHost for the add dialog, which stays open until the host has answered: SSHSetup.Join follows the connection.
func (s *AppState) JoinSSHHost(name, target string, sshPort, daemonPort int, password string) error {
	if err := s.AddSSHHost(name, target, sshPort, daemonPort, password); err != nil {
		return err
	}
	s.ResetSSHSetup()
	host := s.dialed.GetUntracked()
	s.SSHSetup.Join.Set(SSHJoin{HostID: host.ID, Name: host.Name, Connecting: true})
	return nil
}

// sshJoinDialing follows a dial that the user or a finished setup asked for.
func (s *AppState) sshJoinDialing(hostID string) {
	if j := s.SSHSetup.Join.GetUntracked(); j.HostID != "" && j.HostID == hostID {
		s.SSHSetup.Join.Set(SSHJoin{HostID: j.HostID, Name: j.Name, Connecting: true})
	}
}

// leaveSSHJoin stops waiting for the current host as the app leaves it for another one: its dial ends without an answer.
func (s *AppState) leaveSSHJoin() {
	if j := s.SSHSetup.Join.GetUntracked(); j.HostID != "" && j.HostID == s.ActiveHostID.GetUntracked() {
		s.SSHSetup.Join.Set(SSHJoin{})
	}
}

// sshJoinFailed follows a dial of host that failed with err; cause carries ssh's own words when it has any, and help what brings the host back.
func (s *AppState) sshJoinFailed(host HostEntry, help string, err, cause error) {
	j := s.SSHSetup.Join.GetUntracked()
	if j.HostID == "" || j.HostID != host.ID {
		return
	}
	next := SSHJoin{HostID: j.HostID, Name: j.Name, Help: help, Err: dialReason(cause), PasswordRefused: helloRefused(err)}
	code, ok := sshtunnel.ClassifySSHFailure(cause.Error())
	if !ok && errors.Is(cause, context.DeadlineExceeded) {
		// ssh waits as long as the app does for a host that says nothing at all.
		code = sshtunnel.ErrUnreachable
	}
	if code == sshtunnel.ErrHostKeyUnverified && !s.SSHSetup.Run.GetUntracked().Running {
		s.askSSHHostKey(host, sshtunnel.HostKey{}, next)
		return
	}
	s.SSHSetup.Join.Set(next.failedWith(host, code))
}

// failedWith adds to j what the user can do about code.
func (j SSHJoin) failedWith(host HostEntry, code sshtunnel.BootstrapErrorCode) SSHJoin {
	j.ErrCode = string(code)
	// Windows has no ssh-copy-id.
	if code == sshtunnel.ErrAuthFailed && runtime.GOOS != "windows" {
		key := sshtunnel.UserPublicKey()
		if j.KeyMissing = key == ""; j.KeyMissing {
			j.Command = sshtunnel.KeygenCommand
		} else if command, err := sshtunnel.CopyIDCommand(host.sshTarget(), key); err == nil {
			j.Command = command
		}
	}
	return j
}

// sshJoinWork runs work for the host the add dialog waits for, and then done, unless the dialog has left it meanwhile.
func (s *AppState) sshJoinWork(hostID string, work func(context.Context), done func()) {
	st := s.SSHSetup
	j := st.Join.GetUntracked()
	st.Join.Set(SSHJoin{HostID: j.HostID, Name: j.Name, Connecting: true})
	if st.cancel != nil {
		st.cancel()
	}
	ctx, cancel := context.WithTimeout(context.Background(), sshJoinTimeout)
	st.cancel = cancel
	st.gen++
	gen := st.gen
	go func() {
		defer cancel()
		work(ctx)
		s.Scope.Post(func() {
			if st.gen == gen && st.Join.GetUntracked().HostID == hostID {
				st.cancel = nil
				done()
			}
		})
	}()
}

// sshJoinRefused follows a step of the dialog that failed with err.
func (s *AppState) sshJoinRefused(host HostEntry, err error) SSHJoin {
	j := s.SSHSetup.Join.GetUntracked()
	next := SSHJoin{HostID: j.HostID, Name: j.Name, Err: err.Error()}
	var be *sshtunnel.BootstrapError
	if errors.As(err, &be) {
		next.Err = be.Detail
		return next.failedWith(host, be.Code)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return next.failedWith(host, sshtunnel.ErrUnreachable)
	}
	return next
}

// askSSHHostKey asks the user about the next host key on the way to host that this computer does not know, after trusted, which ssh then remembers. When there is none left it connects; failed is what to show when there was none to begin with.
func (s *AppState) askSSHHostKey(host HostEntry, trusted sshtunnel.HostKey, failed SSHJoin) {
	var unknown sshtunnel.HostKey
	var err error
	s.sshJoinWork(host.ID, func(ctx context.Context) {
		unknown, err = unknownSSHHostKey(ctx, host.sshTarget(), trusted)
	}, func() {
		switch {
		case err != nil:
			s.SSHSetup.Join.Set(s.sshJoinRefused(host, err))
		case unknown != sshtunnel.HostKey{}:
			s.SSHSetup.Join.Set(SSHJoin{HostID: failed.HostID, Name: failed.Name, HostKey: unknown})
		case trusted == sshtunnel.HostKey{}:
			s.SSHSetup.Join.Set(failed.failedWith(host, sshtunnel.ErrHostKeyUnverified))
		default:
			s.reconnectSSHTarget(host.sshTarget())
		}
	})
}

// TrustSSHHostKey takes the key that the add dialog shows, and goes on connecting.
func (s *AppState) TrustSSHHostKey() {
	j := s.SSHSetup.Join.GetUntracked()
	if host, ok := s.savedHost(j.HostID); ok && j.AsksHostKey() {
		s.askSSHHostKey(host, j.HostKey, SSHJoin{HostID: j.HostID, Name: j.Name})
	}
}

// SignInSSHHost signs in to the host of the add dialog once with its SSH password, which installs the public key of this computer there, and connects. The password is kept nowhere.
func (s *AppState) SignInSSHHost(password string) {
	j := s.SSHSetup.Join.GetUntracked()
	host, ok := s.savedHost(j.HostID)
	if !ok || !j.CanSignIn() || password == "" {
		return
	}
	var err error
	s.sshJoinWork(host.ID, func(ctx context.Context) {
		err = signInSSHOnce(ctx, host.sshTarget(), password)
	}, func() {
		if err != nil {
			next := s.sshJoinRefused(host, err)
			next.SignInRefused = next.CanSignIn()
			s.SSHSetup.Join.Set(next)
			return
		}
		s.reconnectSSHTarget(host.sshTarget())
	})
}

// sshJoinConnected follows a dial that reached its host.
func (s *AppState) sshJoinConnected(hostID string) {
	if j := s.SSHSetup.Join.GetUntracked(); j.HostID != "" && j.HostID == hostID {
		s.SSHSetup.Join.Set(SSHJoin{HostID: j.HostID, Name: j.Name, Connected: true})
		s.finishSSHJoin()
	}
}

// finishSSHJoin closes the add dialog once its host is connected. A retry in the background can connect while the setup is still at work; closing would cancel it, and a setup that failed keeps its reason on screen.
func (s *AppState) finishSSHJoin() {
	run := s.SSHSetup.Run.GetUntracked()
	if !s.SSHSetup.Join.GetUntracked().Connected || run.Running || run.Err != "" {
		return
	}
	s.ResetSSHSetup()
	s.AddHostOpen.Set(false)
}
