// Package githubtokens keeps a rotating pool of GitHub tokens inside the daemon.
// Token values never cross an RPC boundary and are only returned as process
// environment values to commands started by the daemon.
package githubtokens

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const storageKey = "github_token_pool"

type Store interface {
	Get(string) (string, bool, error)
	Set(string, string) error
	Delete(string) error
}

type Token struct {
	ID           string     `json:"id"`
	Label        string     `json:"label,omitempty"`
	Remaining    *int       `json:"remaining,omitempty"`
	ResetAt      *time.Time `json:"resetAt,omitempty"`
	LimitedUntil *time.Time `json:"limitedUntil,omitempty"`
}

type storedToken struct {
	Token
	Value string `json:"value"`
}
type file struct {
	Tokens []storedToken `json:"tokens"`
	Next   uint64        `json:"next"`
}

type Pool struct {
	store  Store
	mu     sync.Mutex
	data   file
	loaded bool
	now    func() time.Time
}

func New(store Store) *Pool { return &Pool{store: store, now: time.Now} }

func (p *Pool) loadLocked() error {
	if p.loaded {
		return nil
	}
	raw, ok, err := p.store.Get(storageKey)
	if err != nil {
		return err
	}
	var data file
	if ok && raw != "" {
		if err := json.Unmarshal([]byte(raw), &data); err != nil {
			return fmt.Errorf("GitHub token pool cannot be read")
		}
	}
	// Only now: a pool that counts as read is saved with the next change, over what is stored.
	p.data, p.loaded = data, true
	return nil
}

func (p *Pool) saveLocked() error {
	raw, err := json.Marshal(p.data)
	if err != nil {
		return err
	}
	return p.store.Set(storageKey, string(raw))
}

func (p *Pool) Add(label, value string) (Token, error) {
	label, value = strings.TrimSpace(label), strings.TrimSpace(value)
	if value == "" {
		return Token{}, errors.New("GitHub token is required; read it from a secure prompt or Bitwarden")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := p.loadLocked(); err != nil {
		return Token{}, err
	}
	for _, t := range p.data.Tokens {
		if t.Value == value {
			return Token{}, errors.New("that GitHub token is already in the pool")
		}
	}
	p.data.Next++
	t := storedToken{Token: Token{ID: fmt.Sprintf("gh-%d", p.data.Next), Label: label}, Value: value}
	p.data.Tokens = append(p.data.Tokens, t)
	if err := p.saveLocked(); err != nil {
		return Token{}, err
	}
	return t.Token, nil
}

// Values returns the value of every token by its ID, for the daemon to mask.
func (p *Pool) Values() (map[string]string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := p.loadLocked(); err != nil {
		return nil, err
	}
	out := make(map[string]string, len(p.data.Tokens))
	for _, t := range p.data.Tokens {
		out[t.ID] = t.Value
	}
	return out, nil
}

func (p *Pool) List() ([]Token, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := p.loadLocked(); err != nil {
		return nil, err
	}
	out := make([]Token, len(p.data.Tokens))
	for i := range p.data.Tokens {
		out[i] = p.data.Tokens[i].Token
	}
	return out, nil
}

func (p *Pool) Remove(id string) (bool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := p.loadLocked(); err != nil {
		return false, err
	}
	for i, t := range p.data.Tokens {
		if t.ID == id {
			p.data.Tokens = append(p.data.Tokens[:i], p.data.Tokens[i+1:]...)
			return true, p.saveLocked()
		}
	}
	return false, nil
}

func (p *Pool) Token(ctx context.Context) string { return p.current().Value }

func (p *Pool) current() storedToken {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.loadLocked() != nil {
		return storedToken{}
	}
	now := p.now()
	for i := range p.data.Tokens {
		t := &p.data.Tokens[i]
		if t.LimitedUntil == nil || !now.Before(*t.LimitedUntil) {
			return *t
		}
	}
	return storedToken{}
}

// Spare reports whether another token has requests left when those of the one in use end.
func (p *Pool) Spare() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.loadLocked() != nil {
		return false
	}
	now, free := p.now(), 0
	for _, t := range p.data.Tokens {
		if t.LimitedUntil == nil || !now.Before(*t.LimitedUntil) {
			free++
		}
	}
	return free > 1
}

// Use returns the selected token as its ID, for Report, and as Env does.
func (p *Pool) Use(ctx context.Context) (id string, env []string) {
	t := p.current()
	return t.ID, tokenEnv(t.Value)
}

// Env returns the selected token for a gh wrapper or agent process. Callers
// must not log or serialize this map.
func (p *Pool) Env(ctx context.Context) []string {
	return tokenEnv(p.Token(ctx))
}

func tokenEnv(v string) []string {
	if v == "" {
		return nil
	}
	return []string{"GH_TOKEN=" + v, "GITHUB_TOKEN=" + v}
}

var headerRE = regexp.MustCompile(`(?im)^x-ratelimit-(remaining|reset):\s*([0-9]+)\s*$`)

// limitedRE matches what GitHub and gh say when a token is out of requests. A bare 403 is mostly a missing permission, and either number can be part of an issue or a path.
var limitedRE = regexp.MustCompile(`(?i)rate[ _]limit|\bHTTP(/[0-9.]+)? 429\b`)

// Report records response headers of a command with token id and rotates after an exhausted/limited
// response. It intentionally accepts only command output, never token text.
func (p *Pool) Report(_ context.Context, id, output string, err error) bool {
	if !limitedRE.MatchString(output + "\n" + fmt.Sprint(err)) {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.loadLocked() != nil || len(p.data.Tokens) < 2 {
		return false
	}
	// Commands run at the same time, so another one may have put the next token first already.
	used := slices.IndexFunc(p.data.Tokens, func(t storedToken) bool { return t.ID == id })
	if used < 0 {
		return true
	}
	now := p.now()
	var remaining *int
	var reset *time.Time
	for _, m := range headerRE.FindAllStringSubmatch(output, -1) {
		n, _ := strconv.Atoi(m[2])
		if strings.EqualFold(m[1], "remaining") {
			remaining = &n
		} else {
			tm := time.Unix(int64(n), 0).UTC()
			reset = &tm
		}
	}
	t := p.data.Tokens[used]
	if remaining != nil {
		t.Remaining = remaining
	}
	if reset != nil {
		t.ResetAt = reset
	}
	until := now.Add(time.Minute)
	if reset != nil && reset.After(until) {
		until = *reset
	}
	if t.LimitedUntil == nil || until.After(*t.LimitedUntil) {
		t.LimitedUntil = &until
	}
	p.data.Tokens = append(slices.Delete(p.data.Tokens, used, used+1), t)
	_ = p.saveLocked()
	return true
}
