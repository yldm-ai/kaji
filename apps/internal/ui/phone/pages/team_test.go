//go:build (darwin && !ios) || windows || (linux && !android)

package pages

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/apps/internal/state"
	"github.com/yldm-ai/kaji/apps/internal/ui/phone/navigation"
	orderui "github.com/yldm-ai/kaji/apps/internal/ui/phone/orders"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Tapping a bot in Team opens its conversation, also after its Activity tab was the last one looked at.
func TestTeamTapOpensTheBotsConversation(t *testing.T) {
	for name, c := range map[string]struct {
		staff []protocol.StudioEmployee
		row   string
	}{
		"a bot":                 {row: "id:bots-hub-row-luna"},
		"a bot who is on staff": {staff: []protocol.StudioEmployee{{ID: "luna", Name: "Luna", Room: "engineering"}}, row: "id:team-person-luna"},
	} {
		t.Run(name, func(t *testing.T) {
			r := startPhoneHost(t, []protocol.SessionSnapshot{controlTalk("a", 10, controlWorks)}, func(h *phoneHost) {
				h.always(protocol.MsgBotListReq, map[string]any{"bots": []protocol.Bot{{ID: "luna", Name: "Luna", Handle: "luna", Provider: "codex", HomeSessionID: "session-a"}}})
				h.always(protocol.MsgStudioStaffReq, append([]protocol.StudioEmployee{}, c.staff...))
			}, PhoneTeam)
			r.WaitFor(c.row, 5*time.Second)
			r.s.Bots.ActiveTab.Set(state.BotTabActivity)
			r.Press(c.row)
			r.Settle()
			if nav, bot, tab := r.s.ActiveNav.Get(), r.s.Bots.SelectedBotID.Get(), r.s.Bots.ActiveTab.Get(); nav != state.NavBotHub || bot != "luna" || tab != state.BotTabMessages {
				t.Fatalf("the tap led to nav %q, bot %q, tab %q", nav, bot, tab)
			}
		})
	}
}

// A bot of another computer is not known to the one the phone shows, so the tap goes to its computer first.
func TestTeamTapOpensTheBotOfAnotherComputer(t *testing.T) {
	bots := func(h *phoneHost, b protocol.Bot) {
		h.always(protocol.MsgBotListReq, map[string]any{"bots": []protocol.Bot{b}})
	}
	far := protocol.Bot{ID: "far", Name: "Luna", Handle: "luna", Provider: "codex"}
	other := &phoneHost{t: t, answers: map[string]func(json.RawMessage) (any, string){}, asked: map[string][]json.RawMessage{}}
	bots(other, far)
	srv := httptest.NewServer(http.HandlerFunc(other.serve))
	t.Cleanup(srv.Close)
	address := "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws"
	r := startPhoneHost(t, nil, func(h *phoneHost) { bots(h, protocol.Bot{ID: "near", Name: "Luna", Handle: "luna", Provider: "codex"}) }, PhoneTeam)
	r.Post(func() {
		r.s.Hosts.Set(append(r.s.Hosts.GetUntracked(), state.HostEntry{ID: "studio", Name: "Studio", URL: address}))
		r.s.RemoteSessions.Set(map[string]state.RemoteHost{"studio": {ID: "studio", Name: "Studio", Status: state.RemoteOnline, Bots: []protocol.Bot{far}}})
	})
	row := "id:team-person-" + state.RemoteHostKey("studio", "far")
	r.WaitFor(row+" >> text:Studio · Free", 5*time.Second)
	r.Press(row)
	r.WaitUntil(10*time.Second, func() bool {
		return r.s.ActiveHostID.GetUntracked() == "studio" && r.s.Bots.SelectedBotID.GetUntracked() == "far"
	})
}

