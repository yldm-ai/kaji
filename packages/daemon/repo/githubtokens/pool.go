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

// GitHub keeps separate hourly rate-limit buckets for GraphQL and REST (core).
const (
	ResourceAny     = ""
	ResourceGraphQL = "graphql"
	ResourceREST    = "core"
)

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
	Value               string     `json:"value"`
	GraphQLLimitedUntil *time.Time `json:"graphqlLimitedUntil,omitempty"`
	RESTLimitedUntil    *time.Time `json:"restLimitedUntil,omitempty"`
}

func (t storedToken) fresh(now time.Time) bool {
	return t.LimitedUntil == nil || !now.Before(*t.LimitedUntil)
}

func (t storedToken) limitedFor(resource string, now time.Time) bool {
	switch resource {
	case ResourceGraphQL:
		if t.GraphQLLimitedUntil != nil {
			return now.Before(*t.GraphQLLimitedUntil)
		}
		if t.RESTLimitedUntil != nil {
			return false
		}
	case ResourceREST:
		if t.RESTLimitedUntil != nil {
			return now.Before(*t.RESTLimitedUntil)
		}
		if t.GraphQLLimitedUntil != nil {
			return false
		}
	}
	return t.LimitedUntil != nil && now.Before(*t.LimitedUntil)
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
	return p.saveDataLocked(p.data)
}

func (p *Pool) saveDataLocked(data file) error {
	raw, err := json.Marshal(data)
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
	next := file{
		Next:   p.data.Next + 1,
		Tokens: append(slices.Clone(p.data.Tokens), storedToken{Token: Token{ID: fmt.Sprintf("gh-%d", p.data.Next+1), Label: label}, Value: value}),
	}
	if err := p.saveDataLocked(next); err != nil {
		return Token{}, err
	}
	p.data = next
	return next.Tokens[len(next.Tokens)-1].Token, nil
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
			next := file{
				Next:   p.data.Next,
				Tokens: append(slices.Clone(p.data.Tokens[:i]), p.data.Tokens[i+1:]...),
			}
			if err := p.saveDataLocked(next); err != nil {
				return false, err
			}
			p.data = next
			return true, nil
		}
	}
	return false, nil
}

func (p *Pool) Token(ctx context.Context) string { return p.currentFor(ResourceREST).Value }

func (p *Pool) current() storedToken { return p.currentFor(ResourceAny) }

func (p *Pool) currentFor(resource string) storedToken {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.loadLocked() != nil {
		return storedToken{}
	}
	now := p.now()
	for i := range p.data.Tokens {
		if p.data.Tokens[i].fresh(now) {
			return p.data.Tokens[i]
		}
	}
	if resource == ResourceGraphQL || resource == ResourceREST {
		for i := range p.data.Tokens {
			if !p.data.Tokens[i].limitedFor(resource, now) {
				return p.data.Tokens[i]
			}
		}
	}
	return storedToken{}
}

// Spare reports whether another token has requests left when those of the one in use end.
func (p *Pool) Spare() bool { return p.SpareFor(ResourceAny) }

// SpareFor reports whether another token has quota left for resource when the one in use ends.
func (p *Pool) SpareFor(resource string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.loadLocked() != nil {
		return false
	}
	now, free := p.now(), 0
	for _, t := range p.data.Tokens {
		if !t.limitedFor(resource, now) {
			free++
		}
	}
	return free > 1
}

// LimitedFor reports whether the pool is non-empty and every token is currently rate-limited for
// resource, returning the earliest time a token becomes available again.
func (p *Pool) LimitedFor(resource string) (time.Time, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.loadLocked() != nil || len(p.data.Tokens) == 0 {
		return time.Time{}, false
	}
	now := p.now()
	var earliest time.Time
	for _, t := range p.data.Tokens {
		if !t.limitedFor(resource, now) {
			return time.Time{}, false
		}
		var until *time.Time
		switch resource {
		case ResourceGraphQL:
			until = t.GraphQLLimitedUntil
		case ResourceREST:
			until = t.RESTLimitedUntil
		}
		if until == nil {
			until = t.LimitedUntil
		}
		if until != nil && (earliest.IsZero() || until.Before(earliest)) {
			earliest = *until
		}
	}
	if earliest.IsZero() {
		earliest = now.Add(time.Minute)
	}
	return earliest, true
}

