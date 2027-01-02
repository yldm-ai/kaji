//go:build !js

package store

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestTaskRecordsSurviveAndSync(t *testing.T) {
	home := t.TempDir()
	st, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	save := func(id, session, title string) {
		t.Helper()
		if err := st.SaveTaskRecord(protocol.TaskRecord{ServerID: "own", ID: id, SessionID: session, Title: title, Status: protocol.TaskRunning}); err != nil {
			t.Fatal(err)
		}
	}
	save("tk-1", "se-1", "one")
	save("tk-2", "se-2", "two")
	st.Close()
	if st, err = Open(home); err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	page, revs, err := st.TaskRecordsAfter("own", 0, 1)
	if err != nil || len(page) != 1 || page[0].ID != "tk-1" {
		t.Fatalf("first page %+v, %v", page, err)
	}
	save("tk-1", "se-1", "one again")
	page, revs, err = st.TaskRecordsAfter("own", revs[0], 10)
	if err != nil || len(page) != 2 || page[0].ID != "tk-2" || page[1].Title != "one again" || revs[0] >= revs[1] {
		t.Fatalf("the rest %+v %v, %v", page, revs, err)
	}
	if r, ok, err := st.TaskRecordOfSession("own", "se-2"); err != nil || !ok || r.ID != "tk-2" {
		t.Errorf("by session: %+v, %v", r, err)
	}
	if _, ok, _ := st.TaskRecordOfSession("other", "se-2"); ok {
		t.Error("a session of another daemon was found")
	}

	// A copy keeps the revisions of the original, and a check that was made while its host was gone.
	if err := st.CopyTaskRecords("other", page, revs); err != nil {
		t.Fatal(err)
	}
	if rev, err := st.TaskRevision("other"); err != nil || rev != revs[1] {
		t.Errorf("revision %d, %v; want %d", rev, err, revs[1])
	}
	r, ok, err := st.TaskRecord("other", "tk-2")
	if err != nil || !ok || r.ServerID != "other" {
		t.Fatalf("copy %+v, %v", r, err)
	}
	now := time.Now().UTC()
	r.Acceptance = &protocol.TaskAcceptance{Status: protocol.TaskAccepted, By: "me", At: now}
	if err := st.ReplaceTaskCopy(r); err != nil {
		t.Fatal(err)
	}
	check := func(at time.Time, want string) {
		t.Helper()
		in := page[0]
		if !at.IsZero() {
			in.Acceptance = &protocol.TaskAcceptance{Status: protocol.TaskRejected, By: "host", At: at}
		}
		if err := st.CopyTaskRecords("other", []protocol.TaskRecord{in}, []int64{revs[1] + 1}); err != nil {
			t.Fatal(err)
		}
		if r, _, _ := st.TaskRecord("other", "tk-2"); r.Acceptance == nil || r.Acceptance.By != want {
			t.Errorf("acceptance %+v, want that of %s", r.Acceptance, want)
		}
	}
	check(time.Time{}, "me")
	check(now.Add(-time.Hour), "me")
	check(now.Add(time.Hour), "host")
	if all, err := st.TaskRecords(); err != nil || len(all) != 4 {
		t.Errorf("%d records, %v", len(all), err)
	}
	if st.CopyTaskRecords("other", page, revs[:1]) == nil {
		t.Error("a page without its revisions was taken")
	}
}

