package state

import (
	"cmp"
	"context"
	"io"
	"mime"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// BoardsState holds the Kanban boards that dispatch work (Alma's boards with session chats) as the daemon keeps them: each project's boards, each board's cards, and the board the Fleet screen shows.
type BoardsState struct {
	app *AppState
	// byProject maps project ID to its boards; byBoard maps board ID to its cards.
	byProject   *core.Signal[map[string][]protocol.Board]
	byBoard     *core.Signal[map[string][]protocol.BoardCard]
	cardByID    *core.Memo[map[string]protocol.BoardCard]
	columnCards *core.Memo[boardColumnCards]
	// ProjectID and BoardID pick the board the Fleet screen's Kanban view shows; empty follows the selected workspace's project and its first board.
	ProjectID *core.Signal[string]
	BoardID   *core.Signal[string]
	// Column is the one column a compact window shows.
	Column *core.Signal[protocol.WorkspaceBoardStatus]
	// loads are the boards being loaded, each with the changes that arrived since it began.
	loads []*boardLoad
	// unread is the project whose boards could not be read last.
	unread *core.Signal[string]
	// asked are the cards whose start the daemon has not answered yet.
	asked map[string]bool
}

type boardLoad struct{ changes []protocol.BoardChanged }

type boardColumnCards struct {
	byStatus map[protocol.WorkspaceBoardStatus][]protocol.BoardCard
}

func newBoardsState(cx *core.Scope, s *AppState) *BoardsState {
	b := &BoardsState{
		app:       s,
		byProject: core.NewSignalFunc(cx, map[string][]protocol.Board(nil), nil),
		byBoard:   core.NewSignalFunc(cx, map[string][]protocol.BoardCard(nil), nil),
		ProjectID: core.NewSignal(cx, ""),
		unread:    core.NewSignal(cx, ""),
		BoardID:   core.NewSignal(cx, ""),
		Column:    core.NewSignal(cx, protocol.BoardTodo),
	}
	b.cardByID = core.NewMemoFunc(cx, func() map[string]protocol.BoardCard {
		byBoard := b.byBoard.Get()
		if len(byBoard) == 0 {
			return nil
		}
		total := 0
		for _, cards := range byBoard {
			total += len(cards)
		}
		if total == 0 {
			return nil
		}
		out := make(map[string]protocol.BoardCard, total)
		for _, cards := range byBoard {
			for i := range cards {
				out[cards[i].ID] = cards[i]
			}
		}
		return out
	}, nil)
	b.columnCards = core.NewMemoFunc(cx, func() boardColumnCards {
		bd, ok := b.Current()
		if !ok {
			return boardColumnCards{}
		}
		cards := b.Cards(bd.ID)
		if len(cards) == 0 {
			return boardColumnCards{}
		}
		counts := make(map[protocol.WorkspaceBoardStatus]int, 4)
		for i := range cards {
			counts[cards[i].Status]++
		}
		slab := make([]protocol.BoardCard, len(cards))
		grouped := make(map[protocol.WorkspaceBoardStatus][]protocol.BoardCard, len(counts))
		off := 0
		for st, n := range counts {
			grouped[st] = slab[off : off : off+n]
			off += n
		}
		for i := range cards {
			st := cards[i].Status
			grouped[st] = append(grouped[st], cards[i])
		}
		return boardColumnCards{byStatus: grouped}
	}, nil)
	return b
}

// CurrentProjectID is the project whose board the Fleet screen shows: the picked one while the host has it, else the selected workspace's, else the first project (tracked).
func (b *BoardsState) CurrentProjectID() string {
	if id := b.ProjectID.Get(); id != "" && slices.ContainsFunc(b.app.Projects.Get(), func(p protocol.Project) bool { return p.ID == id }) {
		return id
	}
	if ws := b.app.SelectedWorkspace(); ws != nil && ws.ProjectID != "" {
		return ws.ProjectID
	}
	if projects := b.app.Projects.Get(); len(projects) > 0 {
		return projects[0].ID
	}
	return ""
}

// Boards returns a project's boards as last loaded (tracked).
func (b *BoardsState) Boards(projectID string) []protocol.Board {
	return b.byProject.Get()[projectID]
}

// Current returns the board the Fleet screen shows, if its project's boards are loaded (tracked).
func (b *BoardsState) Current() (protocol.Board, bool) {
	list := b.Boards(b.CurrentProjectID())
	if len(list) == 0 {
		return protocol.Board{}, false
	}
	if id := b.BoardID.Get(); id != "" {
		for _, bd := range list {
			if bd.ID == id {
				return bd, true
			}
		}
	}
	return list[0], true
}

func (b *BoardsState) currentUntracked() (bd protocol.Board, ok bool) {
	b.app.Scope.Untrack(func() { bd, ok = b.Current() })
	return bd, ok
}

// Cards returns a board's cards in column order (tracked).
func (b *BoardsState) Cards(boardID string) []protocol.BoardCard {
	return b.byBoard.Get()[boardID]
}

// ColumnCards returns the current board's cards in one column, by order (tracked).
func (b *BoardsState) ColumnCards(status protocol.WorkspaceBoardStatus) []protocol.BoardCard {
	if b.columnCards != nil {
		return b.columnCards.Get().byStatus[status]
	}
	bd, ok := b.Current()
	if !ok {
		return nil
	}
	cards := b.Cards(bd.ID)
	var out []protocol.BoardCard
	for i := range cards {
		if cards[i].Status == status {
			out = append(out, cards[i])
		}
	}
	return out
}

// CardForWorkspace returns the loaded card a workspace was started for (tracked).
func (b *BoardsState) CardForWorkspace(ws protocol.Workspace) (protocol.BoardCard, bool) {
	if ws.BoardCardID == "" {
		return protocol.BoardCard{}, false
	}
	if b.cardByID != nil {
		c, ok := b.cardByID.Get()[ws.BoardCardID]
		return c, ok
	}
	for _, cards := range b.byBoard.Get() {
		for _, c := range cards {
			if c.ID == ws.BoardCardID {
				return c, true
			}
		}
	}
	return protocol.BoardCard{}, false
}

// TodoCardsForComposer lists the To do cards of the selected workspace's project, for the composer's Boards menu (tracked).
func (b *BoardsState) TodoCardsForComposer() []protocol.BoardCard {
	ws := b.app.SelectedWorkspace()
	if ws == nil || ws.ProjectID == "" {
		return nil
	}
	boards := b.Boards(ws.ProjectID)
	if len(boards) == 0 {
		return nil
	}
	byBoard := b.byBoard.Get()
	n := 0
	for i := range boards {
		cards := byBoard[boards[i].ID]
		for j := range cards {
			if cards[j].Status == protocol.BoardTodo && !cards[j].Started() {
				n++
			}
		}
	}
	if n == 0 {
		return nil
	}
	out := make([]protocol.BoardCard, 0, n)
	for i := range boards {
		cards := byBoard[boards[i].ID]
		for j := range cards {
			if cards[j].Status == protocol.BoardTodo && !cards[j].Started() {
				out = append(out, cards[j])
			}
		}
	}
	return out
}

// Unread reports whether the boards of a project could not be read at the last attempt (tracked).
func (b *BoardsState) Unread(projectID string) bool {
	return projectID != "" && b.unread.Get() == projectID
}

// Refresh loads the Fleet screen's project boards and the cards of each.
func (b *BoardsState) Refresh() {
	b.Load(core.Untracked(b.app.Scope, b.CurrentProjectID))
}

// Load fetches a project's boards, the daemon creating its default board on first use, and the cards of each.
func (b *BoardsState) Load(projectID string) {
	cl := b.app.Client()
	if cl == nil || projectID == "" {
		return
	}
	load := &boardLoad{}
	b.loads = append(b.loads, load)
	if b.unread.GetUntracked() == projectID {
		b.unread.Set("")
	}
	done := func() { b.loads = slices.DeleteFunc(b.loads, func(l *boardLoad) bool { return l == load }) }
	failed := func(err error) {
		b.app.Scope.Post(func() {
			done()
			b.unread.Set(projectID)
			b.app.NotifyError(err.Error())
		})
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		boards, err := cl.ListBoards(ctx, projectID)
		if err != nil {
			failed(err)
			return
		}
		cards := make(map[string][]protocol.BoardCard, len(boards))
		for _, bd := range boards {
			res, err := cl.ListBoardCards(ctx, bd.ID)
			if err != nil {
				failed(err)
				return
			}
			cards[bd.ID] = res.Cards
		}
		b.app.Scope.Post(func() {
			done()
			b.app.Scope.Batch(func() {
				b.setBoards(projectID, boards)
				for id, list := range cards {
					b.setCards(id, list)
				}
				// The boards are read one after the other, so a change can be newer than what was read.
				for _, ev := range load.changes {
					b.show(ev)
				}
			})
		})
	}()
}

// apply shows a board.changed event, now and again after the boards that are being loaded.
func (b *BoardsState) apply(ev protocol.BoardChanged) {
	if ev.BoardID == "" {
		return
	}
	for _, l := range b.loads {
		l.changes = append(l.changes, ev)
	}
	b.show(ev)
}

// show puts a change on the boards: the board's new settings, its changed and deleted cards, or the board gone.
func (b *BoardsState) show(ev protocol.BoardChanged) {
	if ev.Deleted {
		for projectID, list := range b.byProject.GetUntracked() {
			if i := slices.IndexFunc(list, func(bd protocol.Board) bool { return bd.ID == ev.BoardID }); i >= 0 {
				b.setBoards(projectID, slices.Delete(slices.Clone(list), i, i+1))
				if len(list) == 1 && projectID == core.Untracked(b.app.Scope, b.CurrentProjectID) {
					// The daemon gives a project without a board a new one when it is asked for them.
					b.Load(projectID)
				}
			}
		}
		b.setCards(ev.BoardID, nil)
		return
	}
	if ev.Board != nil {
		list := slices.Clone(b.byProject.GetUntracked()[ev.Board.ProjectID])
		if i := slices.IndexFunc(list, func(bd protocol.Board) bool { return bd.ID == ev.BoardID }); i >= 0 {
			list[i] = *ev.Board
		} else {
			list = append(list, *ev.Board)
		}
		b.setBoards(ev.Board.ProjectID, list)
	}
	if len(ev.Cards) == 0 && len(ev.DeletedCardIDs) == 0 {
		return
	}
	cards := slices.Clone(b.byBoard.GetUntracked()[ev.BoardID])
	if len(ev.DeletedCardIDs) > 4 {
		delSet := make(map[string]struct{}, len(ev.DeletedCardIDs))
		for _, id := range ev.DeletedCardIDs {
			delSet[id] = struct{}{}
		}
		cards = slices.DeleteFunc(cards, func(c protocol.BoardCard) bool { _, ok := delSet[c.ID]; return ok })
	} else if len(ev.DeletedCardIDs) > 0 {
		cards = slices.DeleteFunc(cards, func(c protocol.BoardCard) bool { return slices.Contains(ev.DeletedCardIDs, c.ID) })
	}
	if len(ev.Cards) > 4 && len(cards) > 8 {
		byID := make(map[string]int, len(cards))
		for i := range cards {
			byID[cards[i].ID] = i
		}
		for i := range ev.Cards {
			c := ev.Cards[i]
			if idx, ok := byID[c.ID]; ok {
				cards[idx] = c
			} else {
				byID[c.ID] = len(cards)
				cards = append(cards, c)
			}
		}
	} else {
		for i := range ev.Cards {
			c := ev.Cards[i]
			found := false
			for j := range cards {
				if cards[j].ID == c.ID {
					cards[j] = c
					found = true
					break
				}
			}
			if !found {
				cards = append(cards, c)
			}
		}
	}
	b.setCards(ev.BoardID, cards)
}

func (b *BoardsState) setBoards(projectID string, list []protocol.Board) {
	next := make(map[string][]protocol.Board, len(b.byProject.GetUntracked())+1)
	for id, l := range b.byProject.GetUntracked() {
		next[id] = l
	}
	next[projectID] = list
	b.byProject.Set(next)
}

// setCards keeps a board's cards sorted by column and order, as the daemon lists them.
func (b *BoardsState) setCards(boardID string, cards []protocol.BoardCard) {
	slices.SortStableFunc(cards, func(x, y protocol.BoardCard) int {
		return cmp.Or(cmp.Compare(boardColumnRank(x.Status), boardColumnRank(y.Status)), cmp.Compare(x.Order, y.Order), x.CreatedAt.Compare(y.CreatedAt))
	})
	next := make(map[string][]protocol.BoardCard, len(b.byBoard.GetUntracked())+1)
	for id, l := range b.byBoard.GetUntracked() {
		next[id] = l
	}
	next[boardID] = cards
	b.byBoard.Set(next)
}

func boardColumnRank(st protocol.WorkspaceBoardStatus) int {
	switch st {
	case protocol.BoardInProgress:
		return 1
	case protocol.BoardInReview:
		return 2
	case protocol.BoardDone:
		return 3
	}
	return 0
}

// do runs a board request in the background; the board.changed event it causes updates every client, so only errors are shown here.
func (b *BoardsState) do(timeout time.Duration, op func(ctx context.Context, cl *client.Client) error) {
	b.ask(timeout, op, func(bool) {})
}

// ask is do for a caller that waits: done learns on the graph goroutine whether the daemon did it.
func (b *BoardsState) ask(timeout time.Duration, op func(ctx context.Context, cl *client.Client) error, done func(ok bool)) {
	cl := b.app.Client()
	if cl == nil {
		b.app.NotifyError(locales.DaemonNotConnected(b.app.Scope))
		done(false)
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		err := op(ctx, cl)
		b.app.Scope.Post(func() {
			if err != nil {
				b.app.NotifyError(b.app.UserError(err))
			}
			done(err == nil)
		})
	}()
}

// AddCard adds a card to the bottom of the current board's To do column. done learns on the graph goroutine whether the daemon has it.
func (b *BoardsState) AddCard(card protocol.BoardCard, done func(ok bool)) {
	bd, ok := b.currentUntracked()
	if !ok {
		done(false)
		return
	}
	card.BoardID = bd.ID
	b.EditCard(card, done)
}

// TakesIssues reports whether the selected workspace belongs to a project whose boards can hold issues (tracked).
func (b *BoardsState) TakesIssues() bool {
	ws := b.app.SelectedWorkspace()
	return ws != nil && ws.ProjectID != "" && b.app.ServerInfo.Get().Features.IssueCards
}

// IssueCard returns the card that the selected workspace's project has for issue (tracked).
func (b *BoardsState) IssueCard(issue protocol.ForgeIssue) (protocol.BoardCard, bool) {
	ws := b.app.SelectedWorkspace()
	if ws == nil || ws.ProjectID == "" {
		return protocol.BoardCard{}, false
	}
	ref := protocol.BoardCardIssueOf(issue)
	for _, bd := range b.Boards(ws.ProjectID) {
		for _, c := range b.Cards(bd.ID) {
			if c.Issue != nil && c.Issue.Same(ref) {
				return c, true
			}
		}
	}
	return protocol.BoardCard{}, false
}

// AddIssue puts issue in To do of the selected workspace's project: on the board the Fleet screen shows when that is one of the project's, else on its first.
func (b *BoardsState) AddIssue(issue protocol.ForgeIssue) {
	var projectID string
	b.app.Scope.Untrack(func() {
		if b.TakesIssues() {
			projectID = b.app.SelectedWorkspace().ProjectID
		}
	})
	if projectID == "" {
		return
	}
	shown, _ := b.currentUntracked()
	b.do(20*time.Second, func(ctx context.Context, cl *client.Client) error {
		boardID := shown.ID
		if shown.ProjectID != projectID {
			list, err := cl.ListBoards(ctx, projectID)
			if err != nil {
				return err
			}
			boardID = list[0].ID
		}
		_, err := cl.AddIssueCard(ctx, protocol.BoardCard{BoardID: boardID}, issue)
		return err
	})
}

// Show opens the board that card is on.
func (b *BoardsState) Show(card protocol.BoardCard) {
	b.app.Scope.Batch(func() {
		for projectID, list := range b.byProject.GetUntracked() {
			if slices.ContainsFunc(list, func(bd protocol.Board) bool { return bd.ID == card.BoardID }) {
				b.ProjectID.Set(projectID)
			}
		}
		b.BoardID.Set(card.BoardID)
		b.Column.Set(card.Status)
		b.app.FleetViewMode.Set("kanban")
		b.app.ActiveNav.Set(NavFleet)
	})
}

// EditCard saves a card's title, prompt, attachments and session overrides. done learns on the graph goroutine whether the daemon has them.
func (b *BoardsState) EditCard(card protocol.BoardCard, done func(ok bool)) {
	b.ask(10*time.Second, func(ctx context.Context, cl *client.Client) error {
		_, err := cl.UpsertBoardCard(ctx, card)
		return err
	}, done)
}

// DeleteCard deletes a card; its workspace and session stay.
func (b *BoardsState) DeleteCard(cardID string) {
	b.do(10*time.Second, func(ctx context.Context, cl *client.Client) error { return cl.DeleteBoardCard(ctx, cardID) })
}

// Start starts a To do card in its own worktree workspace and session. A second press while the daemon is at it does nothing.
func (b *BoardsState) Start(cardID string) {
	if b.asked[cardID] {
		return
	}
	if b.asked == nil {
		b.asked = map[string]bool{}
	}
	b.asked[cardID] = true
	b.ask(protocol.WorktreeTimeout, func(ctx context.Context, cl *client.Client) error {
		_, err := cl.StartBoardCard(ctx, protocol.BoardCardStartRequest{CardID: cardID})
		return err
	}, func(bool) { delete(b.asked, cardID) })
}

// Move moves a card to a column, last in it; a To do card dropped on In progress starts instead.
func (b *BoardsState) Move(card protocol.BoardCard, status protocol.WorkspaceBoardStatus) {
	if card.Status == status {
		return
	}
	if status == protocol.BoardInProgress && !card.Started() {
		b.Start(card.ID)
		return
	}
	b.do(10*time.Second, func(ctx context.Context, cl *client.Client) error {
		_, err := cl.MoveBoardCard(ctx, protocol.BoardCardMoveRequest{CardID: card.ID, Status: status})
		return err
	})
}

// SendBack sends a card's session a message and returns the card to in progress. done learns on the graph goroutine whether the daemon took the message.
func (b *BoardsState) SendBack(cardID, message string, done func(ok bool)) {
	b.ask(10*time.Second, func(ctx context.Context, cl *client.Client) error {
		_, err := cl.SendBackBoardCard(ctx, cardID, message)
		return err
	}, done)
}

// Accept moves a card to done.
func (b *BoardsState) Accept(cardID string) {
	b.do(30*time.Second, func(ctx context.Context, cl *client.Client) error {
		_, err := cl.AcceptBoardCard(ctx, cardID)
		return err
	})
}

// SetAutoRun turns the current board's auto-run on or off at a concurrency. failed, when set, runs on the graph goroutine if the daemon did not do it.
func (b *BoardsState) SetAutoRun(enabled bool, concurrency int, failed func()) {
	bd, ok := b.currentUntracked()
	if !ok {
		return
	}
	b.ask(10*time.Second, func(ctx context.Context, cl *client.Client) error {
		_, err := cl.SetBoardAutoRun(ctx, bd.ID, enabled, concurrency)
		return err
	}, func(ok bool) {
		if !ok && failed != nil {
			failed()
		}
	})
}

// CanStartAgain reports whether a card that has started can be started over: the daemon knows how, the card is not done, and its chat is not at work (tracked).
func (b *BoardsState) CanStartAgain(card protocol.BoardCard) bool {
	if !card.Started() || card.Status == protocol.BoardDone || card.Status == protocol.BoardInReview || !b.app.ServerInfo.Get().Features.BoardRestart {
		return false
	}
	a := b.app.Session(card.SessionID)
	if a == nil {
		return !b.Starting(card)
	}
	return card.Error != "" && !protocol.SessionWorking(*a) || a.Archived || card.Status == protocol.BoardTodo && !protocol.SessionWorking(*a)
}

// Starting reports whether the card's session is still being made.
func (b *BoardsState) Starting(card protocol.BoardCard) bool {
	return card.Started() && card.Status == protocol.BoardInProgress && b.app.Session(card.SessionID) == nil && time.Since(*card.StartedAt) < protocol.WorktreeTimeout
}

// HasPause reports whether the daemon knows hours in which a board starts nothing (tracked).
func (b *BoardsState) HasPause() bool { return b.app.ServerInfo.Get().Features.BoardPause }

// SetPause sets the hours in which the auto-run of a board starts nothing.
func (b *BoardsState) SetPause(boardID, hours string, done func(ok bool)) {
	b.ask(10*time.Second, func(ctx context.Context, cl *client.Client) error {
		res, err := cl.ListBoardCards(ctx, boardID)
		if err != nil {
			return err
		}
		_, err = cl.UpdateBoardAutoRun(ctx, protocol.BoardAutoRunSetRequest{BoardID: boardID, Enabled: res.Board.AutoRun.Enabled, Pause: &hours})
		return err
	}, done)
}

// NewBoard adds a board named name to the shown project and shows it.
func (b *BoardsState) NewBoard(name string) {
	projectID := core.Untracked(b.app.Scope, b.CurrentProjectID)
	if projectID == "" {
		return
	}
	b.do(10*time.Second, func(ctx context.Context, cl *client.Client) error {
		saved, err := cl.UpsertBoard(ctx, protocol.Board{ProjectID: projectID, Name: name})
		if err == nil {
			b.app.Scope.Post(func() { b.BoardID.Set(saved.ID) })
		}
		return err
	})
}

// SaveBoard saves the current board's name and agent settings. done learns on the graph goroutine whether the daemon has them, here and in the other settings of a board.
func (b *BoardsState) SaveBoard(bd protocol.Board, done func(ok bool)) {
	b.ask(10*time.Second, func(ctx context.Context, cl *client.Client) error {
		_, err := cl.UpsertBoard(ctx, bd)
		return err
	}, done)
}

// DeleteBoard deletes a board with its cards. The workspaces and sessions of the cards stay.
func (b *BoardsState) DeleteBoard(boardID string) {
	b.do(10*time.Second, func(ctx context.Context, cl *client.Client) error { return cl.DeleteBoard(ctx, boardID) })
}

// Inherited is bd with the agent of its project where it names no provider itself (tracked).
func (b *BoardsState) Inherited(bd protocol.Board) protocol.Board {
	if bd.Provider != "" {
		return bd
	}
	for _, p := range b.app.Projects.Get() {
		if p.ID == bd.ProjectID && p.Agent.Provider != "" {
			bd.Provider, bd.Model = p.Agent.Provider, cmp.Or(bd.Model, p.Agent.Model)
		}
	}
	return bd
}

// CardProvider is the provider that cards run on: the first of ids that is not empty, else the daemon's default; empty when it is not known (tracked).
func (b *BoardsState) CardProvider(ids ...string) protocol.ProviderSnapshotEntry {
	id := cmp.Or(append(ids, b.app.DaemonConfig.Get().DefaultProvider)...)
	if p := b.app.ProviderByID(id); id != "" && p != nil {
		return *p
	}
	return protocol.ProviderSnapshotEntry{}
}

// projectSyncTimeout is how long a sync with a GitHub project may take.
const projectSyncTimeout = 2 * time.Minute

// HasProjects reports whether the daemon keeps boards in step with GitHub projects (tracked).
func (b *BoardsState) HasProjects() bool { return b.app.ServerInfo.Get().Features.BoardProjects }

// ListProjects asks for the open GitHub projects of the owner of a board's repository. done runs on the graph goroutine.
func (b *BoardsState) ListProjects(boardID string, done func([]protocol.BoardProject, error)) {
	cl := b.app.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		list, err := cl.BoardProjects(ctx, boardID, "")
		b.app.Scope.Post(func() { done(list, err) })
	}()
}

