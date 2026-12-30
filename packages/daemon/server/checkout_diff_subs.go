//go:build !js

package server

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"hash"
	"maps"
	"path/filepath"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/daemon/repo/git"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// diffFallbackInterval recomputes subscribed diffs even without a file event, because fsnotify watches only workspace roots and .git, not nested directories (Paseo's checkout-diff-manager keeps a fallback refresh for the same reason).
const diffFallbackInterval = 15 * time.Second

// checkoutDiffSub is one client's live diff subscription.
type checkoutDiffSub struct {
	id      string
	client  *wsClient
	root    string
	req     protocol.CheckoutDiffSubscribeRequest
	lastSig [sha256.Size]byte
	running bool
	// missed says that the checkout changed while running, so the diff being computed may lack the change.
	missed bool
}

// checkoutDiffSubs tracks live diff subscriptions. Its zero value is ready to use.
type checkoutDiffSubs struct {
	mu      sync.Mutex
	byID    map[string]*checkoutDiffSub
	ticking bool
}

type diffRequestKey struct {
	cwd              string
	mode             protocol.CheckoutDiffMode
	baseRef          string
	ignoreWhitespace bool
	fromRef          string
	toRef            string
}

func diffKeyFor(req protocol.CheckoutDiffSubscribeRequest) diffRequestKey {
	return diffRequestKey{
		cwd:              req.Cwd,
		mode:             req.Mode,
		baseRef:          req.BaseRef,
		ignoreWhitespace: req.IgnoreWhitespace,
		fromRef:          req.FromRef,
		toRef:            req.ToRef,
	}
}

type diffHashScratch struct {
	h   hash.Hash
	buf [4096]byte
	sum [sha256.Size]byte
	len int
}

var diffHashPool = sync.Pool{
	New: func() any {
		return &diffHashScratch{h: sha256.New()}
	},
}

func (s *diffHashScratch) flush() {
	if s.len > 0 {
		_, _ = s.h.Write(s.buf[:s.len])
		s.len = 0
	}
}

func (s *diffHashScratch) writeByte(b byte) {
	if s.len == len(s.buf) {
		s.flush()
	}
	s.buf[s.len] = b
	s.len++
}

func (s *diffHashScratch) writeBool(v bool) {
	if v {
		s.writeByte(1)
	} else {
		s.writeByte(0)
	}
}

func (s *diffHashScratch) writeUint64(v uint64) {
	if s.len+8 > len(s.buf) {
		s.flush()
	}
	binary.LittleEndian.PutUint64(s.buf[s.len:], v)
	s.len += 8
}

func (s *diffHashScratch) writeString(str string) {
	s.writeUint64(uint64(len(str)))
	for len(str) > 0 {
		if s.len == len(s.buf) {
			s.flush()
		}
		n := copy(s.buf[s.len:], str)
		s.len += n
		str = str[n:]
	}
}

func diffSignature(resp protocol.CheckoutDiffResponse) [sha256.Size]byte {
	s := diffHashPool.Get().(*diffHashScratch)
	s.h.Reset()
	s.len = 0

	s.writeString(resp.Cwd)
	s.writeString(string(resp.Mode))
	s.writeBool(resp.Truncated)
	s.writeString(resp.Problem)
	if resp.Files == nil {
		s.writeByte(0)
	} else {
		s.writeByte(1)
		s.writeUint64(uint64(len(resp.Files)))
		for i := range resp.Files {
			f := &resp.Files[i]
			s.writeString(f.Path)
			s.writeString(f.OldPath)
			s.writeString(f.Status)
			var flags byte
			if f.Staged {
				flags |= 1 << 0
			}
			if f.Binary {
				flags |= 1 << 1
			}
			if f.TooLarge {
				flags |= 1 << 2
			}
			if f.Generated {
				flags |= 1 << 3
			}
			if f.Deferred {
				flags |= 1 << 4
			}
			s.writeByte(flags)
			s.writeUint64(uint64(f.Additions))
			s.writeUint64(uint64(f.Deletions))
			s.writeString(f.OldContent)
			s.writeString(f.NewContent)
			s.writeString(f.Patch)
			s.writeString(f.GeneratedReason)
			s.writeString(f.OldBlob)
			s.writeString(f.NewBlob)
		}
	}
	if resp.Error == nil {
		s.writeByte(0)
	} else {
		s.writeByte(1)
		e := resp.Error
		s.writeString(string(e.Code))
		s.writeString(e.Message)
		s.writeString(string(e.Operation))
		s.writeString(e.Output)
		s.writeBool(e.OutputTruncated)
		s.writeUint64(uint64(len(e.ConflictFiles)))
		for _, cf := range e.ConflictFiles {
			s.writeString(cf)
		}
	}
	s.flush()
	s.h.Sum(s.sum[:0])
	sum := s.sum
	diffHashPool.Put(s)
	return sum
}

