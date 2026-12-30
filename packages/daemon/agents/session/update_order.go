//go:build !js

package session

import "sync"

// updateOrder sends what the listeners hear about a session one after the other and in the order of its saves. A session is saved and changed under its lock but announced after it, so of two changes made at the same moment the older one could be announced last and stay with everybody who listens: the clients, the hosts linked to this daemon and the daemon's own services. No lock is held while a listener runs, so a listener may change the session itself.
type updateOrder struct {
	mu       sync.Mutex
	sessions map[string]*sessionUpdates
}

type sessionUpdates struct {
	waiting []func()
	head    int
	// sending is set while one goroutine works off waiting. What others announce meanwhile is sent by it.
	sending bool
	// newest is the highest Sequence announced. A change that is not saved, such as what a session is doing, keeps the number of the last save.
	newest int64
	// deleted is set once the deletion was announced. Nothing follows it.
	deleted bool
}

func (o *updateOrder) of(id string) *sessionUpdates {
	u := o.sessions[id]
	if u == nil {
		if o.sessions == nil {
			o.sessions = make(map[string]*sessionUpdates)
		}
		u = &sessionUpdates{}
		o.sessions[id] = u
	}
	return u
}

// update sends the record of session id with number sequence, unless a later save was announced already, which carries this change too.
func (o *updateOrder) update(id string, sequence int64, send func()) {
	o.mu.Lock()
	defer o.mu.Unlock()
	u := o.of(id)
	if u.deleted || sequence < u.newest {
		return
	}
	u.newest = sequence
	o.sendLocked(u, send)
}

// remove sends the deletion of session id as the last thing about it.
func (o *updateOrder) remove(id string, send func()) {
	o.mu.Lock()
	defer o.mu.Unlock()
	u := o.of(id)
	u.deleted = true
	o.sendLocked(u, send)
}

// created lets a session take the ID of a deleted one, as another try to create it does.
func (o *updateOrder) created(id string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if u := o.sessions[id]; u != nil {
		u.deleted = false
	}
}

// sendLocked adds send to what waits and works that off, unless another goroutine does. The caller holds o.mu, which is free while a listener runs.
func (o *updateOrder) sendLocked(u *sessionUpdates, send func()) {
	if u.sending {
		u.waiting = append(u.waiting, send)
		return
	}
	u.sending = true
	defer func() {
		u.sending = false
		if u.head >= len(u.waiting) {
			u.head = 0
			if cap(u.waiting) > 16 {
				u.waiting = nil
			} else {
				u.waiting = u.waiting[:0]
			}
		}
	}()
	if u.head < len(u.waiting) {
		// A listener that panicked left these, which are older than send.
		u.waiting = append(u.waiting, send)
	} else {
		o.unlocked(send)
	}
	for u.head < len(u.waiting) {
		next := u.waiting[u.head]
		u.waiting[u.head] = nil
		u.head++
		o.unlocked(next)
	}
}

func (o *updateOrder) unlocked(fn func()) {
	o.mu.Unlock()
	defer o.mu.Lock()
	fn()
}