// SetProject puts a board in step with the GitHub project that ref names, or ends that when it is empty.
func (b *BoardsState) SetProject(boardID, ref string, done func(ok bool)) {
	b.ask(projectSyncTimeout, func(ctx context.Context, cl *client.Client) error {
		_, err := cl.SetBoardProject(ctx, protocol.BoardProjectSetRequest{BoardID: boardID, Project: ref})
		return err
	}, done)
}

// SyncProject syncs a board with its GitHub project now. What goes wrong shows on the board.
func (b *BoardsState) SyncProject(boardID string, done func()) {
	cl := b.app.Client()
	if cl == nil {
		done()
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), projectSyncTimeout)
		defer cancel()
		_, _ = cl.SyncBoardProject(ctx, boardID)
		b.app.Scope.Post(done)
	}()
}

// HasIssues reports whether the daemon knows boards that follow issues (tracked).
func (b *BoardsState) HasIssues() bool { return b.app.ServerInfo.Get().Features.BoardIssues }

// SetIssues makes a board follow the issues of its repository, or ends that.
func (b *BoardsState) SetIssues(req protocol.BoardIssuesSetRequest, done func(ok bool)) {
	b.ask(projectSyncTimeout, func(ctx context.Context, cl *client.Client) error {
		_, err := cl.SetBoardIssues(ctx, req)
		return err
	}, done)
}

