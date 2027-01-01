package state

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Saved prompts (Alma prompt apps, Amp's editable built-in prompts): the composer lists them among its suggestions, the send menu and the command center run them, Settings edits the daemon's library, and a stashed prompt can become one. The daemon resolves and renders every prompt.

// PromptAction is what a saved prompt does once its fields are filled.
type PromptAction int

const (
	// PromptInsert renders the prompt into the composer on screen.
	PromptInsert PromptAction = iota
	// PromptRun sends the prompt to the session on screen, or starts a session with it from a new-session draft.
	PromptRun
)

// PromptForm is a saved prompt waiting for its field values in the form sheet.
type PromptForm struct {
	Prompt protocol.SavedPrompt
	Action PromptAction
	// Values holds each field's starting value: what the caller passed, else the field's default.
	Values map[string]string
	// Selection is the text the prompt is about, where it was picked on one.
	Selection string
	// hostID is the host of a prompt in the quick task panel, which no composer belongs to.
	hostID string
	// draftKey and at locate where an inserted prompt goes: the composer it was picked in and the byte offset of its token there.
	draftKey string
	at       int
}

// PromptsState holds the saved prompts the selected workspace can use, the field form, and the prompt editor.
type PromptsState struct {
	app *AppState
	// List holds the resolved prompts of the selected workspace in the host's order (one per name, see protocol.SavedPrompt.Shadows).
	List *core.Signal[[]protocol.SavedPrompt]
	// RepoError describes repository prompt files that could not be read.
	RepoError *core.Signal[string]
	// Form is the prompt whose fields the form sheet collects, nil while it is closed.
	Form *core.Signal[*PromptForm]
	// Editor is the prompt the editor dialog edits, nil while it is closed; EditorNew is set for a prompt that does not exist yet, whose name can still change.
	Editor    *core.Signal[*protocol.SavedPrompt]
	EditorNew *core.Signal[bool]
	// editorHostID is the host the editor was opened on, the only one it saves to, and editorHost its name then.
	editorHostID, editorHost string
	// PendingDelete is the daemon prompt waiting for the user to confirm its deletion or reset.
	PendingDelete *core.Signal[*protocol.SavedPrompt]
	// Sending has the name of a field of the form once for each of its files that is on the way to the workspace.
	Sending *core.Signal[[]string]
	// Replacing is the import that waits for the user to agree that it takes the place of prompts the host has, nil otherwise.
	Replacing *core.Signal[*PromptImport]
	// Ordering is set while a new order by hand is on its way to the host.
	Ordering *core.Signal[bool]
	// QuickWorkspace is the workspace the prompt in the quick task panel runs in, QuickRunning is set until its session exists, and QuickProblem says why it could not run.
	QuickWorkspace, QuickProblem *core.Signal[string]
	QuickRunning                 *core.Signal[bool]
	quick                        *core.Signal[*PromptForm]
	// sent are the files the form sheet sent, by the path a field has for them.
	sent map[string]protocol.SessionAttachment
	// listGen drops list answers that an older request or another workspace's request sent.
	listGen int
}

func newPromptsState(cx *core.Scope, s *AppState) *PromptsState {
	return &PromptsState{
		app:            s,
		QuickWorkspace: core.NewSignal(cx, ""),
		QuickProblem:   core.NewSignal(cx, ""),
		QuickRunning:   core.NewSignal(cx, false),
		quick:          core.NewSignalFunc(cx, (*PromptForm)(nil), nil),
		List:           core.NewSignalFunc(cx, []protocol.SavedPrompt(nil), nil),
		RepoError:      core.NewSignal(cx, ""),
		Form:           core.NewSignalFunc(cx, (*PromptForm)(nil), nil),
		Editor:         core.NewSignalFunc(cx, (*protocol.SavedPrompt)(nil), nil),
		EditorNew:      core.NewSignal(cx, false),
		PendingDelete:  core.NewSignalFunc(cx, (*protocol.SavedPrompt)(nil), nil),
		Sending:        core.NewSignalFunc(cx, []string(nil), nil),
		Replacing:      core.NewSignalFunc(cx, (*PromptImport)(nil), nil),
		Ordering:       core.NewSignal(cx, false),
		sent:           map[string]protocol.SessionAttachment{},
	}
}

// leaveHost drops the prompts of the host that the app leaves, and the questions about them: an answer would reach the prompt of the same name on the next one.
func (p *PromptsState) leaveHost() {
	p.listGen++
	p.List.Set(nil)
	p.RepoError.Set("")
	p.Form.Set(nil)
	p.PendingDelete.Set(nil)
	p.Replacing.Set(nil)
}

// Refresh lists the prompts of the selected workspace again.
func (p *PromptsState) Refresh() {
	cl := p.app.Client()
	if cl == nil {
		return
	}
	p.listGen++
	gen := p.listGen
	wsID := p.app.SelectedWorkspaceID.GetUntracked()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		resp, err := cl.ListPrompts(ctx, wsID)
		p.app.Scope.Post(func() {
			if err != nil || gen != p.listGen {
				return
			}
			p.app.Scope.Batch(func() {
				p.List.Set(resp.Prompts)
				p.RepoError.Set(resp.RepoError)
			})
		})
	}()
}