func absRoot(cwd string) string {
	if abs, err := filepath.Abs(cwd); err == nil {
		return filepath.Clean(abs)
	}
	return filepath.Clean(cwd)
}

func (d *Daemon) computeSubscribedDiff(ctx context.Context, req protocol.CheckoutDiffSubscribeRequest) (protocol.CheckoutDiffResponse, error) {
	return d.git.DiffWithOptions(ctx, req.Cwd, git.DiffOptions{Mode: req.Mode, BaseRef: req.BaseRef, IgnoreWhitespace: req.IgnoreWhitespace, FromRef: req.FromRef, ToRef: req.ToRef})
}

// answer is what the subscriber is sent of its diff.
func (s *checkoutDiffSub) answer(diff protocol.CheckoutDiffResponse) protocol.CheckoutDiffResponse {
	if s.req.ChangesOnly {
		diff.Files = nil
	}
	return diff
}

// settleLocked ends a computation of the diff and reports whether the checkout changed meanwhile.
func (s *checkoutDiffSub) settleLocked() (missed bool) {
	missed, s.running, s.missed = s.missed, false, false
	return missed
}

// subscribeCheckoutDiff registers a subscription, returns the initial diff, and starts watching its checkout.
func (d *Daemon) subscribeCheckoutDiff(ctx context.Context, client *wsClient, req protocol.CheckoutDiffSubscribeRequest) (protocol.CheckoutDiffSubscribeResponse, error) {
	if req.Cwd == "" {
		return protocol.CheckoutDiffSubscribeResponse{}, errors.New("cwd is required")
	}
	if req.SubscriptionID == "" {
		req.SubscriptionID = "diff-" + uuid.NewString()[:8]
	}
	reg := &d.diffSubs
	reg.mu.Lock()
	if reg.byID == nil {
		reg.byID = make(map[string]*checkoutDiffSub)
	}
	if s, ok := reg.byID[req.SubscriptionID]; ok && s.client != client {
		reg.mu.Unlock()
		return protocol.CheckoutDiffSubscribeResponse{}, errors.New("subscription id is in use")
	}
	count := 0
	for _, s := range reg.byID {
		if s.client == client && s.id != req.SubscriptionID {
			count++
		}
	}
	reg.mu.Unlock()
	if count >= protocol.MaxCheckoutDiffSubscriptionsPerClient {
		return protocol.CheckoutDiffSubscribeResponse{}, errors.New("too many diff subscriptions")
	}

	// Registered before the diff is read, so a change meanwhile counts as missed.
	sub := &checkoutDiffSub{id: req.SubscriptionID, client: client, root: absRoot(req.Cwd), req: req, running: true}
	reg.mu.Lock()
	reg.byID[sub.id] = sub
	startTicker := !reg.ticking
	reg.ticking = true
	reg.mu.Unlock()
	if startTicker {
		go d.runDiffFallbackRefresh()
	}
	if d.watcher != nil {
		d.watcher.Watch(req.Cwd)
	}
	diff, err := d.computeSubscribedDiff(ctx, req)
	reg.mu.Lock()
	if err != nil {
		if reg.byID[sub.id] == sub {
			delete(reg.byID, sub.id)
		}
		reg.mu.Unlock()
		return protocol.CheckoutDiffSubscribeResponse{}, err
	}
	sub.lastSig = diffSignature(diff)
	missed := sub.settleLocked()
	reg.mu.Unlock()
	if missed {
		go d.refreshCheckoutDiffs(sub.root)
	}
	return protocol.CheckoutDiffSubscribeResponse{SubscriptionID: sub.id, Diff: sub.answer(diff)}, nil
}