// SyncIssues looks at the issues a board follows now. What goes wrong shows on the board.
func (b *BoardsState) SyncIssues(boardID string, done func()) {
	cl := b.app.Client()
	if cl == nil {
		done()
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), projectSyncTimeout)
		defer cancel()
		_, _ = cl.SyncBoardIssues(ctx, boardID)
		b.app.Scope.Post(done)
	}()
}

// OpenIssue opens an issue with the title and prompt of a card. done runs on the graph goroutine.
func (b *BoardsState) OpenIssue(cardID string, done func()) {
	b.ask(projectSyncTimeout, func(ctx context.Context, cl *client.Client) error {
		_, err := cl.OpenBoardIssue(ctx, cardID)
		return err
	}, func(bool) { done() })
}

// AddToProject adds a card to the GitHub project of its board.
func (b *BoardsState) AddToProject(cardID string) {
	b.do(projectSyncTimeout, func(ctx context.Context, cl *client.Client) error {
		_, err := cl.AddBoardCardToProject(ctx, cardID)
		return err
	})
}

// OpenChat opens a started card's session.
func (b *BoardsState) OpenChat(card protocol.BoardCard) {
	if card.SessionID != "" && b.app.OpenSession(card.SessionID) {
		return
	}
	if card.WorkspaceID != "" {
		b.app.SelectWorkspace(card.WorkspaceID)
	}
}