// A check that was made here while the host was away keeps the place and the evidence that it gave the card. What the host knows better is taken over.
func TestACopyKeepsWhatWasDoneHere(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	at := time.Now().UTC().Truncate(time.Second)
	after := func(n int) time.Time { return at.Add(time.Duration(n) * time.Minute) }
	host := protocol.TaskRecord{ID: "tk-1", SessionID: "se-1", Status: protocol.TaskDone, Card: &protocol.TaskCard{Column: protocol.TaskColumnReview, MovedAt: at}}
	rev := int64(0)
	sync := func(r protocol.TaskRecord) protocol.TaskRecord {
		t.Helper()
		rev++
		if err := st.CopyTaskRecords("host", []protocol.TaskRecord{r}, []int64{rev}); err != nil {
			t.Fatal(err)
		}
		got, _, err := st.TaskRecord("host", "tk-1")
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	here := func(r protocol.TaskRecord) {
		t.Helper()
		if err := st.ReplaceTaskCopy(r); err != nil {
			t.Fatal(err)
		}
	}

	r := sync(host)
	r.AddEvidence([]protocol.TaskEvidence{{Text: "It works"}}, "QA", after(1))
	r.SetAcceptance(protocol.TaskAcceptance{Status: protocol.TaskAccepted, By: "QA", At: after(1)})
	r.FollowAcceptance(after(1))
	here(r)
	if r = sync(host); r.Card.Column != protocol.TaskColumnDone || !r.HasEvidence() {
		t.Fatalf("accepted here, the host had it in review: %+v", r.Card)
	}

	// The host rejects it later, and has no word of what was written here.
	if err := r.Apply(protocol.TaskUpdateRequest{ID: "tk-1", Body: new("Say hello")}, after(2)); err != nil {
		t.Fatal(err)
	}
	here(r)
	rejected := host
	rejected.SetAcceptance(protocol.TaskAcceptance{Status: protocol.TaskRejected, By: "host", At: after(3)})
	rejected.FollowAcceptance(after(3))
	if r = sync(rejected); r.Card.Column != protocol.TaskColumnToDo || r.Acceptance.By != "host" || r.Card.Body != "Say hello" || r.HasEvidence() {
		t.Fatalf("rejected on the host: %+v, %+v", r.Acceptance, r.Card)
	}

	// Put away here because the host was lost, which it was not.
	r.SetStatus(protocol.TaskArchived, protocol.TaskEventHostLost, "", after(4))
	r.LeaveBoard(after(4))
	here(r)
	if r = sync(rejected); r.Card.Column != protocol.TaskColumnToDo || r.Card.Body != "Say hello" {
		t.Errorf("the host is back: %+v", r.Card)
	}
}

func TestCopyTaskRecordsBatchAcceptanceAndDuplicates(t *testing.T) {
	home := t.TempDir()
	st, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	const n = 75 // > 64 to exercise both batch-64 and tail paths
	base := time.Now().UTC().Truncate(time.Second)
	initial := make([]protocol.TaskRecord, n)
	revs := make([]int64, n)
	for i := range n {
		id := "tk-batch-" + string(rune('a'+i/26)) + string(rune('a'+i%26))
		initial[i] = protocol.TaskRecord{
			ID:        id,
			SessionID: "se-" + id,
			Title:     "v1",
			Status:    protocol.TaskRunning,
		}
		if i == 5 || i == 70 {
			initial[i].Acceptance = &protocol.TaskAcceptance{
				Status: protocol.TaskAccepted,
				By:     "local-reviewer",
				At:     base,
			}
		}
		revs[i] = int64(i + 1)
	}
	if err := st.CopyTaskRecords("remote-1", initial, revs); err != nil {
		t.Fatal(err)
	}

	// Second batch: update all 75 records plus duplicate IDs within the same batch.
	// - idx 5 has older acceptance -> must preserve "local-reviewer"
	// - idx 70 has newer acceptance -> must update to "remote-reviewer"
	// - idx 10 appears twice in the same batch: first with newer acceptance, second with nil -> must keep newer
	update := make([]protocol.TaskRecord, n+1)
	updateRevs := make([]int64, n+1)
	for i := range n {
		r := initial[i]
		r.Title = "v2"
		r.Acceptance = nil
		if i == 5 {
			r.Acceptance = &protocol.TaskAcceptance{Status: protocol.TaskRejected, By: "stale", At: base.Add(-time.Minute)}
		} else if i == 70 {
			r.Acceptance = &protocol.TaskAcceptance{Status: protocol.TaskRejected, By: "remote-reviewer", At: base.Add(time.Minute)}
		} else if i == 10 {
			r.Acceptance = &protocol.TaskAcceptance{Status: protocol.TaskAccepted, By: "in-batch", At: base.Add(2 * time.Minute)}
		}
		update[i] = r
		updateRevs[i] = int64(100 + i)
	}
	// Duplicate idx 10 at the end without acceptance.
	dup := initial[10]
	dup.Title = "v3-dup"
	dup.Acceptance = nil
	update[n] = dup
	updateRevs[n] = 200

	if err := st.CopyTaskRecords("remote-1", update, updateRevs); err != nil {
		t.Fatal(err)
	}
	if r, ok, err := st.TaskRecord("remote-1", initial[5].ID); err != nil || !ok || r.Acceptance == nil || r.Acceptance.By != "local-reviewer" {
		t.Fatalf("idx 5 acceptance = %+v, err=%v; want local-reviewer", r.Acceptance, err)
	}
	if r, ok, err := st.TaskRecord("remote-1", initial[70].ID); err != nil || !ok || r.Acceptance == nil || r.Acceptance.By != "remote-reviewer" {
		t.Fatalf("idx 70 acceptance = %+v, err=%v; want remote-reviewer", r.Acceptance, err)
	}
	if r, ok, err := st.TaskRecord("remote-1", initial[10].ID); err != nil || !ok || r.Title != "v3-dup" || r.Acceptance == nil || r.Acceptance.By != "in-batch" {
		t.Fatalf("idx 10 dup = title=%q acc=%+v err=%v; want v3-dup + in-batch", r.Title, r.Acceptance, err)
	}
}

func TestTaskRecordsIncrementalCacheParityAndIsolation(t *testing.T) {
	home := t.TempDir()
	st, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	var limit int64
	if err := st.db.QueryRow(`PRAGMA journal_size_limit`).Scan(&limit); err != nil {
		t.Fatal(err)
	}
	if limit != 67108864 {
		t.Fatalf("journal_size_limit = %d, want 67108864", limit)
	}

	now := time.Now().UTC().Truncate(time.Second)
	rec1 := protocol.TaskRecord{
		ServerID:  "own",
		ID:        "tk-1",
		SessionID: "se-shared",
		Title:     "first",
		Status:    protocol.TaskRunning,
		Progress:  &protocol.TaskProgress{Done: 1, Total: 3, Step: "step1"},
		PullRequests: []protocol.TaskPullRequest{{
			URL:     "https://example.com/pr/1",
			Number:  1,
			Rollout: &protocol.TaskRollout{Version: "0.1.0", SeenAt: now},
		}},
		History: []protocol.TaskEvent{{At: now, Type: "session.state", Status: protocol.TaskRunning}},
	}
	if err := st.SaveTaskRecord(rec1); err != nil {
		t.Fatal(err)
	}

	// Warm the cache via TaskRecords().
	all, err := st.TaskRecords()
	if err != nil || len(all) != 1 {
		t.Fatalf("TaskRecords cold = %d, %v", len(all), err)
	}

	// Mutate caller's returned slices/pointers to ensure isolation.
	all[0].Progress.Step = "mutated"
	all[0].PullRequests[0].Rollout.Version = "9.9.9"
	all[0].History[0].Type = "mutated"

	got, ok, err := st.TaskRecord("own", "tk-1")
	if err != nil || !ok {
		t.Fatalf("TaskRecord warm = %v, %v", ok, err)
	}
	if got.Progress.Step != "step1" || got.PullRequests[0].Rollout.Version != "0.1.0" || got.History[0].Type != "session.state" {
		t.Fatalf("cache corrupted by caller mutation: %+v", got)
	}

	// Save a second task on the same session; incremental cache update must advance rev and win TaskRecordOfSession.
	rec2 := protocol.TaskRecord{
		ServerID:  "own",
		ID:        "tk-2",
		SessionID: "se-shared",
		Title:     "second",
		Status:    protocol.TaskDone,
	}
	if err := st.SaveTaskRecord(rec2); err != nil {
		t.Fatal(err)
	}
	bySess, ok, err := st.TaskRecordOfSession("own", "se-shared")
	if err != nil || !ok || bySess.ID != "tk-2" {
		t.Fatalf("TaskRecordOfSession warm = %+v, ok=%v, err=%v; want tk-2", bySess, ok, err)
	}

	// Copy remote task and then ReplaceTaskCopy without changing revision.
	remote := protocol.TaskRecord{
		ServerID:  "peer-1",
		ID:        "tk-r1",
		SessionID: "se-r1",
		Title:     "remote v1",
		Status:    protocol.TaskDone,
	}
	if err := st.CopyTaskRecords("peer-1", []protocol.TaskRecord{remote}, []int64{42}); err != nil {
		t.Fatal(err)
	}
	if rev, err := st.TaskRevision("peer-1"); err != nil || rev != 42 {
		t.Fatalf("TaskRevision warm = %d, %v; want 42", rev, err)
	}
	remote.Acceptance = &protocol.TaskAcceptance{Status: protocol.TaskAccepted, By: "tester", At: now}
	if err := st.ReplaceTaskCopy(remote); err != nil {
		t.Fatal(err)
	}
	if r, ok, err := st.TaskRecord("peer-1", "tk-r1"); err != nil || !ok || r.Acceptance == nil || r.Acceptance.By != "tester" {
		t.Fatalf("ReplaceTaskCopy warm = %+v, ok=%v, err=%v", r, ok, err)
	}
	if rev, err := st.TaskRevision("peer-1"); err != nil || rev != 42 {
		t.Fatalf("TaskRevision after ReplaceTaskCopy = %d, %v; want 42", rev, err)
	}
	if own, err := st.OwnTaskRecords("own"); err != nil || len(own) != 2 {
		t.Fatalf("OwnTaskRecords warm = %d, %v; want 2", len(own), err)
	}

	// Re-open cold and confirm full parity with SQLite.
	st.Close()
	st2, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	defer st2.Close()
	coldAll, err := st2.TaskRecords()
	if err != nil || len(coldAll) != 3 {
		t.Fatalf("cold TaskRecords after reopen = %d, %v; want 3", len(coldAll), err)
	}
	if r, ok, err := st2.TaskRecord("peer-1", "tk-r1"); err != nil || !ok || r.Acceptance == nil || r.Acceptance.By != "tester" {
		t.Fatalf("cold TaskRecord after reopen = %+v, ok=%v, err=%v", r, ok, err)
	}
}