// Find returns the prompt named name the selected workspace can use.
func (p *PromptsState) Find(name string) (protocol.SavedPrompt, bool) {
	for _, sp := range p.List.GetUntracked() {
		if sp.Name == name {
			return sp, true
		}
	}
	return protocol.SavedPrompt{}, false
}

// Candidates lists the prompts whose name or title matches query, for the composer's suggestions (tracked).
func (p *PromptsState) Candidates(query string) []protocol.SavedPrompt {
	list := p.List.Get()
	if len(list) == 0 {
		return nil
	}
	q := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(query, "/")))
	if q == "" {
		return slices.Clone(list)
	}
	matcher := newLowerQueryMatcher(q)
	var out []protocol.SavedPrompt
	for i := range list {
		sp := &list[i]
		if strings.Contains(sp.Name, q) || matcher.matches(sp.Title) {
			out = append(out, *sp)
		}
	}
	return out
}

// Recent lists up to n prompts saved on this host or in the repository, the latest saved first, for an empty conversation's suggestions (tracked). Repository prompts carry no save time, so they follow this host's in the list's order. Built-in prompts ship with Kaji and are left out; a built-in one edited into this host's copy counts.
func (p *PromptsState) Recent(n int) []protocol.SavedPrompt {
	if n <= 0 {
		return nil
	}
	list := p.List.Get()
	if len(list) == 0 {
		return nil
	}
	type promptKey struct {
		idx  int
		sec  int64
		nsec int32
	}
	var stack [64]promptKey
	keys := stack[:0]
	for i := range list {
		if list[i].Scope != protocol.PromptScopeBuiltin {
			t := list[i].UpdatedAt
			keys = append(keys, promptKey{idx: i, sec: t.Unix(), nsec: int32(t.Nanosecond())})
		}
	}
	if len(keys) == 0 {
		return nil
	}
	if len(keys) > 1 {
		slices.SortStableFunc(keys, func(a, b promptKey) int {
			if a.sec != b.sec {
				if b.sec < a.sec {
					return -1
				}
				return 1
			}
			if a.nsec != b.nsec {
				if b.nsec < a.nsec {
					return -1
				}
				return 1
			}
			return 0
		})
	}
	take := min(n, len(keys))
	out := make([]protocol.SavedPrompt, take)
	for i := range take {
		out[i] = list[keys[i].idx]
	}
	return out
}

// promptMention matches the token a composer suggestion inserts for a saved prompt, trailing space included, so a token still being typed is left alone; it is replaced as soon as it appears.
var promptMention = regexp.MustCompile(`@prompt:([a-z0-9][a-z0-9-]{0,47}) `)

// PromptMention is the draft token a composer suggestion inserts to pick the saved prompt name.
func PromptMention(name string) string { return "@prompt:" + name }