// RunInChat puts a To do card's prompt and attachments in the open chat's composer and links the card to that chat's session, so the session's next finished turn moves the card to review (Alma's ▶ run in the open chat).
func (b *BoardsState) RunInChat(card protocol.BoardCard) {
	sessionID := b.app.SelectedSessionID.GetUntracked()
	if sessionID == "" {
		return
	}
	draft := strings.TrimSpace(b.app.ComposerDraft.GetUntracked())
	prompt := protocol.BoardCardRunPrompt(card)
	if draft != "" {
		prompt = draft + "\n\n" + prompt
	}
	b.app.PutComposerDraft(prompt)
	if len(card.Attachments) > 0 {
		b.app.PendingAttachments.Set(append(slices.Clone(b.app.PendingAttachments.GetUntracked()), card.Attachments...))
	}
	b.do(10*time.Second, func(ctx context.Context, cl *client.Client) error {
		_, err := cl.StartBoardCard(ctx, protocol.BoardCardStartRequest{CardID: card.ID, SessionID: sessionID})
		return err
	})
}

// CardFile is a file for a card, a message or a prompt: at Path on this computer, as Data that was pasted, or in the browser, which names no path.
type CardFile struct {
	Path, Name, MIME string
	Data             []byte
	// open reads a file of size bytes that has neither Path nor Data.
	open func() (io.ReadCloser, error)
	size int64
}

