package state

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestMentionProject offers the other projects by name and attaches one with the places the session reads it at.
func TestMentionProject(t *testing.T) {
	app, s, _ := startSurfaceApp(t)
	shop := protocol.Project{ID: "shop", Name: "Shop", Path: "/code/shop", DefaultBranch: "main", RemoteURL: "https://user:secret@example.com/shop.git"}
	s.Projects.Set([]protocol.Project{{ID: "own", Name: "Own"}, shop, {ID: "api", Name: "api"}})
	s.Workspaces.Set([]protocol.Workspace{
		{ID: "a", ProjectID: "own", Cwd: "/a"},
		{ID: "main", ProjectID: "shop", Title: "Main", Cwd: "/code/shop"},
		{ID: "cart", ProjectID: "shop", Title: "Cart", Cwd: "/code/shop-cart", Branch: "feat/cart"},
		{ID: "gone", ProjectID: "shop", Title: "Gone", Cwd: "/code/shop-gone", Archived: true},
	})
	s.SelectWorkspace("a")
	app.Settle()
	var names []string
	for _, p := range s.ProjectMentions() {
		names = append(names, p.Name)
	}
	if !slices.Equal(names, []string{"api", "Shop"}) {
		t.Fatalf("the projects are %q", names)
	}
	s.MentionProject(shop)
	s.MentionProject(shop)
	atts := s.PendingAttachments.GetUntracked()
	if len(atts) != 1 || atts[0].Name != "@Shop" || atts[0].Type != protocol.AttachmentPRContext {
		t.Fatalf("attached %+v", atts)
	}
	text := atts[0].Data
	for _, want := range []string{"/code/shop on this computer", "default branch is main", "\n- \"Cart\" at /code/shop-cart on branch feat/cart"} {
		if !strings.Contains(text, want) {
			t.Errorf("%q is missing in %q", want, text)
		}
	}
	for _, not := range []string{"Gone", "secret", "\"Main\""} {
		if strings.Contains(text, not) {
			t.Errorf("%q is in %q", not, text)
		}
	}
}

// TestMentionMessage finds messages of the conversation by their words, the newest first, and quotes the user's own apart from an answer.
func TestMentionMessage(t *testing.T) {
	app, s, _ := startSurfaceApp(t)
	s.SelectWorkspace("a")
	app.Settle()
	row := func(seq int64, kind protocol.TimelineItemType, id, text string) protocol.TimelineRow {
		return protocol.TimelineRow{SessionID: "session-a", Sequence: seq, Item: protocol.TimelineItem{Type: kind, ID: id, Text: text}}
	}
	long := strings.Repeat("words before it ", 20) + "**Retry** after a second"
	busy := row(5, protocol.TimelineAssistantMessage, "m5", "retry, being written")
	busy.Item.Streaming = true
	s.TimelineSignal("session-a").Set([]protocol.TimelineRow{
		row(1, protocol.TimelineUserMessage, "m1", "Why does the retry fail?"),
		row(2, protocol.TimelineToolCall, "m2", "retry"),
		row(3, protocol.TimelineAssistantMessage, "m3", long),
		row(4, protocol.TimelineUserMessage, "m4", "Thanks"),
		busy,
	})
	if got := s.MessageMentions("r"); got != nil {
		t.Fatalf("one letter finds %+v", got)
	}
	found := s.MessageMentions("Retry")
	if len(found) != 2 || found[0].ItemID != "m3" || found[0].Own || found[1].ItemID != "m1" || !found[1].Own {
		t.Fatalf("found %+v", found)
	}
	if e := found[0].Excerpt; !strings.HasPrefix(e, "…") || !strings.HasSuffix(e, "Retry after a second") {
		t.Fatalf("the row shows %q", e)
	}
	s.MentionMessage(found[0])
	s.MentionMessage(found[1])
	atts := s.PendingAttachments.GetUntracked()
	if len(atts) != 2 || atts[0].Type != protocol.AttachmentResponseQuote || atts[0].Path != "m3" || atts[0].Data != long {
		t.Fatalf("attached %+v", atts)
	}
	if a := atts[1]; a.Type != protocol.AttachmentPRContext || !strings.Contains(a.Data, "message of theirs") || !strings.HasSuffix(a.Data, "> Why does the retry fail?") {
		t.Fatalf("the user's own message became %+v", a)
	}
}

// TestMentionChatMatch adds messages that the conversation search found, one from this computer and one from another.
func TestMentionChatMatch(t *testing.T) {
	app, s, _ := startSurfaceApp(t)
	s.SelectWorkspace("a")
	s.ActiveNav.Set(NavWorkspace)
	app.Settle()
	here := ChatMatch{ChatSearchMatch: protocol.ChatSearchMatch{SessionID: "se-9", SessionTitle: "Checkout", Sequence: 7, ItemType: string(protocol.TimelineUserMessage), MatchKind: protocol.SearchKindMessage, Snippet: "keep the\n cart", Timestamp: time.Date(2026, 5, 4, 3, 2, 0, 0, time.UTC)}}
	there := here
	there.HostID, there.HostName, there.ItemType = "h1", "Studio", string(protocol.TimelineAssistantMessage)
	title := here
	title.MatchKind = protocol.SearchKindTitle
	if !s.CanMentionChatMatch(here) || !s.CanMentionChatMatch(there) || s.CanMentionChatMatch(title) {
		t.Fatal("not just the messages can be added")
	}
	s.MentionChatMatch(here)
	s.MentionChatMatch(there)
	atts := s.PendingAttachments.GetUntracked()
	if len(atts) != 2 {
		t.Fatalf("attached %+v", atts)
	}
	for _, want := range []string{`"Checkout"`, "by the user on 2026-05-04 03:02 UTC", "\n> keep the cart\n", `sessionId "se-9"`} {
		if !strings.Contains(atts[0].Data, want) {
			t.Errorf("%q is missing in %q", want, atts[0].Data)
		}
	}
	if text := atts[1].Data; !strings.Contains(text, `by the agent on 2026-05-04 03:02 UTC on the computer "Studio"`) || strings.Contains(text, "get_session_activity") {
		t.Errorf("the message of the other computer became %q", text)
	}
	s.SelectedSessionID.Set("")
	if s.CanMentionChatMatch(here) {
		t.Fatal("a message can be added without a conversation")
	}
}
