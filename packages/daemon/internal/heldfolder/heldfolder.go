//go:build !js

// Package heldfolder tells a folder that can be read from one whose reads never return.
//
// macOS asks the user before a program may open Documents, Desktop, Downloads, iCloud Drive or another disk, and the open does not return until somebody answers. On a Mac that is used from a phone nobody sees that question. A disk of the network that went away behaves alike on any system.
package heldfolder

import (
	"context"
	"fmt"
	"os"
	"sync"
	"time"
)

// fresh is how long an answer counts. A disk can go away, and asking again costs far less than starting a process in the folder.
const fresh = 10 * time.Second

// Error says that the reads of Dir do not return.
type Error struct{ Dir string }

func (e *Error) Error() string {
	return fmt.Sprintf("the folder %s cannot be opened: the computer has not answered yet, which on a Mac mostly means that it asks on its screen whether Kaji may use the folder", e.Dir)
}

// probe is one read of a folder that everybody who asks about it waits for.
type probe struct {
	started  time.Time
	answered chan struct{}
	// ended is when the read returned, whatever it returned; zero until then.
	ended time.Time
}

type folders struct {
	mu     sync.Mutex
	probes map[string]*probe
	held   map[string]chan struct{}
}

var all = folders{probes: map[string]*probe{}, held: map[string]chan struct{}{}}

// Check returns an *Error when a read of dir has not returned patience after it began, and the error of ctx when that ends first. The read is done once off to the side for everybody who asks, so a folder that is held is known at once to whoever comes later, and one that answers again is found again. A folder that refuses or does not exist has answered.
func Check(ctx context.Context, dir string, patience time.Duration) error {
	return all.check(ctx, dir, patience)
}

// Hold makes the reads of dir wait until release is called, for tests: no folder does that on demand.
func Hold(dir string) (release func()) {
	never := make(chan struct{})
	all.mu.Lock()
	all.held[dir] = never
	delete(all.probes, dir)
	all.mu.Unlock()
	return sync.OnceFunc(func() {
		all.mu.Lock()
		delete(all.held, dir)
		all.mu.Unlock()
		close(never)
	})
}

func (f *folders) check(ctx context.Context, dir string, patience time.Duration) error {
	if dir == "" {
		return nil
	}
	p, ended := f.probe(dir)
	if ended {
		return nil
	}
	timer := time.NewTimer(time.Until(p.started.Add(patience)))
	defer timer.Stop()
	select {
	case <-p.answered:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
	}
	select {
	case <-p.answered:
		return nil
	default:
		return &Error{Dir: dir}
	}
}

// probe returns the read of dir that counts now, begun when there is none, and whether it has returned.
func (f *folders) probe(dir string) (p *probe, ended bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if p := f.probes[dir]; p != nil && (p.ended.IsZero() || time.Since(p.ended) < fresh) {
		return p, !p.ended.IsZero()
	}
	for d, old := range f.probes {
		if !old.ended.IsZero() && time.Since(old.ended) >= fresh {
			delete(f.probes, d)
		}
	}
	p = &probe{started: time.Now(), answered: make(chan struct{})}
	f.probes[dir] = p
	held := f.held[dir]
	go func() {
		if held != nil {
			<-held
		}
		read(dir)
		f.mu.Lock()
		p.ended = time.Now()
		f.mu.Unlock()
		close(p.answered)
	}()
	return p, false
}

// read opens dir and looks at its first entry; what it finds does not matter.
func read(dir string) {
	d, err := os.Open(dir)
	if err != nil {
		return
	}
	_, _ = d.Readdirnames(1)
	_ = d.Close()
}