// CardFileOf is a file that was picked or dropped.
func CardFileOf(f core.File) CardFile {
	if f.Path != "" {
		return CardFile{Path: f.Path}
	}
	return CardFile{Name: f.Name, MIME: f.MIME, open: f.Open, size: f.Size}
}

// kind is the name the file goes by and its type, by its name when nothing says it.
func (f CardFile) kind() (name, mimeType string) {
	name = cmp.Or(f.Name, filepath.Base(f.Path))
	return name, cmp.Or(f.MIME, mime.TypeByExtension(filepath.Ext(name)), "application/octet-stream")
}

// read is what the file holds. One larger than its size said is cut off, still too large to be sent.
func (f CardFile) read() ([]byte, error) {
	switch {
	case f.Path != "":
		return os.ReadFile(f.Path)
	case f.open == nil:
		return f.Data, nil
	}
	r, err := f.open()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	return io.ReadAll(io.LimitReader(r, FileUploadMaxBytes+1))
}

// CardFilesOf are files that were picked.
func CardFilesOf(picked []core.File) []CardFile {
	files := make([]CardFile, len(picked))
	for i, f := range picked {
		files[i] = CardFileOf(f)
	}
	return files
}

// CardFilesAt are the files that the URLs of a drop or a paste name. A folder is none.
func CardFilesAt(uris []string) []CardFile {
	var files []CardFile
	for _, uri := range uris {
		if f, err := core.FileFromURL(uri); err == nil {
			files = append(files, CardFileOf(f))
		}
	}
	return files
}

