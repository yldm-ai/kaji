package phone

import (
	"testing"

	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestRowWorkKeepsTheHandleBesideTheBotName(t *testing.T) {
	const title = "Kaji (@kaji)"
	row := state.ControlRow{Bot: protocol.Bot{Name: "Kaji", Handle: "kaji"}, Session: protocol.SessionSnapshot{Title: title}}
	check := func(want string) {
		t.Helper()
		if got := RowWork(row); got != want {
			t.Fatalf("work beside %q is %q, want %q", RowName(row), got, want)
		}
	}
	check("@kaji")
	row.Staff.Name = "Lin"
	check(title)
	row.Staff.Name = ""
	row.Mission.Title = "Count books"
	check("Count books")
	row.Mission.Title = ""
	row.Session.Title = "[Books] " + title
	check(row.Session.Title)
	row.Session.Title = "Kaji (@other)"
	check(row.Session.Title)
}

func TestSpaceWork(t *testing.T) {
	for _, c := range []struct {
		name    string
		space   protocol.Workspace
		session string
		want    string
	}{
		{"named after its branch", protocol.Workspace{Title: "main", Branch: "main", TitleSource: protocol.TitleSourceAuto}, "Fix the login", "Fix the login"},
		{"named after its folder", protocol.Workspace{Title: "notes", Cwd: "/src/notes"}, "Fix the login", "Fix the login"},
		{"named by the user", protocol.Workspace{Title: "main", Branch: "main", TitleSource: protocol.TitleSourceUser}, "Fix the login", "main"},
		{"named by a model", protocol.Workspace{Title: "Login", Branch: "main", TitleSource: protocol.TitleSourceAuto}, "Fix the login", "Login"},
		{"nothing asked yet", protocol.Workspace{Title: "main", Branch: "main"}, protocol.DefaultSessionTitle, "main"},
		{"no session", protocol.Workspace{Title: "main", Branch: "main"}, "", "main"},
		{"no title", protocol.Workspace{Branch: "main"}, "Fix the login", "Fix the login"},
	} {
		if got := SpaceWork(c.space, protocol.SessionSnapshot{Title: c.session}); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}