// takeMention handles a saved prompt picked from the composer's suggestions: the pick arrives as a PromptMention token and a space, which marks where the prompt goes while the daemon renders it, leaves the draft at once and is replaced by the rendered prompt, after the form sheet when the prompt has fields. It returns the draft without the token.
func (p *PromptsState) takeMention(draft string) string {
	if !strings.Contains(draft, "@prompt:") {
		return draft
	}
	loc := promptMention.FindStringSubmatchIndex(draft)
	if loc == nil {
		return draft
	}
	sp, ok := p.Find(draft[loc[2]:loc[3]])
	if !ok {
		// Not a prompt this client lists, so it is the user's own text.
		return draft
	}
	rest := draft[:loc[0]] + draft[loc[1]:]
	form := &PromptForm{Prompt: sp, Action: PromptInsert, Values: fieldDefaults(sp, nil), draftKey: p.app.Chat.ActiveDraftKey(), at: loc[0]}
	if len(sp.Fields) > 0 {
		p.Form.Set(form)
		return rest
	}
	p.finish(*form)
	return rest
}

// Start runs or inserts the prompt name. Without values a prompt with fields opens the form sheet; with values, as from a slash command's argument, it opens only while a required field is still empty. A prompt this client has not listed yet goes to the daemon as it is, which resolves it.
func (p *PromptsState) Start(name string, action PromptAction, values map[string]string) {
	p.start(name, action, values, "")
}

// OnSelection lists the prompts that are about a selected text (tracked).
func (p *PromptsState) OnSelection() []protocol.SavedPrompt {
	var out []protocol.SavedPrompt
	for _, sp := range p.List.Get() {
		if sp.UsesSelection() {
			out = append(out, sp)
		}
	}
	return out
}

// InsertAbout puts the prompt name, filled with a selected text, into the composer on screen.
func (p *PromptsState) InsertAbout(name, selection string) {
	selection, _ = protocol.ClipResponseQuote(selection)
	p.start(name, PromptInsert, nil, selection)
}

func (p *PromptsState) start(name string, action PromptAction, values map[string]string, selection string) {
	sp, ok := p.Find(name)
	if !ok {
		sp = protocol.SavedPrompt{Name: name}
	}
	form := PromptForm{Prompt: sp, Action: action, Values: fieldDefaults(sp, values), Selection: selection, draftKey: p.app.Chat.ActiveDraftKey(), at: -1}
	ask := len(sp.Fields) > 0 && values == nil
	for _, f := range sp.Fields {
		if f.Required && strings.TrimSpace(form.Values[f.Name]) == "" {
			ask = true
		}
	}
	if ask {
		p.Form.Set(&form)
		return
	}
	p.finish(form)
}

// Submit closes the form sheet and renders or runs its prompt with values.
func (p *PromptsState) Submit(values map[string]string) {
	form := p.Form.GetUntracked()
	if form == nil {
		return
	}
	p.Form.Set(nil)
	next := *form
	next.Values = values
	p.finish(next)
}

// MissingFields lists the required fields of the open form that values leaves empty.
func (f PromptForm) MissingFields(values map[string]string) []string {
	var out []string
	for _, field := range f.Prompt.Fields {
		if field.Required && field.EffectiveType() != protocol.PromptFieldBool && strings.TrimSpace(values[field.Name]) == "" {
			out = append(out, field.Name)
		}
	}
	return out
}

func fieldDefaults(sp protocol.SavedPrompt, values map[string]string) map[string]string {
	out := make(map[string]string, len(sp.Fields)+len(values))
	for _, f := range sp.Fields {
		out[f.Name] = f.DefaultOn(time.Now())
	}
	for k, v := range values {
		out[k] = v
	}
	return out
}

// finish renders the form's prompt into its composer, or runs it.
func (p *PromptsState) finish(form PromptForm) {
	cl := p.app.Client()
	if cl == nil {
		p.failed(form, locales.DaemonNotConnected(p.app.Scope))
		return
	}
	if form.Action == PromptInsert {
		p.insert(cl, form)
		return
	}
	p.run(form)
}

// failed says why the form's prompt was not inserted or run. What was filled in shows in the form sheet again, unless the user has gone to another composer or opened another form since.
func (p *PromptsState) failed(form PromptForm, reason string) {
	p.app.NotifyError(reason)
	if len(form.Prompt.Fields) > 0 && p.Form.GetUntracked() == nil && p.app.Chat.ActiveDraftKey() == form.draftKey {
		p.Form.Set(&form)
	}
}

