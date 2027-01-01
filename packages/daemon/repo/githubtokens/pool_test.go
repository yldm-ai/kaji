package githubtokens

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

type memoryStore struct{ values map[string]string }

func (m *memoryStore) Get(k string) (string, bool, error) { v, ok := m.values[k]; return v, ok, nil }
func (m *memoryStore) Set(k, v string) error              { m.values[k] = v; return nil }
func (m *memoryStore) Delete(k string) error              { delete(m.values, k); return nil }

func TestRotationOnDummyRateLimitNeverExposesToken(t *testing.T) {
	s := &memoryStore{values: map[string]string{}}
	p := New(s)
	_, err := p.Add("first", "ghp_dummy_first_secret")
	if err != nil {
		t.Fatal(err)
	}
	two, err := p.Add("second", "ghp_dummy_second_secret")
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(p.Env(context.Background()), " "); !strings.Contains(got, "ghp_dummy_first_secret") {
		t.Fatal("first token was not selected")
	}
	id, _ := p.Use(context.Background())
	if !p.Report(context.Background(), id, "HTTP/2 429\nx-ratelimit-remaining: 0\nx-ratelimit-reset: 4102444800", nil) {
		t.Fatal("rate limit did not rotate")
	}
	if got := strings.Join(p.Env(context.Background()), " "); !strings.Contains(got, "ghp_dummy_second_secret") {
		t.Fatal("second token was not selected")
	}
	list, err := p.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].ID != two.ID {
		t.Fatalf("unexpected tracking: %#v", list)
	}
	if list[1].Remaining == nil || *list[1].Remaining != 0 {
		t.Fatalf("missing per-token limit tracking: %#v", list)
	}
	if strings.Contains(strings.Join([]string{list[0].ID, list[0].Label, list[1].ID, list[1].Label}, " "), "ghp_dummy") {
		t.Fatal("token value leaked in metadata")
	}
	_ = time.Time{}
}

// Only a used-up token makes room for the next one; the command is run again then.
func TestOnlyALimitRotates(t *testing.T) {
	p := New(&memoryStore{values: map[string]string{}})
	for _, v := range []string{"ghp_dummy_first_secret", "ghp_dummy_second_secret"} {
		if _, err := p.Add("", v); err != nil {
			t.Fatal(err)
		}
	}
	id, _ := p.Use(t.Context())
	for _, out := range []string{
		"HTTP 403: Resource not accessible by personal access token (https://api.github.com/repos/o/r/pulls)",
		"GraphQL: Could not resolve to a PullRequest with the number of 1403. (repository.pullRequest)",
		"HTTP 404: Not Found (https://api.github.com/repos/o/r/issues/429)",
	} {
		if p.Report(t.Context(), id, out, nil) {
			t.Errorf("%q rotated", out)
		}
	}
	for _, out := range []string{
		"HTTP 403: API rate limit exceeded for user ID 1. (https://api.github.com/user)",
		"You have exceeded a secondary rate limit.",
		"gh: Too Many Requests (HTTP 429)",
	} {
		if !p.Report(t.Context(), id, out, nil) {
			t.Errorf("%q did not rotate", out)
		}
	}
	if !p.Report(t.Context(), id, "HTTP/2.0 429 Too Many Requests\nX-Ratelimit-Remaining: 7\nX-Ratelimit-Reset: 4102444800", nil) {
		t.Fatal("rate limit did not rotate")
	}
	list, err := p.List()
	if err != nil {
		t.Fatal(err)
	}
	if last := list[len(list)-1]; last.Remaining == nil || *last.Remaining != 7 || last.ResetAt == nil || last.ResetAt.Unix() != 4102444800 {
		t.Fatalf("the used-up token has %+v", last)
	}
}

// Several commands run at once with the same token. When it is used up all of them say so, and the next token must not pay for it.
func TestALimitIsThatOfTheTokenInUse(t *testing.T) {
	p := New(&memoryStore{values: map[string]string{}})
	for _, v := range []string{"ghp_dummy_first_secret", "ghp_dummy_second_secret", "ghp_dummy_third_secret"} {
		if _, err := p.Add("", v); err != nil {
			t.Fatal(err)
		}
	}
	first, _ := p.Use(t.Context())
	for range 3 {
		if !p.Report(t.Context(), first, "HTTP 403: API rate limit exceeded for user ID 1.", nil) {
			t.Error("the command is not run again with another token")
		}
	}
	list, err := p.List()
	if err != nil || len(list) != 3 {
		t.Fatalf("tokens = %+v, %v", list, err)
	}
	for _, token := range list {
		if limited := token.LimitedUntil != nil; limited != (token.ID == first) {
			t.Errorf("token %s: limited = %v, but %s was used up", token.ID, limited, first)
		}
	}
	if _, env := p.Use(t.Context()); !strings.Contains(strings.Join(env, " "), "ghp_dummy_second_secret") {
		t.Error("the second token does not follow")
	}
}

