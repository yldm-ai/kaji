//go:build !js

// Package boards runs Kanban boards that dispatch work (Alma's boards with session chats): a card started from To do gets its own worktree workspace and session, the session's finished turn moves the card to review with its last words, review sends it back or accepts it, and a board's auto-run keeps a fixed number of cards in progress.
package boards

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math/bits"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/daemon/agents/session"
	"github.com/yldm-ai/kaji/packages/daemon/internal/cronwake"
	"github.com/yldm-ai/kaji/packages/daemon/repo/git"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// autoRunTick is how often auto-run looks for room without a card or session change, so a cap that frees up elsewhere (the schedule runner's) is noticed.
const autoRunTick = time.Minute

// closeTimeout is how long Close waits for the card auto-run is starting. A closing daemon has stopped git by then.
const closeTimeout = 2 * time.Minute

// autoRunFailures is how many cards may fail one after the other before auto-run leaves the rest alone. What keeps two from working, such as a full disk or a sign-in that ended, would use up the whole column in one night.
const autoRunFailures = 2

// Ops is the daemon surface the dispatcher drives.
type Ops interface {
	// ProjectExists reports whether a project is registered.
	ProjectExists(projectID string) bool
	// StartWorkspace creates the card's worktree workspace in the board's project, with card.WorkspaceID as its ID and card.Title as its title, and its session with card.SessionID as its ID, which runs the card's prompt and attachments with the card's (else the board's) provider settings. auto says that auto-run starts it.
	StartWorkspace(ctx context.Context, board protocol.Board, card protocol.BoardCard, auto bool) error
	// IssuePrompt is what a session is asked about an issue in the board's project.
	IssuePrompt(ctx context.Context, board protocol.Board, issue protocol.ForgeIssue) string
	// Session returns a session's snapshot.
	Session(sessionID string) (protocol.SessionSnapshot, bool)
	// SessionGone reports that a session does not exist, which is not the same as a record that cannot be read.
	SessionGone(sessionID string) bool
	// SendMessage sends a session a prompt, queued behind a running turn.
	SendMessage(sessionID, text string, attachments []protocol.SessionAttachment) error
	// TurnReply is what the session replied in a turn as markdown, or its latest reply when turnID is empty.
	TurnReply(sessionID, turnID string) string
	// ArchiveWorkspace archives a workspace through the normal archive path, keeping its branch and worktree.
	ArchiveWorkspace(workspaceID string) error
	// MirrorWorkspaceStatus shows a card's column on the workspace started for it.
	MirrorWorkspaceStatus(workspaceID, cardID string, status protocol.WorkspaceBoardStatus)
	// DefaultAgent is what a card of the project runs on when neither it nor its board names a provider.
	DefaultAgent(projectID string) protocol.ProjectAgent
	// ProviderModes lists the modes a provider offers, none when they are not known.
	ProviderModes(providerID string) []protocol.SessionMode
	// ScheduleCapReached reports that the schedule runner holds every global run slot, which pauses auto-run.
	ScheduleCapReached() bool
	// AutomationsStoppedUntil is when automations go on after the budget of the day was used up, zero while they may start work.
	AutomationsStoppedUntil() time.Time
	// ReviewFull reports whether the project starts nothing new because too many tasks wait for their acceptance.
	ReviewFull(projectID string) bool
	// ParseProject reads what names a GitHub project: its page, owner/number, or the number of one of the owner of the board's repository.
	ParseProject(ctx context.Context, board protocol.Board, ref string) (protocol.BoardProject, error)
	// ReadProject reads a GitHub project with its items.
	ReadProject(ctx context.Context, board protocol.Board, project protocol.BoardProject) (git.GitHubProject, error)
	// SetItemStatus gives an item of the board's project an option of its Status field.
	SetItemStatus(ctx context.Context, board protocol.Board, project git.GitHubProject, itemID, optionID string) error
	// AddItem adds the card's issue to the board's project, or a draft of the card, and returns the ID of the item.
	AddItem(ctx context.Context, board protocol.Board, project git.GitHubProject, card protocol.BoardCard) (string, error)
	// ReadIssues reads the open issues with label in the repository of the board's project, or with since what changed there since then.
	ReadIssues(ctx context.Context, board protocol.Board, label string, since time.Time) (git.IssueFeed, error)
	// NewestIssues reads the issues opened last, whatever their state.
	NewestIssues(ctx context.Context, board protocol.Board) ([]git.FeedIssue, error)
	// ReadIssue reads one issue.
	ReadIssue(ctx context.Context, board protocol.Board, number int) (protocol.ForgeIssue, error)
	// OpenIssue opens an issue, with label unless that is empty.
	OpenIssue(ctx context.Context, board protocol.Board, title, body, label string) (protocol.ForgeIssue, error)
	// CloseIssue closes an issue.
	CloseIssue(ctx context.Context, board protocol.Board, number int) error
	// Changed broadcasts a board change to clients.
	Changed(protocol.BoardChanged)
}

// Dispatcher keeps boards and cards in the store and moves cards as their sessions work.
type Dispatcher struct {
	store *store.Store
	ops   Ops
	// mu serializes every read-modify-write of boards and cards.
	mu      sync.Mutex
	cardGen uint64 // incremented under mu on every board card write or delete
	// mirrorMu orders the writes of cards' columns to their workspaces.
	mirrorMu sync.Mutex
	// projectMu lets one sync with a GitHub project run at a time. It is taken before mu, which is not held while GitHub answers.
	projectMu sync.Mutex
	// issueMu is projectMu for the issues that boards follow.
	issueMu      sync.Mutex
	projectKick  chan string
	projectsDone chan struct{}
	kick         chan struct{}
	stop         chan struct{}
	done         chan struct{}
	once         sync.Once
	now          func() time.Time
	// told holds why auto-run waits as clients last heard it, by board. Only autoRun uses it.
	told map[string]autoRunWait
	// starting holds the cards whose session is being made. mu guards it.
	starting map[string]bool
}

// autoRunWait is why the auto-run of a board starts nothing: its pause hours, the used-up budget of the day, cards that failed, or too much that waits for its acceptance.
type autoRunWait struct {
	pauseEnd   time.Time
	budget     time.Time
	stopped    bool
	reviewFull bool
}

// New returns a dispatcher; Start runs auto-run.
func New(st *store.Store, ops Ops) *Dispatcher {
	return &Dispatcher{
		store: st,
		ops:   ops,
		kick:  make(chan struct{}, 1),
		stop:  make(chan struct{}),
		done:  make(chan struct{}),
		now:   func() time.Time { return time.Now().UTC() },

		told:     map[string]autoRunWait{},
		starting: map[string]bool{},

		projectKick:  make(chan string, 64),
		projectsDone: make(chan struct{}),
	}
}

// Start runs the auto-run loop: on every card or session change and once a minute it starts the top To do cards of each auto-run board while it has room. Boards that are in step with a GitHub project or follow issues are synced beside it.
func (d *Dispatcher) Start() {
	go d.projectLoop()
	go func() {
		defer close(d.done)
		t := time.NewTicker(autoRunTick)
		defer t.Stop()
		d.forgiveOldFailures()
		d.takeBackLost(d.neverAsked)
		d.autoRun()
		for {
			select {
			case <-d.stop:
				return
			case <-d.kick:
			case <-t.C:
				d.takeBackLost(nil)
			}
			d.autoRun()
		}
	}()
}

