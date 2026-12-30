//go:build !js

package store

import (
	"errors"
	"fmt"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func seedKnowledge(tb testing.TB, st *Store, n int) []protocol.KnowledgeEntry {
	tb.Helper()
	entries := make([]protocol.KnowledgeEntry, 0, n)
	scopes := []string{protocol.KnowledgeScopeProject, protocol.KnowledgeScopeHost, protocol.KnowledgeScopeGlobal}
	kinds := []string{protocol.KnowledgeKindExperience, protocol.KnowledgeKindRule, protocol.KnowledgeKindSkill}
	for i := range n {
		scope := scopes[i%len(scopes)]
		projectID := ""
		if scope == protocol.KnowledgeScopeProject {
			projectID = fmt.Sprintf("proj-%d", i%4)
		}
		v0 := 0
		saved, err := st.SetKnowledge(protocol.KnowledgeEntry{
			Kind:      kinds[i%len(kinds)],
			Scope:     scope,
			ProjectID: projectID,
			Key:       fmt.Sprintf("knowledge-key-%03d", i),
			Title:     fmt.Sprintf("Daemon Tuning Guide %03d", i),
			Summary:   fmt.Sprintf("Use pooled encoders and prepared statements for path %03d", i),
			Body:      fmt.Sprintf("Full technical guide body for entry %03d with details.", i),
			Tags:      []string{"sqlite", "perf", fmt.Sprintf("group-%d", i%5)},
		}, &v0)
		if err != nil {
			tb.Fatal(err)
		}
		entries = append(entries, saved)
	}
	return entries
}

func BenchmarkStoreListKnowledge(b *testing.B) {
	st, err := Open(b.TempDir())
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()
	seedKnowledge(b, st, 60)

	req := protocol.KnowledgeListRequest{
		ProjectID: "proj-1",
		Kind:      protocol.KnowledgeKindExperience,
		Tag:       "perf",
		Query:     "prepared",
	}
	// Warm cache on cached implementation; verify non-empty match.
	list, err := st.ListKnowledge(req)
	if err != nil || len(list) == 0 {
		b.Fatalf("ListKnowledge warm = %d, %v", len(list), err)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		got, err := st.ListKnowledge(req)
		if err != nil || len(got) != len(list) {
			b.Fatalf("ListKnowledge = %d, %v", len(got), err)
		}
	}
}

func BenchmarkStoreGetKnowledgeByID(b *testing.B) {
	st, err := Open(b.TempDir())
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()
	entries := seedKnowledge(b, st, 20)
	req := protocol.KnowledgeGetRequest{ID: entries[7].ID}
	if got, ok, err := st.GetKnowledge(req); err != nil || !ok || got.ID != entries[7].ID {
		b.Fatalf("GetKnowledge warm = %+v, %v, %v", got, ok, err)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		got, ok, err := st.GetKnowledge(req)
		if err != nil || !ok || got.ID != entries[7].ID {
			b.Fatalf("GetKnowledge = %+v, %v, %v", got, ok, err)
		}
	}
}

func BenchmarkStoreSetKnowledgeUpdate(b *testing.B) {
	st, err := Open(b.TempDir())
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()
	entries := seedKnowledge(b, st, 1)
	cur := entries[0]

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		ver := cur.Version
		cur.Summary = "Updated summary for CAS benchmark"
		next, err := st.SetKnowledge(cur, &ver)
		if err != nil {
			b.Fatal(err)
		}
		cur = next
	}
}

