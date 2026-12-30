//go:build !js

package store

import (
	"errors"
	"sync"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestKnowledgeCRUDAndOptimisticLock(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	v0 := 0
	created, err := st.SetKnowledge(protocol.KnowledgeEntry{
		Kind:      protocol.KnowledgeKindExperience,
		Scope:     protocol.KnowledgeScopeProject,
		ProjectID: "proj-1",
		Key:       "sqlite-wal-locks",
		Title:     "SQLite WAL write locks",
		Summary:   "Use BEGIN IMMEDIATE for write transactions",
		Body:      "Detailed troubleshooting notes that should not appear in lightweight list summaries.",
		Tags:      []string{"SQLite", "wal", "sqlite"},
	}, &v0)
	if err != nil {
		t.Fatal(err)
	}
	if created.ID == "" || created.Version != 1 || len(created.Tags) != 2 {
		t.Fatalf("created = %+v", created)
	}

	// Creating the same active key again with expectedVersion=0 must fail with conflict.
	if _, err := st.SetKnowledge(protocol.KnowledgeEntry{
		Kind:      protocol.KnowledgeKindExperience,
		Scope:     protocol.KnowledgeScopeProject,
		ProjectID: "proj-1",
		Key:       "sqlite-wal-locks",
		Body:      "duplicate",
	}, &v0); err == nil {
		t.Fatal("expected conflict on duplicate create")
	} else {
		var ce *KnowledgeConflictError
		if !errors.As(err, &ce) || ce.CurrentVersion != 1 || ce.Current == nil || ce.Current.ID != created.ID {
			t.Fatalf("unexpected error %T: %v", err, err)
		}
	}

	// List returns lightweight summaries and supports filtering.
	summaries, err := st.ListKnowledge(protocol.KnowledgeListRequest{ProjectID: "proj-1", Kind: "experience", Tag: "WAL"})
	if err != nil || len(summaries) != 1 || summaries[0].ID != created.ID || summaries[0].Version != 1 {
		t.Fatalf("ListKnowledge = %+v, %v", summaries, err)
	}

	// Update with stale expectedVersion fails.
	v99 := 99
	if _, err := st.SetKnowledge(protocol.KnowledgeEntry{
		ID:        created.ID,
		Kind:      created.Kind,
		Scope:     created.Scope,
		ProjectID: created.ProjectID,
		Key:       created.Key,
		Body:      "stale update",
	}, &v99); err == nil {
		t.Fatal("expected conflict on stale update")
	}

	// Update with matching expectedVersion succeeds and increments version.
	v1 := 1
	updated, err := st.SetKnowledge(protocol.KnowledgeEntry{
		ID:        created.ID,
		Kind:      created.Kind,
		Scope:     created.Scope,
		ProjectID: created.ProjectID,
		Key:       created.Key,
		Title:     "SQLite WAL write locks (v2)",
		Body:      "Updated body",
	}, &v1)
	if err != nil || updated.Version != 2 || updated.Body != "Updated body" {
		t.Fatalf("updated = %+v, %v", updated, err)
	}

	// Concurrent writers racing on expectedVersion=2: exactly one must win.
	var wg sync.WaitGroup
	wins := make(chan int, 4)
	conflicts := make(chan int, 4)
	for i := range 4 {
		wg.Go(func() {
			v2 := 2
			_, werr := st.SetKnowledge(protocol.KnowledgeEntry{
				ID:        created.ID,
				Kind:      created.Kind,
				Scope:     created.Scope,
				ProjectID: created.ProjectID,
				Key:       created.Key,
				Body:      "concurrent writer",
			}, &v2)
			if werr == nil {
				wins <- i
				return
			}
			var ce *KnowledgeConflictError
			if errors.As(werr, &ce) {
				conflicts <- i
			} else {
				t.Errorf("unexpected concurrent error: %v", werr)
			}
		})
	}
	wg.Wait()
	close(wins)
	close(conflicts)
	if len(wins) != 1 || len(conflicts) != 3 {
		t.Fatalf("concurrent CAS: wins=%d conflicts=%d; want 1 win and 3 conflicts", len(wins), len(conflicts))
	}

	// Delete with wrong expectedVersion fails.
	v2 := 2
	if _, err := st.DeleteKnowledge(protocol.KnowledgeDeleteRequest{ID: created.ID, ExpectedVersion: &v2}); err == nil {
		t.Fatal("expected delete conflict on stale version")
	}
	// Delete with current version 3 succeeds.
	v3 := 3
	delVer, err := st.DeleteKnowledge(protocol.KnowledgeDeleteRequest{ID: created.ID, ExpectedVersion: &v3})
	if err != nil || delVer != 4 {
		t.Fatalf("DeleteKnowledge = %d, %v; want 4, nil", delVer, err)
	}
	if _, ok, err := st.GetKnowledge(protocol.KnowledgeGetRequest{ID: created.ID}); err != nil || ok {
		t.Fatalf("deleted entry still visible: ok=%v err=%v", ok, err)
	}

	// Re-creating the same key after deletion succeeds as a fresh entry.
	recreated, err := st.SetKnowledge(protocol.KnowledgeEntry{
		Kind:      protocol.KnowledgeKindExperience,
		Scope:     protocol.KnowledgeScopeProject,
		ProjectID: "proj-1",
		Key:       "sqlite-wal-locks",
		Body:      "Fresh entry after deletion",
	}, &v0)
	if err != nil || recreated.Version != 1 {
		t.Fatalf("recreated = %+v, %v", recreated, err)
	}
}

func TestSaveRuleCheckedOptimisticLock(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	v0 := 0
	r1, err := st.SaveRuleChecked(protocol.StoredRule{
		ID:      "rule-cas-1",
		Scope:   protocol.RuleScopeHost,
		Body:    "First text",
		Version: 1,
	}, &v0)
	if err != nil || r1.Version != 1 {
		t.Fatalf("create rule = %+v, %v", r1, err)
	}

	// Stale expectedVersion=0 now conflicts.
	if _, err := st.SaveRuleChecked(protocol.StoredRule{
		ID:      "rule-cas-1",
		Scope:   protocol.RuleScopeHost,
		Body:    "Second text",
		Version: 2,
	}, &v0); err == nil {
		t.Fatal("expected conflict for stale expectedVersion=0")
	}

	// Matching expectedVersion=1 advances to version 2.
	v1 := 1
	r2, err := st.SaveRuleChecked(protocol.StoredRule{
		ID:      "rule-cas-1",
		Scope:   protocol.RuleScopeHost,
		Body:    "Updated text",
		Version: 2,
	}, &v1)
	if err != nil || r2.Version != 2 || r2.Body != "Updated text" {
		t.Fatalf("update rule = %+v, %v", r2, err)
	}
}

// TestKnowledgeOfTheHostByKey looks up the keys that the index of a project's session names.
func TestKnowledgeOfTheHostByKey(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	v0 := 0
	for _, e := range []protocol.KnowledgeEntry{
		{Scope: protocol.KnowledgeScopeHost, Key: "both"},
		{Scope: protocol.KnowledgeScopeProject, ProjectID: "proj-1", Key: "both"},
		{Scope: protocol.KnowledgeScopeHost, Key: "host-only"},
		{Scope: protocol.KnowledgeScopeGlobal, Key: "global-only"},
		{Scope: protocol.KnowledgeScopeProject, ProjectID: "proj-2", Key: "elsewhere"},
	} {
		e.Kind, e.Body = protocol.KnowledgeKindRule, "body"
		if _, err := st.SetKnowledge(e, &v0); err != nil {
			t.Fatal(err)
		}
	}
	for key, want := range map[string]string{"both": protocol.KnowledgeScopeProject, "host-only": protocol.KnowledgeScopeHost, "global-only": protocol.KnowledgeScopeGlobal, "elsewhere": ""} {
		got, _, err := st.GetKnowledge(protocol.KnowledgeGetRequest{ProjectID: "proj-1", Key: key})
		if err != nil || got.Scope != want {
			t.Errorf("%s: scope %q, %v; want %q", key, got.Scope, err, want)
		}
	}
	if got, ok, _ := st.GetKnowledge(protocol.KnowledgeGetRequest{Scope: protocol.KnowledgeScopeProject, ProjectID: "proj-1", Key: "host-only"}); ok {
		t.Errorf("asked for the project's own, got %+v", got)
	}
	if _, err := st.DeleteKnowledge(protocol.KnowledgeDeleteRequest{ProjectID: "proj-1", Key: "host-only"}); err == nil {
		t.Error("a deletion within a project reached an entry of the host")
	}
}