// PastedCardFiles are the pictures and files of a paste.
func PastedCardFiles(p core.PasteEvent) []CardFile {
	var files []CardFile
	for _, f := range p.Files {
		if len(f.Data) > 0 {
			files = append(files, CardFile{Name: pastedFileName(f), MIME: f.MIME, Data: slices.Clone(f.Data)})
		}
	}
	return append(files, CardFilesAt(p.URIs)...)
}

// AttachFiles copies files to the shown project's computer, where the session of a card reads them, as the start page does. done runs on the graph goroutine for each one in the order of files, with false when it could not be copied.
func (b *BoardsState) AttachFiles(files []CardFile, done func(att protocol.SessionAttachment, ok bool)) {
	projectID := core.Untracked(b.app.Scope, b.CurrentProjectID)
	projects, host := b.app.Projects.GetUntracked(), b.app.ActiveHostID.GetUntracked()
	i := slices.IndexFunc(projects, func(p protocol.Project) bool { return p.ID == projectID })
	if i < 0 {
		for range files {
			done(protocol.SessionAttachment{}, false)
		}
		return
	}
	b.app.readFiles(files, func(name, mimeType string) (func([]byte) error, func([]byte) protocol.SessionAttachment) {
		return b.app.projectUpload(host, projects[i], name, mimeType)
	}, done)
}