func TestSpareIsAnotherTokenWithRequestsLeft(t *testing.T) {
	p := New(&memoryStore{values: map[string]string{}})
	for i, v := range []string{"ghp_dummy_first_secret", "ghp_dummy_second_secret"} {
		if p.Spare() {
			t.Errorf("a spare token among %d", i)
		}
		if _, err := p.Add("", v); err != nil {
			t.Fatal(err)
		}
	}
	if !p.Spare() {
		t.Error("the second token is no spare one")
	}
	id, _ := p.Use(t.Context())
	p.Report(t.Context(), id, "HTTP 403: API rate limit exceeded for user ID 1.", nil)
	if p.Spare() {
		t.Error("a token without requests is a spare one")
	}
}

// failingStore cannot be read for a while, as a store whose key is not unlocked yet.
type failingStore struct {
	memoryStore
	fails error
}

func (f *failingStore) Get(k string) (string, bool, error) {
	if f.fails != nil {
		return "", false, f.fails
	}
	return f.memoryStore.Get(k)
}

// A pool that could not be read is not an empty one: a token added after that would take the place of all saved ones.
func TestAFailedReadLosesNoTokens(t *testing.T) {
	values := map[string]string{}
	if _, err := New(&memoryStore{values: values}).Add("first", "ghp_dummy_first_secret"); err != nil {
		t.Fatal(err)
	}
	s := &failingStore{memoryStore: memoryStore{values: values}, fails: errors.New("locked")}
	p := New(s)
	for range 2 {
		if _, err := p.List(); err == nil {
			t.Fatal("a pool that cannot be read was listed")
		}
	}
	if _, err := p.Add("second", "ghp_dummy_second_secret"); err == nil {
		t.Fatal("a token was added to a pool that cannot be read")
	}
	s.fails = nil
	if _, err := p.Add("second", "ghp_dummy_second_secret"); err != nil {
		t.Fatal(err)
	}
	if list, err := New(&memoryStore{values: values}).List(); err != nil || len(list) != 2 {
		t.Fatalf("saved tokens = %v, %v; want both", list, err)
	}
}

func TestSingleTokenPoolRecordsLimitAndFallsBackToHost(t *testing.T) {
	p := New(&memoryStore{values: map[string]string{}})
	tok, err := p.Add("solo", "ghp_dummy_solo_secret")
	if err != nil {
		t.Fatal(err)
	}
	id, env := p.UseFor(t.Context(), ResourceGraphQL)
	if id != tok.ID || !strings.Contains(strings.Join(env, " "), "ghp_dummy_solo_secret") {
		t.Fatalf("UseFor(graphql) = (%q, %v)", id, env)
	}
	if !p.ReportFor(t.Context(), ResourceGraphQL, id, "HTTP/2 429\nx-ratelimit-remaining: 0\nx-ratelimit-reset: 4102444800", nil) {
		t.Fatal("single-token pool should report limited so caller can fall back to host login")
	}
	list, err := p.List()
	if err != nil || len(list) != 1 {
		t.Fatalf("List() = %+v, %v", list, err)
	}
	if list[0].LimitedUntil == nil || list[0].Remaining == nil || *list[0].Remaining != 0 {
		t.Fatalf("single-token limit metadata missing: %+v", list[0])
	}
	if nextID, nextEnv := p.UseFor(t.Context(), ResourceGraphQL); nextID != "" || len(nextEnv) != 0 {
		t.Fatalf("exhausted single-token pool should fall back to host for GraphQL, got (%q, %v)", nextID, nextEnv)
	}
	// REST (core) quota is separate from GraphQL and should still use the pool token.
	if restID, restEnv := p.UseFor(t.Context(), ResourceREST); restID != tok.ID || !strings.Contains(strings.Join(restEnv, " "), "ghp_dummy_solo_secret") {
		t.Fatalf("GraphQL limit should not block REST quota, got (%q, %v)", restID, restEnv)
	}
}

