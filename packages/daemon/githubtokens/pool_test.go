package githubtokens

import (
	"context"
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
	if !p.Report(context.Background(), "HTTP/2 429\nx-ratelimit-remaining: 0\nx-ratelimit-reset: 4102444800", nil) {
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