func TestKnowledgeCacheParityAndIsolation(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	entries := seedKnowledge(t, st, 12)
	target := entries[0]

	// 1. Verify cached list and returned slice isolation.
	list1, err := st.ListKnowledge(protocol.KnowledgeListRequest{ProjectID: target.ProjectID})
	if err != nil || len(list1) == 0 {
		t.Fatalf("list1 = %+v, %v", list1, err)
	}
	if len(list1[0].Tags) > 0 {
		list1[0].Tags[0] = "mutated-by-caller"
	}
	list2, err := st.ListKnowledge(protocol.KnowledgeListRequest{ProjectID: target.ProjectID})
	if err != nil || len(list2) != len(list1) {
		t.Fatalf("list2 = %+v, %v", list2, err)
	}
	if list2[0].Tags[0] == "mutated-by-caller" {
		t.Fatal("ListKnowledge leaked mutable cached Tags slice")
	}

	// 2. Verify GetKnowledge by ID returns cloned Tags and invalidates on SetKnowledge.
	got1, ok, err := st.GetKnowledge(protocol.KnowledgeGetRequest{ID: target.ID})
	if err != nil || !ok {
		t.Fatalf("GetKnowledge = %v, %v", ok, err)
	}
	got1.Tags[0] = "mutated-get"
	got2, ok, err := st.GetKnowledge(protocol.KnowledgeGetRequest{ID: target.ID})
	if err != nil || !ok || got2.Tags[0] == "mutated-get" {
		t.Fatalf("GetKnowledge leaked mutable Tags slice: %+v", got2.Tags)
	}

	ver := target.Version
	updated, err := st.SetKnowledge(protocol.KnowledgeEntry{
		ID:        target.ID,
		Kind:      target.Kind,
		Scope:     target.Scope,
		ProjectID: target.ProjectID,
		Key:       target.Key,
		Title:     "Café Résumé Guide",
		Summary:   "Updated unicode summary",
		Body:      "Updated body v2",
		Tags:      []string{"sqlite", "unicode"},
	}, &ver)
	if err != nil || updated.Version != 2 {
		t.Fatalf("SetKnowledge update = %+v, %v", updated, err)
	}

	got3, ok, err := st.GetKnowledge(protocol.KnowledgeGetRequest{ID: target.ID})
	if err != nil || !ok || got3.Version != 2 || got3.Body != "Updated body v2" {
		t.Fatalf("stale GetKnowledge after update: %+v, %v, %v", got3, ok, err)
	}

	// 3. Unicode case-insensitive search works in cached and IncludeDeleted paths.
	uList, err := st.ListKnowledge(protocol.KnowledgeListRequest{Query: "CAFÉ"})
	if err != nil || len(uList) != 1 || uList[0].ID != target.ID {
		t.Fatalf("unicode query cached = %+v, %v", uList, err)
	}
	uListDel, err := st.ListKnowledge(protocol.KnowledgeListRequest{Query: "CAFÉ", IncludeDeleted: true})
	if err != nil || len(uListDel) != 1 || uListDel[0].ID != target.ID {
		t.Fatalf("unicode query IncludeDeleted = %+v, %v", uListDel, err)
	}

	// 4. Key collision on rename to another active entry's key must still return KnowledgeConflictError.
	// Find another entry in the same scope/kind/project or create one.
	v0 := 0
	other, err := st.SetKnowledge(protocol.KnowledgeEntry{
		Kind:      target.Kind,
		Scope:     target.Scope,
		ProjectID: target.ProjectID,
		Key:       "other-collision-key",
		Body:      "other",
	}, &v0)
	if err != nil {
		t.Fatal(err)
	}
	v2 := updated.Version
	if _, err := st.SetKnowledge(protocol.KnowledgeEntry{
		ID:        updated.ID,
		Kind:      other.Kind,
		Scope:     other.Scope,
		ProjectID: other.ProjectID,
		Key:       other.Key,
		Body:      "rename collision",
	}, &v2); err == nil {
		t.Fatal("expected key collision error on rename")
	} else {
		var ce *KnowledgeConflictError
		if !errors.As(err, &ce) || ce.ID != other.ID {
			t.Fatalf("unexpected collision error: %v", err)
		}
	}

	// 5. DeleteKnowledge invalidates both ListKnowledge and GetKnowledge caches.
	if _, err := st.DeleteKnowledge(protocol.KnowledgeDeleteRequest{ID: target.ID, ExpectedVersion: &v2}); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := st.GetKnowledge(protocol.KnowledgeGetRequest{ID: target.ID}); err != nil || ok {
		t.Fatalf("deleted entry still returned by GetKnowledge: ok=%v err=%v", ok, err)
	}
	afterDel, err := st.ListKnowledge(protocol.KnowledgeListRequest{Query: "café"})
	if err != nil || len(afterDel) != 0 {
		t.Fatalf("deleted entry still returned by ListKnowledge: %+v, %v", afterDel, err)
	}
}