func (p *PromptsState) insert(cl *client.Client, form PromptForm) {
	req := protocol.PromptRenderRequest{Name: form.Prompt.Name, WorkspaceID: p.app.SelectedWorkspaceID.GetUntracked(), Fields: form.Values, Selection: form.Selection, Keep: true}
	if p.app.Chat.ActiveDraftKey() == form.draftKey {
		req.SessionID = p.app.SelectedSessionID.GetUntracked()
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		out, err := cl.RenderPrompt(ctx, req)
		p.app.Scope.Post(func() {
			if err != nil {
				p.failed(form, err.Error())
				return
			}
			p.insertText(form.draftKey, form.at, out.Text)
			for _, att := range out.Attachments {
				if sent, ok := p.sent[att.Path]; ok {
					att = sent
				}
				p.app.Chat.appendAttachment(form.draftKey, att)
			}
		})
	}()
}

// insertText puts text into the composer key at byte offset at (the end when at is out of range or splits a character), on a line of its own when the draft has text around it.
func (p *PromptsState) insertText(key string, at int, text string) {
	u := p.app.Chat
	cur := u.Draft(key).Text
	if key == u.ActiveDraftKey() {
		cur = p.app.ComposerDraft.GetUntracked()
	}
	if at < 0 || at > len(cur) || !utf8.RuneStart(byteAt(cur, at)) {
		at = len(cur)
	}
	before, after := cur[:at], cur[at:]
	if strings.TrimSpace(before) != "" && !strings.HasSuffix(before, "\n") {
		before += "\n"
	}
	if strings.TrimSpace(after) != "" && !strings.HasPrefix(after, "\n") {
		text += "\n"
	}
	next := before + text + after
	if key == u.ActiveDraftKey() {
		if strings.TrimSpace(cur) == "" {
			p.app.PutComposerDraft(next)
		} else {
			p.app.UpdateComposerDraft(next)
		}
		return
	}
	e := u.Draft(key)
	e.Text = next
	u.put(key, e)
}

func byteAt(s string, i int) byte {
	if i >= len(s) {
		return 0
	}
	return s[i]
}

// run sends the form's prompt to the session on screen, or starts a session with it in the selected workspace.
func (p *PromptsState) run(form PromptForm) {
	s := p.app
	req := protocol.PromptRunRequest{Name: form.Prompt.Name, SessionID: s.SelectedSessionID.GetUntracked(), Fields: form.Values, Selection: form.Selection}
	if req.SessionID == "" {
		if req = p.newSession(form, s.SelectedWorkspaceID.GetUntracked()); req.WorkspaceID == "" {
			p.failed(form, locales.SavedPromptNeedsWorkspace(s.Scope))
			return
		}
	}
	p.send(req, func(res protocol.PromptRunResponse, err error) {
		if err != nil {
			p.failed(form, err.Error())
			return
		}
		s.upsertSession(res.Session)
		if res.Created && s.SelectedWorkspaceID.GetUntracked() == res.Session.WorkspaceID {
			s.SelectSession(res.Session.ID)
		}
	})
}

// newSession is the request that starts a session with the form's prompt in the workspace wsID, with the composer's provider, model, mode and thinking level as defaults for those the prompt leaves out.
func (p *PromptsState) newSession(form PromptForm, wsID string) protocol.PromptRunRequest {
	s := p.app
	return protocol.PromptRunRequest{
		Name: form.Prompt.Name, Fields: form.Values, Selection: form.Selection,
		NewSession: true, WorkspaceID: wsID, ProfileID: s.SelectedProfileID.GetUntracked(),
		Defaults: protocol.PromptRunSettings{
			Provider:         s.ComposerProvider.GetUntracked(),
			Model:            s.ComposerModel.GetUntracked(),
			ModeID:           s.ComposerMode.GetUntracked(),
			ThinkingOptionID: s.ComposerThinking.GetUntracked(),
		},
	}
}