func TestGraphQLAndRESTLimitsTrackedSeparately(t *testing.T) {
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	p := New(&memoryStore{values: map[string]string{}})
	p.now = func() time.Time { return now }

	one, err := p.Add("one", "ghp_dummy_one_secret")
	if err != nil {
		t.Fatal(err)
	}
	two, err := p.Add("two", "ghp_dummy_two_secret")
	if err != nil {
		t.Fatal(err)
	}
	graphqlLimit := "HTTP/2 403\nx-ratelimit-resource: graphql\nx-ratelimit-remaining: 0\nx-ratelimit-reset: 4102444800"
	restLimit := "HTTP/2 403\nx-ratelimit-resource: core\nx-ratelimit-remaining: 0\nx-ratelimit-reset: 4102444800"

	// Exhaust GraphQL on both tokens.
	id1, _ := p.UseFor(t.Context(), ResourceGraphQL)
	if id1 != one.ID {
		t.Fatalf("first graphql token = %q, want %q", id1, one.ID)
	}
	if !p.ReportFor(t.Context(), ResourceGraphQL, id1, graphqlLimit, nil) {
		t.Fatal("first graphql 403 with remaining=0 did not rotate")
	}
	id2, _ := p.UseFor(t.Context(), ResourceGraphQL)
	if id2 != two.ID {
		t.Fatalf("second graphql token = %q, want %q", id2, two.ID)
	}
	if !p.ReportFor(t.Context(), ResourceGraphQL, id2, graphqlLimit, nil) {
		t.Fatal("second graphql 403 with remaining=0 did not rotate")
	}
	if id3, _ := p.UseFor(t.Context(), ResourceGraphQL); id3 != "" {
		t.Fatalf("all GraphQL tokens exhausted, expected host fallback, got %q", id3)
	}
	if p.SpareFor(ResourceGraphQL) {
		t.Fatal("SpareFor(graphql) should be false when all tokens exhausted GraphQL")
	}

	// REST quota is still untouched on both tokens.
	if !p.SpareFor(ResourceREST) {
		t.Fatal("SpareFor(core) should be true while REST quota is untouched")
	}
	if got := p.Token(t.Context()); got != "ghp_dummy_one_secret" {
		t.Fatalf("Token() = %q, want first token for REST/git", got)
	}
	rid1, _ := p.UseFor(t.Context(), ResourceREST)
	if rid1 != one.ID {
		t.Fatalf("first REST token = %q, want %q", rid1, one.ID)
	}
	if !p.ReportFor(t.Context(), ResourceREST, rid1, restLimit, nil) {
		t.Fatal("first REST limit did not rotate")
	}
	rid2, _ := p.UseFor(t.Context(), ResourceREST)
	if rid2 != two.ID {
		t.Fatalf("second REST token = %q, want %q", rid2, two.ID)
	}
	if p.SpareFor(ResourceREST) {
		t.Fatal("SpareFor(core) should be false with only one REST token left")
	}
	if !p.ReportFor(t.Context(), ResourceREST, rid2, restLimit, nil) {
		t.Fatal("second REST limit did not rotate")
	}
	if rid3, _ := p.UseFor(t.Context(), ResourceREST); rid3 != "" {
		t.Fatalf("all REST tokens exhausted, expected host fallback, got %q", rid3)
	}

	// Once reset passes, both buckets recover automatically.
	now = time.Unix(4102444801, 0).UTC()
	if id, _ := p.UseFor(t.Context(), ResourceGraphQL); id == "" {
		t.Fatal("GraphQL pool did not recover after reset")
	}
	if id, _ := p.UseFor(t.Context(), ResourceREST); id == "" {
		t.Fatal("REST pool did not recover after reset")
	}
}

type failWriteStore struct {
	memoryStore
	setErr error
}

func (f *failWriteStore) Set(k, v string) error {
	if f.setErr != nil {
		return f.setErr
	}
	return f.memoryStore.Set(k, v)
}

func TestPersistenceErrorLeavesPoolStateUnchanged(t *testing.T) {
	st := &failWriteStore{memoryStore: memoryStore{values: map[string]string{}}}
	p := New(st)
	first, err := p.Add("first", "ghp_dummy_first_persist")
	if err != nil {
		t.Fatal(err)
	}

	st.setErr = errors.New("disk full")
	if _, err := p.Add("second", "ghp_dummy_second_persist"); err == nil {
		t.Fatal("Add succeeded despite store write failure")
	}
	if list, err := p.List(); err != nil || len(list) != 1 || list[0].ID != first.ID {
		t.Fatalf("failed Add mutated in-memory pool: %+v, %v", list, err)
	}
	if _, err := p.Remove(first.ID); err == nil {
		t.Fatal("Remove succeeded despite store write failure")
	}
	if list, err := p.List(); err != nil || len(list) != 1 || list[0].ID != first.ID {
		t.Fatalf("failed Remove mutated in-memory pool: %+v, %v", list, err)
	}
}