// readFiles sends files where to says, which returns what copies the bytes of one and the attachment that refers to its copy. done runs on the graph goroutine for each one in the order of files, with false when it could not be copied.
func (s *AppState) readFiles(files []CardFile, to func(name, mimeType string) (send func([]byte) error, attachment func([]byte) protocol.SessionAttachment), done func(att protocol.SessionAttachment, ok bool)) {
	var copies []func()
	for _, f := range files {
		if f.Path == "" && len(f.Data) == 0 && f.open == nil || !s.fileFits(f) {
			done(protocol.SessionAttachment{}, false)
			continue
		}
		send, attachment := to(f.kind())
		copies = append(copies, func() {
			data, err := f.read()
			if err == nil {
				err = send(data)
			}
			s.Scope.Post(func() {
				if err != nil {
					s.NotifyError(err.Error())
					done(protocol.SessionAttachment{}, false)
					return
				}
				done(attachment(data), true)
			})
		})
	}
	// One after the other, so that the card has them in the order they were picked in.
	go func() {
		for _, copyFile := range copies {
			copyFile()
		}
	}()
}

// EffectiveBoardStatus computes a workspace's Orca Kanban column: the column of the board card it was started for, else its explicit status, else derived from its sessions.
func (s *AppState) EffectiveBoardStatus(ws protocol.Workspace) protocol.WorkspaceBoardStatus {
	if card, ok := s.Boards.CardForWorkspace(ws); ok {
		return card.Status
	}
	if ws.BoardStatus != "" {
		return ws.BoardStatus
	}
	var hasRunning, hasAttention, hasCompleted bool
	if s.wsSessionSummary != nil && s.Scope != nil {
		idx := core.Untracked(s.Scope, s.wsSessionSummary.Get).idx
		if st, ok := idx.byWS[ws.ID]; ok {
			hasAttention, hasRunning, hasCompleted = st.hasAttention, st.hasRunning, st.hasCompleted
		}
	} else {
		for i := range s.Sessions.GetUntracked() {
			a := &s.Sessions.GetUntracked()[i]
			if a.WorkspaceID != ws.ID || a.Archived {
				continue
			}
			if protocol.SessionNeedsInput(*a) {
				hasAttention = true
			}
			if a.Status == protocol.SessionStatusRunning || a.Status == protocol.SessionStatusInitializing {
				hasRunning = true
			}
			if a.LastSequence > 0 && a.Status == protocol.SessionStatusIdle {
				hasCompleted = true
			}
		}
	}
	if hasAttention {
		return protocol.BoardInReview
	}
	if hasRunning {
		return protocol.BoardInProgress
	}
	if hasCompleted || (ws.CheckoutStatus != nil && ws.CheckoutStatus.Dirty) {
		return protocol.BoardInReview
	}
	return protocol.BoardTodo
}