// Projects and bots are two lists. Each has its own search and its own plus.
func TestTeamKeepsProjectsAndBotsApart(t *testing.T) {
	r := startPhoneHost(t, []protocol.SessionSnapshot{controlTalk("a", 10, controlWorks)}, func(h *phoneHost) {
		h.always(protocol.MsgBotListReq, map[string]any{"bots": []protocol.Bot{{ID: "luna", Name: "Luna", Handle: "luna", Provider: "codex"}}})
	}, PhoneTeam)
	shows := func(there, gone []string) {
		t.Helper()
		for _, id := range there {
			r.WaitFor("id:"+id, 5*time.Second)
		}
		for _, id := range gone {
			r.WaitForGone("id:"+id, 5*time.Second)
		}
	}
	bots := []string{"bots-hub-row-luna", "team-orders", "bots-add-open"}
	projects := []string{"team-project-kaji", "team-projects-add-header"}
	shows(bots, projects)
	r.Press("id:team-show-projects")
	shows(projects, bots)

	r.Press("id:team-search")
	r.Type("id:team-search-field", "nothing like it")
	shows(nil, []string{"team-project-kaji"})
	r.Clear("id:team-search-field")
	r.Type("id:team-search-field", "KAJ")
	shows([]string{"team-project-kaji"}, nil)
	// The words were for the projects.
	r.Press("id:team-show-bots")
	shows(bots, append(projects, "team-search-field"))
}

// A row says what a bot's item waits for: the owner, or the bot that was asked.
func TestTeamSaysWhatABlockedBotWaitsFor(t *testing.T) {
	r := startPhoneHost(t, nil, func(h *phoneHost) {
		h.always(protocol.MsgBotListReq, map[string]any{"bots": []protocol.Bot{
			{ID: "kai", Name: "Kai", Handle: "kai", Provider: "codex", IsPrimary: true, WaitingOn: "luna"},
			{ID: "luna", Name: "Luna", Handle: "luna", Provider: "codex", NeedsYouCount: 2, WaitingOn: "milo"},
			{ID: "milo", Name: "Milo", Handle: "milo", Provider: "codex", WaitingOn: "luna"},
		}})
	}, PhoneTeam)
	r.WaitFor("id:team-primary >> text:Waiting for Luna to answer", 5*time.Second)
	r.WaitFor("id:bots-hub-row-milo >> text:Waiting for Luna to answer", 5*time.Second)
	r.WaitFor("id:bots-hub-row-luna >> text:2 items need you", 5*time.Second)
}

// The primary bot is in no list below its row, so the row says what its own conversation asks.
func TestTeamSaysWhatThePrimaryBotAsks(t *testing.T) {
	r := startPhoneHost(t, []protocol.SessionSnapshot{controlTalk("a", 10, controlWorks)}, func(h *phoneHost) {
		h.always(protocol.MsgBotListReq, map[string]any{"bots": []protocol.Bot{{ID: "kai", Name: "Kai", Handle: "kai", Provider: "codex", IsPrimary: true, HomeSessionID: "session-a"}}})
	}, PhoneTeam)
	r.WaitFor("id:team-primary >> text:"+locales.BotsSettingsPrimaryBot(r.s.Scope), 5*time.Second)
	set := func(change ...func(*protocol.SessionSnapshot)) {
		r.Post(func() {
			a := controlTalk("a", 10, change...)
			a.WorkspaceID = r.s.Sessions.GetUntracked()[0].WorkspaceID
			r.s.Sessions.Set([]protocol.SessionSnapshot{a})
		})
	}
	set(func(a *protocol.SessionSnapshot) {
		a.PendingQuestions = []protocol.SessionQuestionRequest{{ID: "q", SessionID: a.ID, Kind: "question", Questions: []protocol.SessionQuestionItem{{Question: "Which region?"}}, CreatedAt: a.UpdatedAt}}
	})
	r.WaitFor("id:team-primary >> text:"+locales.PhWorkWaitsAnswer(r.s.Scope, "Which region?"), 5*time.Second)
	set()
	r.WaitFor("id:team-primary >> text:"+locales.BotsSettingsPrimaryBot(r.s.Scope), 5*time.Second)
}

