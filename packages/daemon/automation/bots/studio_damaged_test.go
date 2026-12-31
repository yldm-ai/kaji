//go:build !js

package bots

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"

	"github.com/yldm-ai/kaji/packages/daemon/agents/session"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// damagedStudio is a company of which employees were hired and their records damaged afterwards.
func damagedStudio(t *testing.T, employees ...protocol.StudioEmployee) *Service {
	t.Helper()
	home := t.TempDir()
	st, err := store.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	db, err := sql.Open("sqlite", "file:"+filepath.Join(home, "kaji.db")+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, e := range employees {
		if err := st.SaveStudioEmployee(e); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`UPDATE studio_employees SET data = '{' WHERE id = ?`, e.ID); err != nil {
			t.Fatal(err)
		}
	}
	s := NewService(Deps{HomeDir: home, Store: st, Config: func() protocol.DaemonConfig { return protocol.DaemonConfig{DefaultProvider: "demo"} }})
	// A queued order starts no session, but needs somebody who could.
	s.deps.Sessions = &session.Manager{}
	s.deps.CreateWorkspace = func(context.Context, protocol.CreateWorkspaceRequest) (protocol.CreateWorkspaceResponse, error) {
		return protocol.CreateWorkspaceResponse{}, errors.New("no checkouts in this test")
	}
	return s
}

func keepsDamaged(t *testing.T, s *Service, want ...protocol.StudioEmployee) {
	t.Helper()
	_, unreadable, err := s.deps.Store.StudioRoster()
	if err != nil || len(unreadable) != len(want) {
		t.Fatalf("damaged records = %+v, %v, want %+v", unreadable, err, want)
	}
	for i := range want {
		if unreadable[i] != want[i] {
			t.Errorf("damaged record %+v became %+v", want[i], unreadable[i])
		}
	}
}

// The desk of a person whose record cannot be read is not free: the next one is given out, to people who are hired and to those a team recruits.
func TestDamagedEmployeeKeepsTheDesk(t *testing.T) {
	upstairs := protocol.StudioEmployee{ID: "b", Room: "engineering", Level: 1, Upper: true, Seat: 1}
	ground := protocol.StudioEmployee{ID: "a", Room: "engineering", Seat: 1}
	s := damagedStudio(t, upstairs, ground)
	hire := protocol.StudioEmployee{Room: "engineering", Name: "Ari", Skill: "Tools"}
	for level := range 2 {
		hire.Level = level
		if e, err := s.Employ(hire); err != nil || e.Seat != 2 {
			t.Fatalf("hired on floor %d at %+v, %v", level+1, e, err)
		}
	}
	taken := hire
	taken.Seat = 1
	if _, err := s.Employ(taken); err == nil || err.Error() != "seat already occupied" {
		t.Errorf("hired at the desk of the damaged record: %v", err)
	}
	b, err := s.CreateBot(protocol.BotCreateRequest{Name: "Ada", Provider: "demo"})
	if err != nil {
		t.Fatal(err)
	}
	ws, err := s.deps.Store.SaveWorkspace(protocol.Workspace{ID: "ws-1", Cwd: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	item, err := s.deps.Store.SaveBotItem(protocol.BotItem{ID: "studio-hire", BotID: b.ID, WorkspaceID: ws.ID, Title: "Logo", Status: protocol.BotItemInProgress, Source: "studio", Studio: &protocol.StudioMission{Room: "engineering", Seats: 2, Hires: []protocol.StudioHire{{Role: "Engineer", Task: "a"}, {Role: "Reviewer", Task: "b"}}}})
	if err != nil {
		t.Fatal(err)
	}
	run := studioRun{s: s, ctx: t.Context(), ws: ws, bot: b, item: item}
	if err := run.staffTeam(); err != nil {
		t.Fatalf("a team could not be recruited: %v", err)
	}
	staff, err := s.StudioStaff()
	if err != nil || len(staff) != 3 {
		t.Fatalf("staff = %+v, %v", staff, err)
	}
	keepsDamaged(t, s, upstairs, ground)
}

// A department whose head cannot be read gets no second head, and no bot is made for one with each order.
func TestDamagedLeadKeepsTheSeat(t *testing.T) {
	profile := protocol.DefaultStudioProfile()
	var leads []protocol.StudioEmployee
	for i, stage := range protocol.StudioCycle {
		if level := profile.StageLevel(i); stage.Room == "design" {
			leads = append(leads, protocol.StudioEmployee{ID: "lead", Room: stage.Room, Level: level, Upper: level > 0})
		}
	}
	s := damagedStudio(t, leads...)
	t.Cleanup(s.studio.Wait)
	b, err := s.CreateBot(protocol.BotCreateRequest{Name: "Ada", Provider: "demo"})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"lead", b.ID} {
		if err := s.registerLead(protocol.Bot{ID: id, Name: "Ada"}, leads[0].Room, leads[0].Level, nil); err != nil {
			t.Errorf("the lead %s starts work: %v", id, err)
		}
	}
	count := func() int {
		list, err := s.deps.Store.ListBots()
		if err != nil {
			t.Fatal(err)
		}
		return len(list)
	}
	order := protocol.StudioOrder{Company: true, Enqueue: true, RecruitHeads: true, Room: "product", Brief: "Ship sign-in", BotID: b.ID}
	if _, err := s.StudioOrder(t.Context(), order); err != nil {
		t.Fatal(errors.Join(errors.New("an order with a damaged head"), err))
	}
	first := count()
	if _, err := s.StudioOrder(t.Context(), order); err != nil || count() != first {
		t.Errorf("%d bots became %d with the next order, %v", first, count(), err)
	}
	keepsDamaged(t, s, leads...)
}