// SetHostWorkspaceBoardStatus updates a workspace's Kanban board column on hostID ("" for the active host).
func (s *AppState) SetHostWorkspaceBoardStatus(hostID, workspaceID string, status protocol.WorkspaceBoardStatus) {
	if hostID == "" {
		s.SetWorkspaceBoardStatus(workspaceID, status)
		return
	}
	if workspaceID == "" {
		return
	}
	h, ok := s.RemoteSessions.GetUntracked()[hostID]
	if !ok || !s.takesAnswer(h) {
		return
	}
	var before protocol.WorkspaceBoardStatus
	for i := range h.Workspaces {
		if h.Workspaces[i].ID == workspaceID {
			before = h.Workspaces[i].BoardStatus
			break
		}
	}
	setLocal := func(st protocol.WorkspaceBoardStatus) {
		s.updateRemoteHost(hostID, func(rh *RemoteHost) {
			list := slices.Clone(rh.Workspaces)
			for i := range list {
				if list[i].ID == workspaceID {
					list[i].BoardStatus = st
					break
				}
			}
			rh.Workspaces = list
		})
	}
	setLocal(status)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		var ws protocol.Workspace
		err := s.callRemoteHost(ctx, h, protocol.MsgWorkspaceBoardStatusReq, protocol.WorkspaceBoardStatusRequest{
			WorkspaceID: workspaceID,
			Status:      status,
		}, &ws)
		s.Scope.Post(func() {
			if err != nil {
				s.NotifyError(err.Error())
				if slices.ContainsFunc(s.RemoteSessions.GetUntracked()[hostID].Workspaces, func(w protocol.Workspace) bool { return w.ID == workspaceID && w.BoardStatus == status }) {
					setLocal(before)
				}
				return
			}
			if ws.ID != "" {
				s.upsertRemoteWorkspace(hostID, ws)
			}
		})
	}()
}

// SetWorkspaceBoardStatus updates a workspace's Kanban board column on the daemon.
func (s *AppState) SetWorkspaceBoardStatus(workspaceID string, status protocol.WorkspaceBoardStatus) {
	if workspaceID == "" {
		return
	}
	cl := s.askedClient()
	if cl == nil {
		return
	}
	show := func(status protocol.WorkspaceBoardStatus) {
		s.Workspaces.Update(func(list []protocol.Workspace) []protocol.Workspace {
			out := append([]protocol.Workspace(nil), list...)
			for i := range out {
				if out[i].ID == workspaceID {
					out[i].BoardStatus = status
					break
				}
			}
			return out
		})
	}
	var before protocol.WorkspaceBoardStatus
	if ws := s.workspaceByID(workspaceID); ws != nil {
		before = ws.BoardStatus
	}
	// Optimistic update for snappy Kanban & header transitions.
	show(status)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		ws, err := cl.SetWorkspaceBoardStatus(ctx, workspaceID, status)
		if err != nil {
			s.Scope.Post(func() {
				s.NotifyError(err.Error())
				if now := s.workspaceByID(workspaceID); now != nil && now.BoardStatus == status {
					show(before)
				}
			})
			return
		}
		s.Scope.Post(func() { s.upsertWorkspace(ws) })
	}()
}

func (b *BoardsState) EditPublication(card protocol.BoardCard, next *protocol.BoardPublication, done func(bool)) {
	b.ask(10*time.Second, func(ctx context.Context, cl *client.Client) error {
		_, err := cl.EditPublication(ctx, card, next)
		return err
	}, done)
}