// send runs a prompt; done gets the answer on the graph goroutine.
func (p *PromptsState) send(req protocol.PromptRunRequest, done func(protocol.PromptRunResponse, error)) {
	go func() {
		var res protocol.PromptRunResponse
		err := p.app.callAcrossReconnect(30*time.Second, func(ctx context.Context, cl *client.Client) error {
			var err error
			res, err = cl.RunPrompt(ctx, req)
			return err
		})
		p.app.Scope.Post(func() { done(res, err) })
	}()
}

// --- Editing the daemon's library ---

// OpenEditor edits a copy of sp; a built-in prompt is saved as the daemon's edited copy, and a new prompt (empty name) gets its name in the editor.
func (p *PromptsState) OpenEditor(sp protocol.SavedPrompt) {
	if sp.Scope == protocol.PromptScopeRepo {
		return
	}
	cp := sp
	cp.Fields = append([]protocol.PromptField(nil), sp.Fields...)
	p.editorHostID, p.editorHost = p.app.ActiveHostID.GetUntracked(), core.Untracked(p.app.Scope, p.app.ActiveHostName)
	p.app.Scope.Batch(func() {
		p.EditorNew.Set(sp.Name == "")
		p.Editor.Set(&cp)
	})
}

// SaveStashAsPrompt opens the editor on a new prompt holding a stashed prompt's text.
func (p *PromptsState) SaveStashAsPrompt(id string) {
	for _, e := range p.app.Chat.stashUntracked() {
		if e.ID == id {
			p.OpenEditor(protocol.SavedPrompt{Title: PromptStashSnippet(e), Body: e.Text})
			return
		}
	}
}

// Save stores sp in the library of the daemon the editor was opened on and closes the editor once that accepts it; done gets the reason when it was not saved, for the editor to show. An editor that was closed or opened on another prompt meanwhile hears nothing of it, and a refusal is told outside of it. While the app shows another host nothing is saved, as that one may have a prompt of the same name.
func (p *PromptsState) Save(sp protocol.SavedPrompt, done func(error)) {
	if p.app.ActiveHostID.GetUntracked() != p.editorHostID {
		done(errors.New(locales.SavedPromptElsewhere(p.app.Scope, p.editorHost)))
		return
	}
	cl := p.app.HostClient(p.editorHostID)
	if cl == nil {
		done(errors.New(locales.DaemonNotConnected(p.app.Scope)))
		return
	}
	edited := p.Editor.GetUntracked()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		saved, err := cl.UpsertPrompt(ctx, sp)
		p.app.Scope.Post(func() {
			open := p.Editor.GetUntracked() == edited
			if open {
				done(err)
			}
			if err != nil {
				if !open {
					p.app.NotifyError(err.Error())
				}
				return
			}
			if open {
				p.Editor.Set(nil)
			}
			p.app.NotifyInfo(locales.SavedPromptSaved(p.app.Scope, saved.Name))
			p.Refresh()
		})
	}()
}

// ConfirmDelete deletes the prompt waiting in PendingDelete: a daemon prompt, or the edited copy of a built-in one, which resets it.
func (p *PromptsState) ConfirmDelete() {
	sp := p.PendingDelete.GetUntracked()
	p.PendingDelete.Set(nil)
	cl := p.app.askedClient()
	if sp == nil || cl == nil {
		return
	}
	name, gone := sp.Name, !sp.ShadowsBuiltin()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		err := cl.DeletePrompt(ctx, name)
		p.app.Scope.Post(func() {
			if err != nil {
				p.app.NotifyError(err.Error())
				return
			}
			if gone {
				p.app.Shell.ResetShortcut(PromptKeyID(name))
			}
			p.Refresh()
		})
	}()
}

// SavedPromptScopeLabel names where a saved prompt comes from, marking a built-in prompt this host edited.
func SavedPromptScopeLabel(cx *core.Scope, sp protocol.SavedPrompt) string {
	switch {
	case sp.Scope == protocol.PromptScopeRepo:
		return locales.SavedPromptScopeRepo(cx)
	case sp.Scope == protocol.PromptScopeDaemon && sp.ShadowsBuiltin():
		return locales.SavedPromptEdited(cx)
	case sp.Scope == protocol.PromptScopeDaemon:
		return locales.SavedPromptScopeDaemon(cx)
	}
	return locales.SavedPromptScopeBuiltin(cx)
}