// Use returns the selected token as its ID, for Report, and as Env does.
func (p *Pool) Use(ctx context.Context) (id string, env []string) {
	return p.UseFor(ctx, ResourceAny)
}

// UseFor returns the selected token for resource (ResourceGraphQL, ResourceREST, or ResourceAny).
func (p *Pool) UseFor(ctx context.Context, resource string) (id string, env []string) {
	t := p.currentFor(resource)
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

var (
	headerRE         = regexp.MustCompile(`(?im)^x-ratelimit-(remaining|reset):\s*([0-9]+)\s*$`)
	resourceHeaderRE = regexp.MustCompile(`(?im)^x-ratelimit-resource:\s*([a-z0-9_-]+)\s*$`)
	// limitedRE matches what GitHub and gh say when a token is out of requests. A bare 403 is mostly a missing permission, and either number can be part of an issue or a path.
	limitedRE     = regexp.MustCompile(`(?i)rate[ _]limit|\bHTTP(/[0-9.]+)? 429\b`)
	forbiddenRE   = regexp.MustCompile(`(?i)\bHTTP(/[0-9.]+)? 403\b`)
	graphQLHintRE = regexp.MustCompile(`(?i)\bgraphql\b`)
)

func detectResource(hint, text string) string {
	if m := resourceHeaderRE.FindStringSubmatch(text); m != nil {
		switch strings.ToLower(m[1]) {
		case ResourceGraphQL:
			return ResourceGraphQL
		case ResourceREST:
			return ResourceREST
		}
	}
	if hint == ResourceGraphQL || hint == ResourceREST {
		return hint
	}
	if graphQLHintRE.MatchString(text) {
		return ResourceGraphQL
	}
	return ResourceAny
}

func maxTimePtr(cur *time.Time, next time.Time) *time.Time {
	if cur == nil || next.After(*cur) {
		t := next
		return &t
	}
	return cur
}

// Report records response headers of a command with token id and rotates after an exhausted/limited
// response. It intentionally accepts only command output, never token text.
func (p *Pool) Report(ctx context.Context, id, output string, err error) bool {
	return p.ReportFor(ctx, ResourceAny, id, output, err)
}

// ReportFor records rate-limit status for a specific GitHub resource bucket (ResourceGraphQL,
// ResourceREST, or ResourceAny) and rotates the limited token to the back of the pool.
func (p *Pool) ReportFor(_ context.Context, resource, id, output string, err error) bool {
	combined := output + "\n" + fmt.Sprint(err)
	var remaining *int
	var reset *time.Time
	for _, m := range headerRE.FindAllStringSubmatch(combined, -1) {
		n, _ := strconv.Atoi(m[2])
		if strings.EqualFold(m[1], "remaining") {
			remaining = &n
		} else {
			tm := time.Unix(int64(n), 0).UTC()
			reset = &tm
		}
	}
	if !limitedRE.MatchString(combined) && !(remaining != nil && *remaining == 0 && forbiddenRE.MatchString(combined)) {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.loadLocked() != nil || len(p.data.Tokens) == 0 {
		return false
	}
	// Commands run at the same time, so another one may have put the next token first already.
	used := slices.IndexFunc(p.data.Tokens, func(t storedToken) bool { return t.ID == id })
	if used < 0 {
		return true
	}
	now := p.now()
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
	t.LimitedUntil = maxTimePtr(t.LimitedUntil, until)
	switch detectResource(resource, combined) {
	case ResourceGraphQL:
		t.GraphQLLimitedUntil = maxTimePtr(t.GraphQLLimitedUntil, until)
	case ResourceREST:
		t.RESTLimitedUntil = maxTimePtr(t.RESTLimitedUntil, until)
	default:
		t.GraphQLLimitedUntil = maxTimePtr(t.GraphQLLimitedUntil, until)
		t.RESTLimitedUntil = maxTimePtr(t.RESTLimitedUntil, until)
	}
	p.data.Tokens = append(slices.Delete(p.data.Tokens, used, used+1), t)
	_ = p.saveLocked()
	return true
}
