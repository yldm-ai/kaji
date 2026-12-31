//go:build !js

package bots

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/yldm-ai/kaji/packages/daemon/automation/chatapp"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// chatScanKept is how long the end of a scan can still be asked for, by a client that was away while the user confirmed.
const chatScanKept = 10 * time.Minute

// chatScans are the apps that wait for their user to confirm them.
type chatScans struct {
	mu   sync.Mutex
	byID map[string]*chatScan
}

var errScanOver = errors.New("this QR code is no longer in use: get a new one")

type chatScan struct {
	botID  string
	cancel context.CancelFunc
	// done is closed when conn or err is set.
	done chan struct{}
	conn protocol.BotConnector
	err  error
}

func (c *chatScans) forget(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.byID, id)
}

// StartConnectorScan has Feishu or Lark make an app for the bot of conn and returns the page on which the user confirms it. The connector is saved as soon as that happened, whether or not a client still waits for it.
func (s *Service) StartConnectorScan(ctx context.Context, conn protocol.BotConnector) (protocol.BotConnectorScanStartResponse, error) {
	var out protocol.BotConnectorScanStartResponse
	b, err := s.GetBot(conn.BotID)
	if err != nil {
		return out, err
	}
	conn.ID, conn.BotID = "", b.ID
	running, cancel := context.WithCancel(context.Background())
	id, scan := uuid.NewString(), &chatScan{botID: b.ID, cancel: cancel, done: make(chan struct{})}
	pages := make(chan protocol.BotConnectorScanStartResponse, 1)
	go func() {
		select {
		case <-s.stopCh:
			cancel()
		case <-running.Done():
		}
	}()
	go func() {
		defer cancel()
		defer close(scan.done)
		app, err := chatapp.RegisterFeishu(running, b.Name, s.deps.ChatServer, func(page string, valid time.Duration) {
			pages <- protocol.BotConnectorScanStartResponse{ID: id, URL: page, ExpiresIn: int(valid.Seconds())}
		})
		if err == nil {
			err = running.Err()
		}
		if err == nil {
			conn.Kind, conn.AppID, conn.SigningSecret = protocol.BotConnectorFeishu, app.ID, app.Secret
			if app.Lark {
				conn.Kind = protocol.BotConnectorLark
			}
			scan.conn, err = s.UpsertConnector(conn)
		}
		scan.err = err
		time.AfterFunc(chatScanKept, func() { s.scans.forget(id) })
	}()
	select {
	case out = <-pages:
	case <-scan.done:
		return out, scan.err
	case <-ctx.Done():
		cancel()
		return out, ctx.Err()
	}
	s.scans.mu.Lock()
	defer s.scans.mu.Unlock()
	if s.scans.byID == nil {
		s.scans.byID = map[string]*chatScan{}
	}
	// A new code replaces the one that was shown for the bot before.
	for _, other := range s.scans.byID {
		if other.botID == b.ID {
			other.cancel()
		}
	}
	s.scans.byID[id] = scan
	return out, nil
}

// FinishConnectorScan waits for the end of a scan. The scan goes on when ctx ends first.
func (s *Service) FinishConnectorScan(ctx context.Context, req protocol.BotConnectorScanFinishRequest) (protocol.BotConnectorScanFinishResponse, error) {
	var out protocol.BotConnectorScanFinishResponse
	s.scans.mu.Lock()
	scan := s.scans.byID[req.ID]
	s.scans.mu.Unlock()
	if scan == nil {
		return out, errScanOver
	}
	if req.Cancel {
		scan.cancel()
		s.scans.forget(req.ID)
		return out, nil
	}
	select {
	case <-scan.done:
	case <-ctx.Done():
		return out, ctx.Err()
	}
	switch {
	case scan.err == nil:
		out.Connector = &scan.conn
	case errors.Is(scan.err, chatapp.ErrAppDenied):
		out.Problem = protocol.BotConnectorScanDenied
	case errors.Is(scan.err, chatapp.ErrAppExpired):
		out.Problem = protocol.BotConnectorScanExpired
	case errors.Is(scan.err, context.Canceled):
		return out, errScanOver
	default:
		return out, scan.err
	}
	return out, nil
}