// The numbers on a project's card and on its page follow the sessions in it, not its workspaces.
func TestTeamProjectCountsItsWork(t *testing.T) {
	for place, page := range map[string]func(*core.Scope, *state.AppState, *orderui.PhoneStudio) core.Node{
		"id:team-project-kaji": PhoneTeam,
		"id:team-project-detail-kaji": func(cx *core.Scope, app *state.AppState, s *orderui.PhoneStudio) core.Node {
			return PhoneTeamDetail(cx, app, s, teamProjectPrefix+"kaji")
		},
	} {
		t.Run(place, func(t *testing.T) {
			talk := func(id, workspace string, archived bool) protocol.SessionSnapshot {
				s := controlTalk(id, 10, controlWorks)
				s.WorkspaceID, s.Archived = workspace, archived
				return s
			}
			r := startPhoneHost(t, []protocol.SessionSnapshot{controlTalk("a", 10, controlWorks)}, nil, page)
			if r.Exists("id:team-show-projects") {
				r.Press("id:team-show-projects")
			}
			r.WaitFor(place+" >> text:1 session", 5*time.Second)
			here := r.s.Sessions.GetUntracked()[0].WorkspaceID
			r.s.Sessions.Set([]protocol.SessionSnapshot{talk("a", here, false), talk("b", here, false), talk("c", here, true), talk("d", "elsewhere", false)})
			r.WaitFor(place+" >> text:2 sessions", 5*time.Second)
			// A workspace without a session is no work.
			r.s.Workspaces.Set(append([]protocol.Workspace{{ID: "empty", ProjectID: "kaji"}}, r.s.Workspaces.GetUntracked()...))
			r.Settle()
			r.WaitFor(place+" >> text:2 sessions", 5*time.Second)
		})
	}
}

// A card names only the work that a project has, projects that somebody works in come first, and with several computers the page says whose projects these are.
func TestTeamProjectsShowOnlyWhatTheyHave(t *testing.T) {
	r := startPhoneHost(t, []protocol.SessionSnapshot{controlTalk("a", 10, controlWorks)}, nil, PhoneTeam)
	r.Press("id:team-show-projects")
	r.WaitFor("id:team-project-kaji >> id:team-project-metric-sessions", 5*time.Second)
	r.Post(func() {
		r.s.Projects.Set(append([]protocol.Project{{ID: "quiet", Name: "Quiet", Path: "/src/quiet"}}, r.s.Projects.GetUntracked()...))
	})
	r.WaitFor("id:team-project-quiet", 5*time.Second)
	for _, none := range []string{"id:team-project-quiet >> id:team-project-metric-sessions", "id:team-project-kaji >> id:team-project-metric-tasks", "id:team-project-kaji >> id:team-project-metric-chat", "id:team-project-kaji >> id:team-project-metric-ops", "id:team-projects-computer"} {
		if r.Exists(none) {
			t.Errorf("%s shows", none)
		}
	}
	if busy, quiet := r.Find("id:team-project-kaji").WindowFrame().Origin.Y, r.Find("id:team-project-quiet").WindowFrame().Origin.Y; busy >= quiet {
		t.Errorf("the project with a session is at %v, below the one without at %v", busy, quiet)
	}
	r.Post(func() {
		r.s.Hosts.Set(append(r.s.Hosts.GetUntracked(), state.HostEntry{ID: "studio", Name: "Studio"}))
	})
	r.WaitFor("id:team-projects-computer", 5*time.Second)
	r.WaitFor("id:team-projects >> text:"+r.s.ActiveHostName(), 5*time.Second)
}

func testTeamPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 32, 32))
	for y := range 32 {
		for x := range 32 {
			img.Set(x, y, color.RGBA{R: 0x0e, G: 0x7a, B: 0xe6, A: 0xff})
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// Team projects on the phone show each project's own SVG or PNG icon, falling back to its initial letter when none exists.
func TestTeamProjectIcons(t *testing.T) {
	svgBytes := []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 32"><rect width="32" height="32" rx="7" fill="#7c3aed"/></svg>`)
	pngBytes := testTeamPNG(t)
	projects := []protocol.Project{
		{ID: "web", Name: "Acme Web", Path: "/src/acme-web"},
		{ID: "mobile", Name: "Acme Mobile", Path: "/src/acme-mobile"},
		{ID: "notes", Name: "Notes", Path: "/src/notes"},
	}
	setup := func(h *phoneHost) {
		h.always(protocol.MsgDirectoryChangesReq, protocol.DirectoryChangesResponse{
			Mode:     protocol.DirectoryModeSnapshot,
			Projects: projects,
		})
		h.answer(protocol.MsgProjectIconReq, func(raw json.RawMessage) (any, string) {
			var req protocol.ProjectIconRequest
			_ = json.Unmarshal(raw, &req)
			switch req.ProjectID {
			case "web":
				return protocol.ProjectIconResponse{Path: "public/favicon.svg", MimeType: protocol.ProjectIconSVG, Data: svgBytes}, ""
			case "mobile":
				return protocol.ProjectIconResponse{Path: "assets/avatar.png", MimeType: protocol.ProjectIconPNG, Data: pngBytes}, ""
			default:
				return protocol.ProjectIconResponse{}, ""
			}
		})
	}
	r := startPhoneHost(t, nil, setup, PhoneTeam)
	r.Press("id:team-show-projects")
	r.WaitFor("id:team-project-icon-web", 5*time.Second)
	r.WaitFor("id:team-project-icon-mobile", 5*time.Second)
	r.WaitFor("id:team-project-initial-notes >> text:N", 5*time.Second)
	if r.Exists("id:team-project-icon-notes") {
		t.Fatal("project without an icon rendered an icon node")
	}

	detail := startPhoneHost(t, nil, setup, func(cx *core.Scope, app *state.AppState, s *orderui.PhoneStudio) core.Node {
		return PhoneTeamDetail(cx, app, s, teamProjectPrefix+"web")
	})
	detail.WaitFor("id:team-project-detail-icon-web", 5*time.Second)
}

// The card of a project is a surface as other cards are: on glass its path could not be read.
func TestTeamProjectCardIsOpaque(t *testing.T) {
	r := startPhoneHost(t, []protocol.SessionSnapshot{controlTalk("a", 10, controlWorks)}, nil, PhoneTeam)
	r.Press("id:team-show-projects")
	r.WaitFor("id:team-project-kaji", 5*time.Second)
	style := r.Find("id:team-project-kaji").Style
	if _, _, _, a := style.Background.Components(); style.Glass != core.GlassNone || a != 1 {
		t.Errorf("the card has the glass %v on the background %v", style.Glass, style.Background)
	}
}

// TestALateHireLeavesTheNextPageOpen hires somebody on a slow host and goes on to another page before the answer.
func TestALateHireLeavesTheNextPageOpen(t *testing.T) {
	for name, c := range map[string]struct {
		leaves bool
		shows  navigation.PhoneRoute
	}{
		"on the page":     {false, navigation.PhoneRoute{}},
		"on another page": {true, navigation.PhoneRoute{Page: navigation.PhoneTeamDetail, ID: teamGroups}},
	} {
		t.Run(name, func(t *testing.T) {
			answer := make(chan struct{})
			r := startPhoneHost(t, nil, func(h *phoneHost) {
				h.answer(protocol.MsgStudioEmployReq, func(json.RawMessage) (any, string) {
					<-answer
					return protocol.StudioEmployee{ID: "mira", Name: "Mira", Room: "product"}, ""
				})
			}, func(cx *core.Scope, app *state.AppState, s *orderui.PhoneStudio) core.Node {
				return PhoneTeamDetail(cx, app, s, teamHire)
			})
			nav := navigation.Of(r.s.Shell)
			nav.SelectMobileTab(navigation.MobileTabTeam)
			nav.OpenPhoneDetail(navigation.PhoneTeamDetail, teamHire)
			for _, id := range []string{"id:studio-worker-provider", "id:studio-worker-model"} {
				if !r.Find(id).Input.NoAutoCorrect {
					t.Errorf("%s corrects the ID that is typed", id)
				}
			}
			r.Type("id:studio-name", "Mira")
			r.Type("id:studio-skill", "Research")
			r.WaitUntil(5*time.Second, func() bool { return r.Enabled("id:studio-save-employee") })
			r.Press("id:studio-save-employee")
			r.WaitUntil(5*time.Second, func() bool { return len(r.host.got(protocol.MsgStudioEmployReq)) == 1 })
			if c.leaves {
				nav.MobileBack()
				nav.OpenPhoneDetail(navigation.PhoneTeamDetail, teamGroups)
			}
			close(answer)
			r.WaitUntil(5*time.Second, func() bool { return !r.s.Shell.Studio.GetUntracked().Busy.GetUntracked() })
			r.Settle()
			if top := nav.PhoneTop(); !top.Same(c.shows) {
				t.Errorf("the page on top is %v %q", top.Page, top.ID)
			}
		})
	}
}