// Close stops auto-run and the syncs with projects, and waits for a card auto-run is starting.
func (d *Dispatcher) Close() {
	d.once.Do(func() { close(d.stop) })
	limit := time.After(closeTimeout)
	for _, done := range []chan struct{}{d.done, d.projectsDone} {
		select {
		case <-done:
		case <-limit:
			return
		}
	}
}

// Kick asks auto-run to look for room now.
func (d *Dispatcher) Kick() {
	select {
	case d.kick <- struct{}{}:
	default:
	}
}

// --- Boards ---

// ListBoards returns a project's boards, creating its default board on first use.
func (d *Dispatcher) ListBoards(projectID string) ([]protocol.Board, error) {
	if projectID == "" {
		return nil, errors.New("projectId is required")
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	list, err := d.store.ListBoards(projectID)
	if err != nil || len(list) > 0 {
		for i, b := range list {
			list[i] = d.timed(b)
		}
		return list, err
	}
	if !d.ops.ProjectExists(projectID) {
		return nil, fmt.Errorf("project %q not found", projectID)
	}
	b, err := d.store.SaveBoard(protocol.Board{ID: newBoardID(), ProjectID: projectID, Name: protocol.DefaultBoardName, AutoRun: protocol.BoardAutoRun{Concurrency: protocol.DefaultBoardAutoRunConcurrency}})
	if err != nil {
		return nil, err
	}
	return []protocol.Board{b}, nil
}

// UpsertBoard creates a board (no ID) or replaces a board's settings; the project, the creation time, the GitHub project and the issues it follows stay. Another provider also takes the model, and a mode it does not have, from the cards that have yet to start on it. Auto-run only changes through SetAutoRun, which needs more permission: a new board starts with it off, and an edit keeps it.
func (d *Dispatcher) UpsertBoard(b protocol.Board) (protocol.Board, error) {
	b.Name = strings.TrimSpace(b.Name)
	if b.Name == "" {
		b.Name = protocol.DefaultBoardName
	}
	b.BaseBranch = strings.TrimSpace(b.BaseBranch)
	d.mu.Lock()
	var cards []protocol.BoardCard
	if b.ID == "" {
		b.AutoRun = protocol.BoardAutoRun{Concurrency: b.AutoRun.EffectiveConcurrency()}
		if !d.ops.ProjectExists(b.ProjectID) {
			d.mu.Unlock()
			return protocol.Board{}, fmt.Errorf("project %q not found", b.ProjectID)
		}
		b.ID, b.CreatedAt, b.Project, b.Issues = newBoardID(), time.Time{}, nil, nil
	} else {
		cur, err := d.board(b.ID)
		if err != nil {
			d.mu.Unlock()
			return protocol.Board{}, err
		}
		b.ProjectID, b.CreatedAt, b.AutoRun, b.Project, b.Issues = cur.ProjectID, cur.CreatedAt, cur.AutoRun, cur.Project, cur.Issues
		if cards, err = d.fitCards(cur, b); err != nil {
			d.mu.Unlock()
			return protocol.Board{}, err
		}
	}
	saved, err := d.store.SaveBoard(b)
	d.mu.Unlock()
	if err != nil {
		return protocol.Board{}, err
	}
	d.changed(protocol.BoardChanged{BoardID: saved.ID, Board: &saved, Cards: cards})
	d.Kick()
	return d.timed(saved), nil
}

// fitCards clears what belongs to the old provider from the cards that follow the board to another one and have not started: their model, and a mode the new provider does not have. It returns the cards it changed.
func (d *Dispatcher) fitCards(old, now protocol.Board) ([]protocol.BoardCard, error) {
	if old.Provider == now.Provider {
		return nil, nil
	}
	fallback := d.ops.DefaultAgent(now.ProjectID).Provider
	provider := nonEmpty(now.Provider, fallback)
	if strings.EqualFold(nonEmpty(old.Provider, fallback), provider) {
		return nil, nil
	}
	list, err := d.store.ListBoardCards(now.ID)
	if err != nil {
		return nil, err
	}
	modes := d.ops.ProviderModes(provider)
	var changed []protocol.BoardCard
	for _, c := range list {
		if c.Provider != "" || c.Started() {
			continue
		}
		mode := c.ModeID
		if len(modes) > 0 && protocol.ResolveSessionMode(modes, mode) == "" {
			mode = ""
		}
		if c.Model == "" && c.ThinkingOptionID == "" && mode == c.ModeID {
			continue
		}
		c.Model, c.ThinkingOptionID, c.ModeID = "", "", mode
		saved, err := d.saveBoardCardLocked(c)
		if err != nil {
			return nil, err
		}
		changed = append(changed, saved)
	}
	return changed, nil
}

// DeleteBoard deletes a board and its cards; their workspaces and sessions stay.
func (d *Dispatcher) DeleteBoard(boardID string) error {
	d.mu.Lock()
	if _, err := d.board(boardID); err != nil {
		d.mu.Unlock()
		return err
	}
	err := d.store.DeleteBoard(boardID)
	if err == nil {
		d.cardGen++
	}
	d.mu.Unlock()
	if err == nil {
		d.ops.Changed(protocol.BoardChanged{BoardID: boardID, Deleted: true})
	}
	return err
}

// timed is a board as clients get it, with why its auto-run starts nothing now.
func (d *Dispatcher) timed(b protocol.Board) protocol.Board {
	wait := d.autoRunWait(b)
	b.AutoRun.PausedUntil, b.AutoRun.BudgetUntil, b.AutoRun.Stopped = nil, nil, wait.stopped
	b.AutoRun.ReviewFull = wait.reviewFull
	if !wait.pauseEnd.IsZero() {
		b.AutoRun.PausedUntil = &wait.pauseEnd
	}
	if !wait.budget.IsZero() {
		b.AutoRun.BudgetUntil = &wait.budget
	}
	return b
}

func (d *Dispatcher) autoRunWait(b protocol.Board) autoRunWait {
	if !b.AutoRun.Enabled {
		return autoRunWait{}
	}
	wait := autoRunWait{pauseEnd: d.pauseEnd(b), budget: d.ops.AutomationsStoppedUntil(), reviewFull: d.ops.ReviewFull(b.ProjectID)}
	if cards, err := d.store.ListBoardCards(b.ID); err == nil {
		wait.stopped = FailedInARow(cards, b.AutoRun.Since)
	}
	return wait
}

// pauseEnd is when the pause hours of a board's auto-run end, zero when it is off or not in them.
func (d *Dispatcher) pauseEnd(b protocol.Board) time.Time {
	if !b.AutoRun.Enabled {
		return time.Time{}
	}
	return b.AutoRun.PauseEnd(d.now().In(cronwake.Zone())).UTC()
}

// changed sends a change of a board to clients.
func (d *Dispatcher) changed(ev protocol.BoardChanged) {
	if ev.Board != nil {
		b := d.timed(*ev.Board)
		ev.Board = &b
	}
	d.ops.Changed(ev)
}

// SetAutoRun turns a board's auto-run on or off and sets its concurrency (0 keeps it) and pause hours (nil keeps them).
func (d *Dispatcher) SetAutoRun(req protocol.BoardAutoRunSetRequest) (protocol.Board, error) {
	if req.Concurrency != 0 && (req.Concurrency < protocol.MinBoardAutoRunConcurrency || req.Concurrency > protocol.MaxBoardAutoRunConcurrency) {
		return protocol.Board{}, fmt.Errorf("concurrency must be %d to %d", protocol.MinBoardAutoRunConcurrency, protocol.MaxBoardAutoRunConcurrency)
	}
	pause := ""
	if req.Pause != nil {
		var err error
		if pause, err = protocol.NormalizePauseHours(*req.Pause); err != nil {
			return protocol.Board{}, err
		}
	}
	d.mu.Lock()
	b, err := d.board(req.BoardID)
	if err != nil {
		d.mu.Unlock()
		return protocol.Board{}, err
	}
	b.AutoRun.Enabled = req.Enabled
	now := d.now()
	b.AutoRun.Since = &now
	if req.Pause != nil {
		b.AutoRun.Pause = pause
	}
	if req.Concurrency != 0 {
		b.AutoRun.Concurrency = req.Concurrency
	}
	b.AutoRun.Concurrency = b.AutoRun.EffectiveConcurrency()
	saved, err := d.store.SaveBoard(b)
	d.mu.Unlock()
	if err != nil {
		return protocol.Board{}, err
	}
	d.changed(protocol.BoardChanged{BoardID: saved.ID, Board: &saved})
	d.Kick()
	return d.timed(saved), nil
}

// --- Cards ---

// Cards returns a board with its cards in column order, each column sorted by Order.
func (d *Dispatcher) Cards(boardID string) (protocol.Board, []protocol.BoardCard, error) {
	b, ok, err := d.store.GetBoard(boardID)
	if err != nil {
		return protocol.Board{}, nil, err
	}
	if !ok {
		return protocol.Board{}, nil, fmt.Errorf("board %q not found", boardID)
	}
	cards, err := d.store.ListBoardCards(boardID)
	if err != nil {
		return protocol.Board{}, nil, err
	}
	SortCards(cards)
	for i := range cards {
		d.applyNeedsYou(&cards[i])
	}
	if cards == nil {
		cards = []protocol.BoardCard{}
	}
	return d.timed(b), cards, nil
}

// BoardOf returns the board that has the card, like Cards.
func (d *Dispatcher) BoardOf(cardID string) (protocol.Board, []protocol.BoardCard, error) {
	c, err := d.card(cardID)
	if err != nil {
		return protocol.Board{}, nil, err
	}
	return d.Cards(c.BoardID)
}

// Card returns one card with NeedsYou derived.
func (d *Dispatcher) Card(cardID string) (protocol.BoardCard, error) {
	c, err := d.card(cardID)
	if err != nil {
		return protocol.BoardCard{}, err
	}
	return d.withNeedsYou(c), nil
}

// AddIssueCard adds a card for issue last in To do of c.BoardID, with what c leaves empty taken from the issue. When a board of the project already has one, in whatever column, that one is returned.
func (d *Dispatcher) AddIssueCard(ctx context.Context, c protocol.BoardCard, issue protocol.ForgeIssue) (protocol.BoardCard, error) {
	if c.ID != "" {
		return protocol.BoardCard{}, errors.New("a card that exists cannot be made from an issue")
	}
	if issue.Number <= 0 && issue.Identifier == "" {
		return protocol.BoardCard{}, errors.New("the issue needs a number or a key")
	}
	b, err := d.board(c.BoardID)
	if err != nil {
		return protocol.BoardCard{}, err
	}
	ref := protocol.BoardCardIssueOf(issue)
	if have, ok, err := d.issueCard(b.ProjectID, ref); err != nil || ok {
		return d.withNeedsYou(have), err
	}
	if strings.TrimSpace(c.Title) == "" {
		c.Title = issue.Title
	}
	if strings.TrimSpace(c.Prompt) == "" {
		c.Prompt = shortIssuePrompt(d.ops.IssuePrompt(ctx, b, issue), issue)
	}
	c.Issue = &ref
	return d.saveCard(c, b.ProjectID)
}

// shortIssuePrompt cuts a prompt to what a card holds, and says where the rest is.
func shortIssuePrompt(prompt string, issue protocol.ForgeIssue) string {
	if len(prompt) <= protocol.MaxBoardCardPromptRunes {
		return prompt
	}
	// Fast ASCII check on the first MaxBoardCardPromptRunes+1 bytes.
	exceeds := false
	ascii := true
	checkN := protocol.MaxBoardCardPromptRunes + 1
	for i := 0; i < checkN; i++ {
		if prompt[i] >= utf8.RuneSelf {
			ascii = false
			break
		}
	}
	if ascii {
		exceeds = true
	} else {
		n := 0
		for range prompt {
			n++
			if n > protocol.MaxBoardCardPromptRunes {
				exceeds = true
				break
			}
		}
	}
	if !exceeds {
		return prompt
	}
	note := "\n\n[Shortened. Read the whole issue: " + cmp.Or(issue.URL, protocol.BoardCardIssueOf(issue).Ref()) + "]"
	keep := max(0, protocol.MaxBoardCardPromptRunes-utf8.RuneCountInString(note))
	cut := 0
	if keep > 0 {
		if ascii {
			cut = keep
		} else {
			n := 0
			for idx := range prompt {
				if n == keep {
					cut = idx
					break
				}
				n++
			}
		}
	}
	return strings.TrimSpace(prompt[:cut]) + note
}

// issueCard finds the card a project has for an issue.
func (d *Dispatcher) issueCard(projectID string, issue protocol.BoardCardIssue) (protocol.BoardCard, bool, error) {
	list, err := d.store.ListBoards(projectID)
	if err != nil {
		return protocol.BoardCard{}, false, err
	}
	for _, b := range list {
		cards, err := d.store.ListBoardCards(b.ID)
		if err != nil {
			return protocol.BoardCard{}, false, err
		}
		for _, c := range cards {
			if c.Issue != nil && c.Issue.Same(issue) {
				return c, true, nil
			}
		}
	}
	return protocol.BoardCard{}, false, nil
}

// UpsertCard adds a card last in To do (no ID) or edits a card's title, prompt, attachments and session overrides.
func (d *Dispatcher) UpsertCard(c protocol.BoardCard) (protocol.BoardCard, error) {
	if c.ID == "" {
		c.Issue = nil
	}
	return d.saveCard(c, "")
}

// saveCard is UpsertCard. A new card with an issue is not added when projectID has one for it by now, which is then returned.
func (d *Dispatcher) saveCard(c protocol.BoardCard, projectID string) (protocol.BoardCard, error) {
	c, err := protocol.NormalizeBoardCard(c)
	if err != nil {
		return protocol.BoardCard{}, err
	}
	d.mu.Lock()
	if c.ID == "" && c.Key != "" {
		cards, err := d.store.ListBoardCards(c.BoardID)
		if err != nil {
			d.mu.Unlock()
			return protocol.BoardCard{}, err
		}
		if i := slices.IndexFunc(cards, func(have protocol.BoardCard) bool { return have.Key == c.Key }); i >= 0 {
			c.ID = cards[i].ID
		}
	}
	var saved protocol.BoardCard
	if c.ID == "" {
		if _, err := d.board(c.BoardID); err != nil {
			d.mu.Unlock()
			return protocol.BoardCard{}, err
		}
		if c.Issue != nil {
			if have, ok, err := d.issueCard(projectID, *c.Issue); err != nil || ok {
				d.mu.Unlock()
				return d.withNeedsYou(have), err
			}
		}
		order, err := d.lastOrder(c.BoardID, protocol.BoardTodo, "")
		if err != nil {
			d.mu.Unlock()
			return protocol.BoardCard{}, err
		}
		saved, err = d.saveBoardCardLocked(protocol.BoardCard{
			ID: newCardID(), Key: c.Key, BoardID: c.BoardID, Title: c.Title, Prompt: c.Prompt, Attachments: c.Attachments,
			Status: protocol.BoardTodo, Order: order, Provider: c.Provider, Model: c.Model, ModeID: c.ModeID, ThinkingOptionID: c.ThinkingOptionID, Issue: c.Issue,
		})
		if err != nil {
			d.mu.Unlock()
			return protocol.BoardCard{}, err
		}
	} else {
		cur, err := d.card(c.ID)
		if err != nil {
			d.mu.Unlock()
			return protocol.BoardCard{}, err
		}
		cur.Title, cur.Prompt, cur.Attachments = c.Title, c.Prompt, c.Attachments
		cur.Provider, cur.Model, cur.ModeID, cur.ThinkingOptionID = c.Provider, c.Model, c.ModeID, c.ThinkingOptionID
		if saved, err = d.saveBoardCardLocked(cur); err != nil {
			d.mu.Unlock()
			return protocol.BoardCard{}, err
		}
	}
	d.mu.Unlock()
	d.cardsChanged(saved)
	return d.withNeedsYou(saved), nil
}

// DeleteCard deletes a card; its workspace and session stay.
func (d *Dispatcher) DeleteCard(cardID string) error {
	d.mu.Lock()
	c, err := d.card(cardID)
	var b *protocol.Board
	if err == nil {
		b, err = d.skipItem(c)
	}
	if err == nil {
		err = d.deleteBoardCardLocked(cardID)
	}
	d.mu.Unlock()
	if err != nil {
		return err
	}
	d.changed(protocol.BoardChanged{BoardID: c.BoardID, Board: b, DeletedCardIDs: []string{cardID}})
	d.Kick()
	return nil
}

// MoveCard moves a card to a column at an order (nil: last). A card that has not started cannot enter in progress this way; StartCard starts it.
func (d *Dispatcher) MoveCard(req protocol.BoardCardMoveRequest) (protocol.BoardCard, error) {
	if !protocol.ValidBoardStatus(req.Status) {
		return protocol.BoardCard{}, fmt.Errorf("unknown board column %q", req.Status)
	}
	d.mu.Lock()
	c, err := d.card(req.CardID)
	if err != nil {
		d.mu.Unlock()
		return protocol.BoardCard{}, err
	}
	if req.Status == protocol.BoardInProgress && !c.Started() {
		d.mu.Unlock()
		return protocol.BoardCard{}, errors.New("the card has not started: start it instead of moving it to in progress")
	}
	if req.Status == protocol.BoardDone && c.Status != protocol.BoardDone {
		d.noteDone(&c)
	}
	if err := d.place(&c, req.Status, req.Order); err != nil {
		d.mu.Unlock()
		return protocol.BoardCard{}, err
	}
	saved, err := d.saveBoardCardLocked(c)
	d.mu.Unlock()
	if err != nil {
		return protocol.BoardCard{}, err
	}
	d.mirror(saved)
	d.cardsChanged(saved)
	return d.withNeedsYou(saved), nil
}

// place puts c into a column at an order (nil: last). The caller holds d.mu and saves c.
func (d *Dispatcher) place(c *protocol.BoardCard, status protocol.WorkspaceBoardStatus, order *float64) error {
	if order == nil {
		last, err := d.lastOrder(c.BoardID, status, c.ID)
		if err != nil {
			return err
		}
		order = &last
	}
	if status != protocol.BoardDone {
		c.FinishedAt = nil
	} else if c.Status != protocol.BoardDone {
		now := d.now()
		c.FinishedAt = &now
	}
	c.Status, c.Order = status, *order
	return nil
}

// StartCard starts a card: in its own worktree workspace and session, or with req.SessionID in that session's chat. One that had started starts over, unless its session is at work; its old workspace and chat stay. The card enters in progress at once; a failed start returns it to To do with the error.
func (d *Dispatcher) StartCard(ctx context.Context, req protocol.BoardCardStartRequest) (protocol.BoardCard, error) {
	d.mu.Lock()
	c, err := d.card(req.CardID)
	if err != nil {
		d.mu.Unlock()
		return protocol.BoardCard{}, err
	}
	if d.starting[c.ID] {
		d.mu.Unlock()
		return protocol.BoardCard{}, errors.New("the card is already starting")
	}
	if ag, ok := d.ops.Session(c.SessionID); ok && c.Started() && !ag.Archived && (protocol.SessionWorking(ag) || protocol.SessionNeedsInput(ag)) {
		d.mu.Unlock()
		return protocol.BoardCard{}, errors.New("the card's chat is at work: stop it before you start the card again")
	}
	if c.Status == protocol.BoardDone {
		d.mu.Unlock()
		return protocol.BoardCard{}, errors.New("the card is done: move it back before you start it again")
	}
	prev := c
	b, err := d.board(c.BoardID)
	if err != nil {
		d.mu.Unlock()
		return protocol.BoardCard{}, err
	}
	var linked protocol.SessionSnapshot
	if req.SessionID != "" {
		ag, ok := d.ops.Session(req.SessionID)
		if !ok || ag.Archived {
			d.mu.Unlock()
			return protocol.BoardCard{}, fmt.Errorf("session %q not found", req.SessionID)
		}
		linked = ag
	}
	now := d.now()
	order, err := d.lastOrder(c.BoardID, protocol.BoardInProgress, c.ID)
	if err != nil {
		d.mu.Unlock()
		return protocol.BoardCard{}, err
	}
	c.Status, c.Order, c.Error, c.LastMessage = protocol.BoardInProgress, order, "", ""
	c.StartedAt, c.FinishedAt = &now, nil
	if linked.ID != "" {
		c.SessionID, c.WorkspaceID = linked.ID, linked.WorkspaceID
	} else {
		// The IDs are chosen up front and saved with the card, so a turn that settles before the creation returns already finds its card.
		c.WorkspaceID, c.SessionID = "ws-"+uuid.NewString()[:8], "se-"+uuid.NewString()[:8]
	}
	started, err := d.saveBoardCardLocked(c)
	if err == nil {
		d.starting[c.ID] = true
	}
	d.mu.Unlock()
	if err != nil {
		return protocol.BoardCard{}, err
	}
	defer func() {
		d.mu.Lock()
		delete(d.starting, started.ID)
		d.mu.Unlock()
	}()
	d.cardsChanged(started)

	var runErr error
	switch {
	case linked.ID == "":
		run := started
		if req.Mode != "" {
			run.ModeID = req.Mode
		}
		runErr = d.ops.StartWorkspace(ctx, b, run, req.Auto)
	case req.Send:
		runErr = d.ops.SendMessage(linked.ID, protocol.BoardCardRunPrompt(started), started.Attachments)
	}
	if runErr == nil {
		return d.Card(started.ID)
	}

	d.mu.Lock()
	cur, err := d.card(started.ID)
	if err != nil {
		d.mu.Unlock()
		return protocol.BoardCard{}, runErr
	}
	cur.Status, cur.Error, cur.StartedAt = protocol.BoardTodo, runErr.Error(), nil
	if linked.ID == "" {
		cur.WorkspaceID, cur.SessionID = prev.WorkspaceID, prev.SessionID
	}
	if order, err := d.firstOrder(cur.BoardID, protocol.BoardTodo, cur.ID); err == nil {
		cur.Order = order
	}
	saved, err := d.saveBoardCardLocked(cur)
	d.mu.Unlock()
	if err == nil {
		d.cardsChanged(saved)
	}
	return protocol.BoardCard{}, runErr
}

// SendBack returns a card to in progress and sends its session a message; the card moves first, so the turn the message starts settles it into review again. A failed send puts the card back where it was.
func (d *Dispatcher) SendBack(req protocol.BoardCardSendBackRequest) (protocol.BoardCard, error) {
	msg := strings.TrimSpace(req.Message)
	if msg == "" {
		return protocol.BoardCard{}, errors.New("a message is required to send a card back")
	}
	d.mu.Lock()
	prev, err := d.card(req.CardID)
	if err != nil {
		d.mu.Unlock()
		return protocol.BoardCard{}, err
	}
	if prev.SessionID == "" {
		d.mu.Unlock()
		return protocol.BoardCard{}, errors.New("the card has no session: start it first")
	}
	c := prev
	if c.Status != protocol.BoardInProgress {
		if c.Order, err = d.lastOrder(c.BoardID, protocol.BoardInProgress, c.ID); err != nil {
			d.mu.Unlock()
			return protocol.BoardCard{}, err
		}
	}
	c.Status, c.Error, c.FinishedAt = protocol.BoardInProgress, "", nil
	saved, err := d.saveBoardCardLocked(c)
	d.mu.Unlock()
	if err != nil {
		return protocol.BoardCard{}, err
	}
	// The message goes out with the card unlocked: a turn that settles right away takes the lock to move the card.
	if err := d.ops.SendMessage(c.SessionID, msg, nil); err != nil {
		d.mu.Lock()
		if cur, cerr := d.card(c.ID); cerr == nil && cur.Status == protocol.BoardInProgress {
			cur.Status, cur.Order, cur.Error, cur.FinishedAt = prev.Status, prev.Order, prev.Error, prev.FinishedAt
			saved, _ = d.saveBoardCardLocked(cur)
		}
		d.mu.Unlock()
		d.mirror(saved)
		d.cardsChanged(saved)
		return protocol.BoardCard{}, err
	}
	d.mirror(saved)
	d.cardsChanged(saved)
	return d.Card(saved.ID)
}

// Accept moves a card to done and, when its board archives on accept, archives the workspace started for it.
func (d *Dispatcher) Accept(req protocol.BoardCardAcceptRequest) (protocol.BoardCard, error) {
	d.mu.Lock()
	c, err := d.card(req.CardID)
	if err != nil {
		d.mu.Unlock()
		return protocol.BoardCard{}, err
	}
	b, err := d.board(c.BoardID)
	if err != nil {
		d.mu.Unlock()
		return protocol.BoardCard{}, err
	}
	if c.Status != protocol.BoardDone {
		if c.Order, err = d.lastOrder(c.BoardID, protocol.BoardDone, c.ID); err != nil {
			d.mu.Unlock()
			return protocol.BoardCard{}, err
		}
		d.noteDone(&c)
	}
	now := d.now()
	c.Status, c.FinishedAt = protocol.BoardDone, &now
	saved, err := d.saveBoardCardLocked(c)
	d.mu.Unlock()
	if err != nil {
		return protocol.BoardCard{}, err
	}
	d.mirror(saved)
	if b.ArchiveOnAccept && saved.WorkspaceID != "" && d.startedFor(saved) {
		if err := d.ops.ArchiveWorkspace(saved.WorkspaceID); err != nil {
			d.cardsChanged(saved)
			return d.withNeedsYou(saved), fmt.Errorf("accepted, but archiving the workspace failed: %w", err)
		}
	}
	d.cardsChanged(saved)
	return d.withNeedsYou(saved), nil
}

// TurnSettled moves the cards a session runs when its turn ends without more input waiting: a finished turn puts an in-progress card in review with the session's last words, a failed one keeps it in progress with the error. A turn that somebody stopped finished nothing, and one that waits for its usage limit goes on by itself.
func (d *Dispatcher) TurnSettled(ev session.TurnSettled) {
	if ev.Continues || ev.Canceled || ev.Failed && ev.Session.UsageLimit.WaitingForReset() {
		return
	}
	cards, err := d.store.BoardCardsForSession(ev.Session.ID)
	if err != nil || len(cards) == 0 {
		return
	}
	reply := ""
	if !ev.Failed {
		reply = protocol.BoardCardLastMessage(d.ops.TurnReply(ev.Session.ID, ev.TurnID))
	}
	var changed []protocol.BoardCard
	d.mu.Lock()
	for _, stale := range cards {
		c, err := d.card(stale.ID)
		if err != nil || c.SessionID != ev.Session.ID || (c.Status != protocol.BoardInProgress && c.Status != protocol.BoardInReview) {
			continue
		}
		if ev.Failed {
			c.Error = nonEmpty(ev.Session.LastError, "the session's turn failed")
		} else {
			c.Error = ""
			if reply != "" {
				c.LastMessage = reply
			}
			if c.Status == protocol.BoardInProgress {
				c.Status = protocol.BoardInReview
				if order, err := d.lastOrder(c.BoardID, protocol.BoardInReview, c.ID); err == nil {
					c.Order = order
				}
			}
		}
		if saved, err := d.saveBoardCardLocked(c); err == nil {
			changed = append(changed, saved)
		}
	}
	d.mu.Unlock()
	for _, c := range changed {
		d.mirror(c)
		d.cardsChanged(c)
	}
}

// --- Auto-run ---

// autoRun starts the top To do cards of every auto-run board while it has fewer than its concurrency in progress and the schedule runner has run slots left, outside of the board's pause hours, and while the budget of the day for automations lasts and the project has room In Review. Cards whose last start failed wait for the user to start them again, and when autoRunFailures cards failed one after the other, so do the others.
func (d *Dispatcher) autoRun() {
	boards, err := d.store.ListBoards("")
	if err != nil {
		return
	}
	d.tellWaits(boards)
	defer d.tellWaits(boards)
	for _, b := range boards {
		// A board outlives its project, and none of its cards can start then.
		if !b.AutoRun.Enabled || !d.ops.ProjectExists(b.ProjectID) {
			continue
		}
		tried := map[string]bool{}
		for {
			select {
			case <-d.stop:
				return
			default:
			}
			if d.ops.ScheduleCapReached() || !d.ops.AutomationsStoppedUntil().IsZero() {
				return
			}
			if d.ops.ReviewFull(b.ProjectID) {
				break
			}
			next, ok := d.nextAutoRunCard(b.ID)
			// A card whose failed start could not even be recorded comes back; it waits for the next round.
			if !ok || tried[next.ID] {
				break
			}
			tried[next.ID] = true
			ctx, cancel := context.WithTimeout(context.Background(), protocol.WorktreeTimeout)
			_, _ = d.StartCard(ctx, protocol.BoardCardStartRequest{CardID: next.ID, Auto: true})
			cancel()
		}
	}
}

// tellWaits sends clients the boards whose auto-run began or ended to wait since the last round.
func (d *Dispatcher) tellWaits(boards []protocol.Board) {
	for _, b := range boards {
		wait := d.autoRunWait(b)
		if told := d.told[b.ID]; told.stopped == wait.stopped && told.reviewFull == wait.reviewFull && told.pauseEnd.Equal(wait.pauseEnd) && told.budget.Equal(wait.budget) {
			continue
		}
		if wait == (autoRunWait{}) {
			delete(d.told, b.ID)
		} else {
			d.told[b.ID] = wait
		}
		d.changed(protocol.BoardChanged{BoardID: b.ID, Board: &b})
	}
}

// takeBackLost returns the cards in progress whose session does not exist to To do: the daemon ended before it was made, or somebody deleted it. Nothing would ever move such a card on. neverAsked, unless it is nil, finds those that nothing moves on although their session exists.
func (d *Dispatcher) takeBackLost(neverAsked func(protocol.BoardCard) bool) {
	boards, err := d.store.ListBoards("")
	if err != nil {
		return
	}
	for _, b := range boards {
		cards, err := d.store.ListBoardCards(b.ID)
		if err != nil {
			continue
		}
		for _, c := range cards {
			switch {
			case d.lost(c):
				d.takeBack(c.ID, d.lost, "Its chat is gone. Start the card again.")
			case neverAsked != nil && neverAsked(c):
				if d.takeBack(c.ID, neverAsked, "Kaji ended before the agent got the card. Start the card again.") {
					// Nothing was done there. As after a failed start, the worktree stays.
					_ = d.ops.ArchiveWorkspace(c.WorkspaceID)
				}
			}
		}
	}
}

// takeBack returns a card to To do and says why, unless still no longer holds for it.
func (d *Dispatcher) takeBack(cardID string, still func(protocol.BoardCard) bool, why string) bool {
	d.mu.Lock()
	c, err := d.card(cardID)
	if err != nil || d.starting[cardID] || !still(c) {
		d.mu.Unlock()
		return false
	}
	c.Status, c.Error, c.StartedAt = protocol.BoardTodo, why, nil
	c.WorkspaceID, c.SessionID = "", ""
	if order, err := d.firstOrder(c.BoardID, protocol.BoardTodo, c.ID); err == nil {
		c.Order = order
	}
	saved, err := d.saveBoardCardLocked(c)
	d.mu.Unlock()
	if err == nil {
		d.cardsChanged(saved)
	}
	return err == nil
}

// forgiveOldFailures keeps auto-run going on the boards whose cards failed before a daemon knew BoardAutoRun.Since.
func (d *Dispatcher) forgiveOldFailures() {
	d.mu.Lock()
	defer d.mu.Unlock()
	boards, err := d.store.ListBoards("")
	if err != nil {
		return
	}
	now := d.now()
	for _, b := range boards {
		if b.AutoRun.Enabled && b.AutoRun.Since == nil {
			b.AutoRun.Since = &now
			_, _ = d.store.SaveBoard(b)
		}
	}
}

func (d *Dispatcher) lost(c protocol.BoardCard) bool {
	return c.Status == protocol.BoardInProgress && c.Started() && c.SessionID != "" && d.ops.SessionGone(c.SessionID)
}

// neverAsked reports a card whose session was made for it but never got its prompt. That is only certain as the daemon starts: before, the session may be about to get it.
func (d *Dispatcher) neverAsked(c protocol.BoardCard) bool {
	if c.Status != protocol.BoardInProgress || !c.Started() || c.Error != "" {
		return false
	}
	ag, ok := d.ops.Session(c.SessionID)
	return ok && ag.LastSequence == 0 && ag.LastUserText == "" && len(ag.QueuedMessages) == 0 && !protocol.SessionWorking(ag) && !protocol.SessionNeedsInput(ag) && d.startedFor(c)
}

// nextAutoRunCard is the top To do card a board's auto-run starts next, if the board is on, not in its pause hours and has room.
func (d *Dispatcher) nextAutoRunCard(boardID string) (protocol.BoardCard, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	b, err := d.board(boardID)
	if err != nil || !b.AutoRun.Enabled || !d.pauseEnd(b).IsZero() {
		return protocol.BoardCard{}, false
	}
	cards, err := d.store.ListBoardCards(boardID)
	if err != nil || FailedInARow(cards, b.AutoRun.Since) {
		return protocol.BoardCard{}, false
	}
	// An archived chat does nothing any more.
	cards = slices.DeleteFunc(cards, func(c protocol.BoardCard) bool {
		if c.Status != protocol.BoardInProgress || !c.Started() {
			return false
		}
		ag, ok := d.ops.Session(c.SessionID)
		return ok && ag.Archived
	})
	return PickAutoRun(cards, b.AutoRun.EffectiveConcurrency())
}

// FailedInARow reports whether the cards of a board whose work ended last, after since, all failed, autoRunFailures of them.
func FailedInARow(cards []protocol.BoardCard, since *time.Time) bool {
	failed := func(c protocol.BoardCard) bool {
		return c.Error != "" && (c.Status == protocol.BoardTodo || c.Status == protocol.BoardInProgress)
	}
	ended := slices.DeleteFunc(slices.Clone(cards), func(c protocol.BoardCard) bool {
		worked := c.SessionID != "" && (c.Status == protocol.BoardInReview || c.Status == protocol.BoardDone)
		return !failed(c) && !worked || since != nil && !c.UpdatedAt.After(*since)
	})
	slices.SortFunc(ended, func(a, b protocol.BoardCard) int { return b.UpdatedAt.Compare(a.UpdatedAt) })
	return len(ended) >= autoRunFailures && !slices.ContainsFunc(ended[:autoRunFailures], func(c protocol.BoardCard) bool { return !failed(c) })
}

// PickAutoRun picks the top To do card that auto-run may start among a board's cards, while fewer than concurrency are in progress (cards waiting on the user count; those that somebody works on without a session, and those that failed, do not). Cards whose last start failed and those with ByHand are left for the user.
func PickAutoRun(cards []protocol.BoardCard, concurrency int) (protocol.BoardCard, bool) {
	if concurrency <= 0 {
		return protocol.BoardCard{}, false
	}
	running := 0
	bestIdx := -1
	var bestOrder float64
	for i := range cards {
		c := &cards[i]
		switch c.Status {
		case protocol.BoardInProgress:
			if !c.Started() || c.Error != "" {
				continue
			}
			running++
			if running >= concurrency {
				return protocol.BoardCard{}, false
			}
		case protocol.BoardTodo:
			if c.StartedAt != nil || c.Error != "" || c.ByHand {
				continue
			}
			if bestIdx < 0 {
				bestIdx = i
				bestOrder = c.Order
				continue
			}
			if c.Order < bestOrder || (c.Order == bestOrder && c.CreatedAt.Before(cards[bestIdx].CreatedAt)) {
				bestIdx = i
				bestOrder = c.Order
			}
		}
	}
	if bestIdx < 0 {
		return protocol.BoardCard{}, false
	}
	return cards[bestIdx], true
}

// --- Helpers ---

func boardColumnRank(s protocol.WorkspaceBoardStatus) int32 {
	switch s {
	case protocol.BoardTodo:
		return 0
	case protocol.BoardInProgress:
		return 1
	case protocol.BoardInReview:
		return 2
	case protocol.BoardDone:
		return 3
	default:
		return 0
	}
}

type cardSortKey struct {
	order   float64
	origIdx int32
}

const (
	sortCardsStackCap = 512
	sortCardsPoolMax  = 16384
)

var cardSortKeyPool = sync.Pool{
	New: func() any {
		s := make([]cardSortKey, 0, 256)
		return &s
	},
}

func cardKeyLess(cards []protocol.BoardCard, a, b cardSortKey) bool {
	if a.order < b.order {
		return true
	}
	if a.order > b.order {
		return false
	}
	aNaN := a.order != a.order
	bNaN := b.order != b.order
	if aNaN != bNaN {
		return aNaN
	}
	if c := cards[a.origIdx].CreatedAt.Compare(cards[b.origIdx].CreatedAt); c != 0 {
		return c < 0
	}
	return a.origIdx < b.origIdx
}

func insertionSortCardKeys(keys []cardSortKey, cards []protocol.BoardCard) {
	for i := 1; i < len(keys); i++ {
		cur := keys[i]
		j := i - 1
		for j >= 0 && cardKeyLess(cards, cur, keys[j]) {
			keys[j+1] = keys[j]
			j--
		}
		keys[j+1] = cur
	}
}

func siftDownCardKeys(keys []cardSortKey, cards []protocol.BoardCard, lo, hi int) {
	root := lo
	for {
		child := 2*root + 1
		if child >= hi {
			break
		}
		if child+1 < hi && cardKeyLess(cards, keys[child], keys[child+1]) {
			child++
		}
		if !cardKeyLess(cards, keys[root], keys[child]) {
			return
		}
		keys[root], keys[child] = keys[child], keys[root]
		root = child
	}
}

func heapSortCardKeys(keys []cardSortKey, cards []protocol.BoardCard) {
	n := len(keys)
	for i := (n - 1) / 2; i >= 0; i-- {
		siftDownCardKeys(keys, cards, i, n)
	}
	for i := n - 1; i > 0; i-- {
		keys[0], keys[i] = keys[i], keys[0]
		siftDownCardKeys(keys, cards, 0, i)
	}
}

func introSortCardKeys(keys []cardSortKey, cards []protocol.BoardCard, limit int) {
	for len(keys) > 16 {
		if limit == 0 {
			heapSortCardKeys(keys, cards)
			return
		}
		limit--
		// Median-of-three pivot selection.
		mid := len(keys) / 2
		last := len(keys) - 1
		if cardKeyLess(cards, keys[mid], keys[0]) {
			keys[0], keys[mid] = keys[mid], keys[0]
		}
		if cardKeyLess(cards, keys[last], keys[0]) {
			keys[0], keys[last] = keys[last], keys[0]
		}
		if cardKeyLess(cards, keys[last], keys[mid]) {
			keys[mid], keys[last] = keys[last], keys[mid]
		}
		pivot := keys[mid]
		i, j := 0, last
		for {
			for cardKeyLess(cards, keys[i], pivot) {
				i++
			}
			for cardKeyLess(cards, pivot, keys[j]) {
				j--
			}
			if i >= j {
				break
			}
			keys[i], keys[j] = keys[j], keys[i]
			i++
			j--
		}
		// Recurse on smaller partition, tail-loop on larger partition to bound stack depth.
		if j+1 < len(keys)-(j+1) {
			introSortCardKeys(keys[:j+1], cards, limit)
			keys = keys[j+1:]
		} else {
			introSortCardKeys(keys[j+1:], cards, limit)
			keys = keys[:j+1]
		}
	}
	if len(keys) > 1 {
		insertionSortCardKeys(keys, cards)
	}
}

// SortCards orders cards by column, then Order, then age.
func SortCards(cards []protocol.BoardCard) {
	n := len(cards)
	if n <= 1 {
		return
	}

	var counts [4]int
	var stackRanks [512]uint8
	useRanks := n <= len(stackRanks)

	prevStatus := cards[0].Status
	prevRank := boardColumnRank(prevStatus)
	prevOrder := cards[0].Order
	counts[prevRank] = 1
	if useRanks {
		stackRanks[0] = uint8(prevRank)
	}
	sorted := true
	for i := 1; i < n; i++ {
		st := cards[i].Status
		r := prevRank
		if st != prevStatus {
			r = boardColumnRank(st)
			prevStatus = st
		}
		counts[r]++
		if useRanks {
			stackRanks[i] = uint8(r)
		}
		if sorted {
			ord := cards[i].Order
			if prevRank > r {
				sorted = false
			} else if prevRank == r {
				if prevOrder < ord {
					// Fast path: strictly ascending non-NaN floats.
				} else if prevOrder > ord {
					sorted = false
				} else {
					prevNaN := prevOrder != prevOrder
					ordNaN := ord != ord
					if prevNaN != ordNaN {
						if ordNaN {
							sorted = false
						}
					} else if cards[i-1].CreatedAt.Compare(cards[i].CreatedAt) > 0 {
						sorted = false
					}
				}
			}
			prevOrder = ord
		}
		prevRank = r
	}
	if sorted {
		return
	}

	var stackKeys [sortCardsStackCap]cardSortKey
	var pooled *[]cardSortKey
	var keys []cardSortKey
	if n <= sortCardsStackCap {
		keys = stackKeys[:n]
	} else {
		pooled = cardSortKeyPool.Get().(*[]cardSortKey)
		if cap(*pooled) < n {
			*pooled = make([]cardSortKey, n)
		} else {
			*pooled = (*pooled)[:n]
		}
		keys = *pooled
	}

	// Partition keys directly into the 4 column buckets in O(N) so sorting only compares within each column.
	var offsets [4]int
	offsets[1] = counts[0]
	offsets[2] = offsets[1] + counts[1]
	offsets[3] = offsets[2] + counts[2]
	cursor := offsets
	if useRanks {
		for i := range cards {
			r := int32(stackRanks[i])
			pos := cursor[r]
			cursor[r] = pos + 1
			keys[pos] = cardSortKey{
				order:   cards[i].Order,
				origIdx: int32(i),
			}
		}
	} else {
		for i := range cards {
			r := boardColumnRank(cards[i].Status)
			pos := cursor[r]
			cursor[r] = pos + 1
			keys[pos] = cardSortKey{
				order:   cards[i].Order,
				origIdx: int32(i),
			}
		}
	}

	for col := 0; col < 4; col++ {
		if counts[col] > 1 {
			bucket := keys[offsets[col] : offsets[col]+counts[col]]
			sortCardKeyBucket(bucket, cards)
		}
	}

	// Apply permutation in-place via cycle decomposition so each BoardCard is copied at most once.
	for i := range keys {
		src := int(keys[i].origIdx)
		if src < 0 || src == i {
			keys[i].origIdx = -1
			continue
		}
		tmp := cards[i]
		cur := i
		for {
			next := int(keys[cur].origIdx)
			keys[cur].origIdx = -1
			if next == i {
				cards[cur] = tmp
				break
			}
			cards[cur] = cards[next]
			cur = next
		}
	}

	if pooled != nil && cap(*pooled) <= sortCardsPoolMax {
		cardSortKeyPool.Put(pooled)
	}
}

func sortCardKeyBucket(bucket []cardSortKey, cards []protocol.BoardCard) {
	// Detect already-sorted or strictly descending runs in O(n) before falling back to introsort.
	if len(bucket) <= 16 {
		insertionSortCardKeys(bucket, cards)
		return
	}
	if cardKeyLess(cards, bucket[1], bucket[0]) {
		strictDesc := true
		for i := 2; i < len(bucket); i++ {
			if !cardKeyLess(cards, bucket[i], bucket[i-1]) {
				strictDesc = false
				break
			}
		}
		if strictDesc {
			for i, j := 0, len(bucket)-1; i < j; i, j = i+1, j-1 {
				bucket[i], bucket[j] = bucket[j], bucket[i]
			}
			return
		}
	} else {
		asc := true
		for i := 2; i < len(bucket); i++ {
			if cardKeyLess(cards, bucket[i], bucket[i-1]) {
				asc = false
				break
			}
		}
		if asc {
			return
		}
	}
	introSortCardKeys(bucket, cards, 2*bits.Len(uint(len(bucket))))
}

func (d *Dispatcher) board(id string) (protocol.Board, error) {
	b, ok, err := d.store.GetBoard(id)
	if err != nil {
		return protocol.Board{}, err
	}
	if !ok {
		return protocol.Board{}, fmt.Errorf("board %q not found", id)
	}
	return b, nil
}

func (d *Dispatcher) card(id string) (protocol.BoardCard, error) {
	c, ok, err := d.store.GetBoardCard(id)
	if err != nil {
		return protocol.BoardCard{}, err
	}
	if !ok {
		return protocol.BoardCard{}, fmt.Errorf("card %q not found", id)
	}
	return c, nil
}

func (d *Dispatcher) saveBoardCardLocked(c protocol.BoardCard) (protocol.BoardCard, error) {
	saved, err := d.store.SaveBoardCard(c)
	if err == nil {
		d.cardGen++
	}
	return saved, err
}

func (d *Dispatcher) deleteBoardCardLocked(cardID string) error {
	err := d.store.DeleteBoardCard(cardID)
	if err == nil {
		d.cardGen++
	}
	return err
}

// lastOrder is an Order after every card of a column but skip.
func (d *Dispatcher) lastOrder(boardID string, status protocol.WorkspaceBoardStatus, skip string) (float64, error) {
	cards, err := d.store.ListBoardCards(boardID)
	if err != nil {
		return 0, err
	}
	var best float64
	found := false
	for i := range cards {
		c := &cards[i]
		if c.Status == status && c.ID != skip && (!found || c.Order > best) {
			best = c.Order
			found = true
		}
	}
	if !found {
		return protocol.BoardOrderBetween(nil, nil), nil
	}
	return protocol.BoardOrderBetween(&best, nil), nil
}

// firstOrder is an Order before every card of a column but skip.
func (d *Dispatcher) firstOrder(boardID string, status protocol.WorkspaceBoardStatus, skip string) (float64, error) {
	cards, err := d.store.ListBoardCards(boardID)
	if err != nil {
		return 0, err
	}
	var best float64
	found := false
	for i := range cards {
		c := &cards[i]
		if c.Status == status && c.ID != skip && (!found || c.Order < best) {
			best = c.Order
			found = true
		}
	}
	if !found {
		return protocol.BoardOrderBetween(nil, nil), nil
	}
	return protocol.BoardOrderBetween(nil, &best), nil
}

func (d *Dispatcher) applyNeedsYou(c *protocol.BoardCard) {
	c.NeedsYou = false
	if c.SessionID != "" {
		if ag, ok := d.ops.Session(c.SessionID); ok {
			c.NeedsYou = protocol.SessionNeedsInput(ag)
		}
	}
}

func (d *Dispatcher) withNeedsYou(c protocol.BoardCard) protocol.BoardCard {
	d.applyNeedsYou(&c)
	return c
}

// startedFor reports whether the card's workspace was started for it, rather than being the workspace of a chat the card was linked to; such a workspace records its card.
func (d *Dispatcher) startedFor(c protocol.BoardCard) bool {
	ws, ok, err := d.store.GetWorkspace(c.WorkspaceID)
	return err == nil && ok && ws.BoardCardID == c.ID
}

// mirror shows the card's column on its workspace. It reads the card again, as another change may have moved it on since c was saved.
func (d *Dispatcher) mirror(c protocol.BoardCard) {
	if c.WorkspaceID == "" || !d.startedFor(c) {
		return
	}
	d.mirrorMu.Lock()
	defer d.mirrorMu.Unlock()
	if cur, err := d.card(c.ID); err == nil && cur.WorkspaceID == c.WorkspaceID {
		d.ops.MirrorWorkspaceStatus(cur.WorkspaceID, cur.ID, cur.Status)
	}
}

func (d *Dispatcher) cardsChanged(cards ...protocol.BoardCard) {
	if len(cards) == 0 {
		return
	}
	out := make([]protocol.BoardCard, len(cards))
	for i, c := range cards {
		out[i] = d.withNeedsYou(c)
	}
	d.ops.Changed(protocol.BoardChanged{BoardID: cards[0].BoardID, Cards: out})
	d.Kick()
	d.kickProject(cards[0].BoardID)
}

func newBoardID() string { return "brd-" + uuid.NewString()[:8] }

func newCardID() string { return "card-" + uuid.NewString()[:8] }

func nonEmpty(v, fallback string) string {
	if strings.TrimSpace(v) != "" {
		return v
	}
	return fallback
}

// EditPublication never replaces a task's instructions, attachments, or run state.
func (d *Dispatcher) EditPublication(boardID, cardID string, edit protocol.BoardPublicationEdit) (protocol.BoardCard, error) {
	if edit.Next != nil {
		if err := edit.Next.Validate(); err != nil {
			return protocol.BoardCard{}, err
		}
	}
	d.mu.Lock()
	cur, err := d.card(cardID)
	if err != nil {
		d.mu.Unlock()
		return protocol.BoardCard{}, err
	}
	if cur.BoardID != boardID {
		d.mu.Unlock()
		return protocol.BoardCard{}, errors.New("card does not belong to this board")
	}
	if (cur.Publication == nil) != (edit.Previous == nil) || cur.Publication != nil && *cur.Publication != *edit.Previous {
		d.mu.Unlock()
		return protocol.BoardCard{}, errors.New("publication changed in another window. Reopen the plan to review it")
	}
	cur.Publication = edit.Next
	saved, err := d.saveBoardCardLocked(cur)
	d.mu.Unlock()
	if err != nil {
		return protocol.BoardCard{}, err
	}
	d.cardsChanged(saved)
	return d.withNeedsYou(saved), nil
}