func (d *Daemon) unsubscribeCheckoutDiff(client *wsClient, id string) bool {
	reg := &d.diffSubs
	reg.mu.Lock()
	defer reg.mu.Unlock()
	if s, ok := reg.byID[id]; ok && s.client == client {
		delete(reg.byID, id)
		return true
	}
	return false
}

// dropCheckoutDiffs ends every subscription of client.
func (d *Daemon) dropCheckoutDiffs(client *wsClient) {
	reg := &d.diffSubs
	reg.mu.Lock()
	defer reg.mu.Unlock()
	maps.DeleteFunc(reg.byID, func(_ string, s *checkoutDiffSub) bool { return s.client == client })
}

// refreshCheckoutDiffs recomputes the subscriptions whose checkout is root (all of them when root is empty) and pushes the ones that changed. Subscriptions of closed clients are dropped.
func (d *Daemon) refreshCheckoutDiffs(root string) {
	reg := &d.diffSubs
	reg.mu.Lock()
	var due []*checkoutDiffSub
	for id, s := range reg.byID {
		s.client.mu.Lock()
		closed := s.client.closed
		s.client.mu.Unlock()
		if closed {
			delete(reg.byID, id)
			continue
		}
		if root != "" && s.root != root {
			continue
		}
		if s.running {
			s.missed = s.missed || root != ""
			continue
		}
		s.running = true
		due = append(due, s)
	}
	reg.mu.Unlock()

	// Group identical diff requests so N clients watching the same checkout compute git diff and its hash once.
	type diffResult struct {
		diff protocol.CheckoutDiffResponse
		sig  [sha256.Size]byte
		err  error
	}
	computed := make(map[diffRequestKey]diffResult, len(due))
	missed := make(map[string]struct{})
	for _, s := range due {
		key := diffKeyFor(s.req)
		res, ok := computed[key]
		if !ok {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			diff, err := d.computeSubscribedDiff(ctx, s.req)
			cancel()
			res = diffResult{diff: diff, err: err}
			if err == nil {
				res.sig = diffSignature(diff)
			}
			computed[key] = res
		}
		reg.mu.Lock()
		if s.settleLocked() {
			missed[s.root] = struct{}{}
		}
		live := reg.byID[s.id] == s
		changed := false
		if res.err == nil && live && res.sig != s.lastSig {
			s.lastSig = res.sig
			changed = true
		}
		reg.mu.Unlock()
		if changed {
			d.sendSessionReply(s.client, protocol.MsgCheckoutDiffUpdateEvent, "", protocol.CheckoutDiffUpdate{SubscriptionID: s.id, Diff: s.answer(res.diff)}, nil)
		}
	}
	for r := range missed {
		go d.refreshCheckoutDiffs(r)
	}
}

// runDiffFallbackRefresh refreshes every subscription periodically and exits once none remain.
func (d *Daemon) runDiffFallbackRefresh() {
	t := time.NewTicker(diffFallbackInterval)
	defer t.Stop()
	for range t.C {
		d.mu.RLock()
		closed := d.closed
		d.mu.RUnlock()
		if !closed {
			d.refreshCheckoutDiffs("")
		}
		reg := &d.diffSubs
		reg.mu.Lock()
		empty := closed || len(reg.byID) == 0
		if empty {
			reg.ticking = false
		}
		reg.mu.Unlock()
		if empty {
			return
		}
	}
}
