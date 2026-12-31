package state

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Side chats (T3 Code side chats): a quick question about a session's work, asked in a separate session beside it so the session keeps working and its history stays clean. They stay out of the session tabs and the subagent track, open in the side pane, are listed under their parent above the composer, and bring their answer back with Add to chat.

// sideChatRequestTimeout bounds creating a side chat, which reads the parent's whole timeline and may send the first prompt.
const sideChatRequestTimeout = 30 * time.Second

// SideChatsOf lists the side chats beside parentID that are not archived, oldest first (tracked).
func (s *AppState) SideChatsOf(parentID string) []protocol.SessionSnapshot {
	if parentID == "" {
		return nil
	}
	var out []protocol.SessionSnapshot
	if s.sessionTree != nil {
		ix := s.sessionTree.Get()
		sp, ok := ix.sideChatSpan[parentID]
		if !ok {
			return nil
		}
		for idx := sp.head; idx >= 0; idx = ix.sideChatNext[idx] {
			a := &ix.sessions[idx]
			if !a.Archived {
				out = append(out, *a)
			}
		}
	} else {
		sessions := s.Sessions.Get()
		for i := range sessions {
			a := &sessions[i]
			if a.SideChatOf == parentID && !a.Archived {
				out = append(out, *a)
			}
		}
	}
	if len(out) > 1 {
		slices.SortStableFunc(out, func(a, b protocol.SessionSnapshot) int { return a.CreatedAt.Compare(b.CreatedAt) })
	}
	return out
}

// SideChat returns the side chat the side pane shows, or nil (tracked).
func (s *AppState) SideChat() *protocol.SessionSnapshot {
	return s.Session(s.SideChatID.Get())
}

// sideChatParent is the session a side chat started from the composer on screen goes beside: the selected session, or the parent of a side chat opened in the main view.
func (s *AppState) sideChatParent() string {
	id := s.SelectedSessionID.GetUntracked()
	if a := s.sessionUntracked(id); a != nil && a.SideChatOf != "" {
		return a.SideChatOf
	}
	return id
}

func (s *AppState) sessionUntracked(id string) *protocol.SessionSnapshot {
	if id == "" {
		return nil
	}
	list := s.Sessions.GetUntracked()
	if idx := s.sessionIdx.findSession(list, id); idx >= 0 {
		return &list[idx]
	}
	return nil
}

// AskInSideChat starts a side chat beside the selected session with the composer's draft as its question, or an empty one to type into when the draft is empty.
func (s *AppState) AskInSideChat() {
	parent := s.sideChatParent()
	if parent == "" {
		s.NotifyError(locales.SideChatNeedsSession(s.Scope))
		return
	}
	text := strings.TrimSpace(s.ComposerDraft.GetUntracked())
	var attachments []protocol.SessionAttachment
	if text != "" {
		if s.Chat.waitsForUpload(s.Chat.ActiveDraftKey()) {
			return
		}
		attachments = append(attachments, s.PendingAttachments.GetUntracked()...)
		s.ComposerDraft.Set("")
		s.PendingAttachments.Set(nil)
		s.Chat.endEdit(s.Chat.ActiveDraftKey())
	}
	s.StartSideChat(parent, text, attachments)
}

// AskAboutInSideChat opens an empty side chat beside the selected session with excerpt quoted in its field, to ask about it.
func (s *AppState) AskAboutInSideChat(excerpt string) {
	parent := s.sideChatParent()
	if parent == "" {
		s.NotifyError(locales.SideChatNeedsSession(s.Scope))
		return
	}
	excerpt, _ = protocol.ClipResponseQuote(excerpt)
	if excerpt != "" {
		excerpt = "> " + strings.ReplaceAll(excerpt, "\n", "\n> ") + "\n\n"
	}
	s.startSideChat(parent, "", nil, excerpt, false, nil)
}

// StartSideChat creates a side chat beside parentID, sending prompt when it is not empty, and opens it in the side pane while that conversation is still on screen. A question that fails to start goes back into the parent's composer as a /side command, ready to send again.
func (s *AppState) StartSideChat(parentID, prompt string, attachments []protocol.SessionAttachment) {
	s.startSideChat(parentID, prompt, attachments, "", false, nil)
}

// StartSideTask applies the user's permission choice before the side chat receives its first instruction. failed runs when it does not start and reports whether the caller keeps the task and the choice. Otherwise the task goes into the composer as a /side command, which loses the choice.
func (s *AppState) StartSideTask(parentID, prompt string, allowChanges bool, failed func() bool) {
	s.startSideChat(parentID, prompt, nil, "", allowChanges, failed)
}

// sideChatRequest asks for a side chat beside parentID, under the ID of the same question when its answer got lost.
func (s *AppState) sideChatRequest(parentID, prompt string, attachments []protocol.SessionAttachment, allowChanges bool) protocol.SideChatCreateRequest {
	if last, ok := s.unansweredSideChats[s.Chat.SessionDraftKey(parentID)]; ok && last.AllowChanges == allowChanges && last.Prompt == prompt && slices.Equal(last.Attachments, attachments) {
		return last
	}
	return protocol.SideChatCreateRequest{ParentSessionID: parentID, Prompt: prompt, AllowChanges: allowChanges, Attachments: attachments, ClientMessageID: newClientMessageID()}
}

// noteSideChatAnswer remembers req when err leaves open whether its side chat exists, and forgets it once that is known.
func (s *AppState) noteSideChatAnswer(key string, req protocol.SideChatCreateRequest, err error) {
	if outboxRetryable(err) {
		if s.unansweredSideChats == nil {
			s.unansweredSideChats = map[string]protocol.SideChatCreateRequest{}
		}
		s.unansweredSideChats[key] = req
	} else if s.unansweredSideChats[key].ClientMessageID == req.ClientMessageID {
		delete(s.unansweredSideChats, key)
	}
}

// startSideChat is StartSideChat with opening in the field of the side chat. A question that failed does not keep goes into the composer.
func (s *AppState) startSideChat(parentID, prompt string, attachments []protocol.SessionAttachment, opening string, allowChanges bool, failed func() bool) {
	prompt = strings.TrimSpace(prompt)
	host := s.ActiveHostID.GetUntracked()
	key := s.Chat.SessionDraftKey(parentID)
	restore := func(err error) {
		s.NotifyError(s.UserError(err))
		if failed != nil && failed() {
			return
		}
		if prompt != "" || len(attachments) > 0 {
			s.Chat.RestoreDraft(key, strings.TrimSpace("/side "+prompt), attachments)
		}
	}
	cl := s.Client()
	if cl == nil {
		restore(errors.New(locales.DaemonNotConnected(s.Scope)))
		return
	}
	req := s.sideChatRequest(parentID, prompt, attachments, allowChanges)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), sideChatRequestTimeout)
		defer cancel()
		side, err := cl.CreateSideChat(ctx, req)
		s.Scope.Post(func() {
			if prompt != "" {
				s.noteSideChatAnswer(key, req, err)
			}
			if err != nil {
				restore(err)
				return
			}
			if opening != "" {
				s.setSideChatDraft(sideChatDraftKey(host, side.ID), opening)
			}
			if host != s.ActiveHostID.GetUntracked() {
				return
			}
			s.upsertSession(side)
			// Starting one can take a while, and the user may read another conversation by now.
			if s.sideChatParent() == parentID {
				s.OpenSideChat(side.ID)
			}
		})
	}()
}

// OpenSideChat shows side chat id in the side pane: beside the conversation on wide windows, in a sheet on compact ones.
func (s *AppState) OpenSideChat(id string) {
	if id == "" {
		return
	}
	s.SideChatID.Set(id)
	if s.ActivePane.GetUntracked() == PaneSideChat {
		s.ActivePane.Set(PaneChat)
	}
	s.SplitPane.Set(PaneSideChat)
	s.LoadTimeline(id)
}

// CloseSideChat closes the side pane. A side chat that never got a message is deleted as it closes, as T3 Code deletes an unused side chat; the others stay listed under their parent.
func (s *AppState) CloseSideChat() {
	id := s.SideChatID.GetUntracked()
	s.releaseSideChatPane(id)
	if side := s.sessionUntracked(id); side != nil && side.SideChatOf != "" && s.sideChatUnused(*side) {
		s.DeleteSession(id)
	}
}

// releaseSideChatPane closes the side pane when it shows id, which was archived or deleted.
func (s *AppState) releaseSideChatPane(id string) {
	if id == "" || s.SideChatID.GetUntracked() != id {
		return
	}
	s.SideChatID.Set("")
	if s.SplitPane.GetUntracked() == PaneSideChat {
		s.SplitPane.Set("")
	}
	if s.ActivePane.GetUntracked() == PaneSideChat {
		s.ActivePane.Set(PaneChat)
	}
}

// sideChatUnused reports whether a side chat never got a message: nothing sent, queued or running, and no user row in what the session holds of its timeline.
func (s *AppState) sideChatUnused(a protocol.SessionSnapshot) bool {
	if a.LastUserText != "" || len(a.QueuedMessages) > 0 || a.Status == protocol.SessionStatusRunning || a.Status == protocol.SessionStatusInitializing {
		return false
	}
	for _, r := range s.TimelineSignal(a.ID).GetUntracked() {
		if r.Item.Type == protocol.TimelineUserMessage {
			return false
		}
	}
	return true
}

// DeleteSession removes a session of the active host for good, with its side chats, messages, checkpoints and pictures. What it changed in files stays.
func (s *AppState) DeleteSession(id string) {
	cl, host := s.Client(), s.ActiveHostID.GetUntracked()
	if cl == nil {
		s.NotifyError(locales.DaemonNotConnected(s.Scope))
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		err := cl.DeleteSession(ctx, id)
		s.Scope.Post(func() {
			if err != nil {
				s.NotifyError(err.Error())
				return
			}
			if s.ActiveHostID.GetUntracked() != host {
				return
			}
			s.removeSession(id)
		})
	}()
}

// sideChatDraftKey is where the next message to side chat id waits, among the answers to questions.
func sideChatDraftKey(host, id string) string { return hostDraftKey(host, "side-chat:"+id) }

// SideChatText is what is written for the next message to side chat id (tracked). It stays while another one is open or the pane is closed.
func (s *AppState) SideChatText(id string) string {
	return s.QuestionAnswers.Get()[sideChatDraftKey(s.ActiveHostID.Get(), id)].Notes
}

// SetSideChatText keeps text as what is written for the next message to side chat id.
func (s *AppState) SetSideChatText(id, text string) {
	s.setSideChatDraft(sideChatDraftKey(s.ActiveHostID.GetUntracked(), id), text)
}

func (s *AppState) setSideChatDraft(key, text string) {
	next := maps.Clone(s.QuestionAnswers.GetUntracked())
	if next == nil {
		next = map[string]QuestionAnswer{}
	}
	if text == "" {
		delete(next, key)
	} else {
		next[key] = QuestionAnswer{Notes: text}
	}
	s.QuestionAnswers.Set(next)
}

// SideChatFiles are the files that go with the next message to side chat id (tracked).
func (s *AppState) SideChatFiles(id string) []protocol.SessionAttachment {
	return s.QuestionAttachments(sideChatDraftKey(s.ActiveHostID.Get(), id), "")
}

// AttachSideChatFiles adds files to the next message to side chat id.
func (s *AppState) AttachSideChatFiles(id string, files []core.File) {
	s.AttachQuestionFiles(id, sideChatDraftKey(s.ActiveHostID.GetUntracked(), id), "", files)
}

// AttachSideChatPasted adds the pictures and files of a paste to the next message to side chat id.
func (s *AppState) AttachSideChatPasted(id string, p core.PasteEvent) {
	s.AttachQuestionPasted(id, sideChatDraftKey(s.ActiveHostID.GetUntracked(), id), "", p)
}

// RemoveSideChatFile takes the file at path out of the next message to side chat id.
func (s *AppState) RemoveSideChatFile(id, path string) {
	s.RemoveQuestionAttachment(sideChatDraftKey(s.ActiveHostID.GetUntracked(), id), "", path)
}

// SendSideChatPrompt sends what is written for side chat id with its files. Both come back when they do not arrive.
func (s *AppState) SendSideChatPrompt(id string) {
	key := sideChatDraftKey(s.ActiveHostID.GetUntracked(), id)
	text := strings.TrimSpace(s.QuestionAnswers.GetUntracked()[key].Notes)
	files := s.QuestionDraftAttachments(key)[""]
	if id == "" || text == "" && len(files) == 0 {
		return
	}
	cl := s.Client()
	if cl == nil {
		s.NotifyError(locales.DaemonNotConnected(s.Scope))
		return
	}
	s.sendBeside(cl, id, text, files, s.takeQuestionDraft(key))
}

// SendQuickFollowUp sends text as the next message to session id of the quick task panel, whose field is its own. restore gets the text back when it does not arrive.
func (s *AppState) SendQuickFollowUp(id, text string, restore func(string)) {
	text = strings.TrimSpace(text)
	if id == "" || text == "" {
		return
	}
	cl := s.Client()
	if cl == nil {
		s.NotifyError(locales.DaemonNotConnected(s.Scope))
		restore(text)
		return
	}
	s.sendBeside(cl, id, text, nil, func() { restore(text) })
}

// sendBeside sends a message to session id, which shows beside the main conversation. restore runs when it does not arrive.
func (s *AppState) sendBeside(cl *client.Client, id, text string, files []protocol.SessionAttachment, restore func()) {
	host := s.ActiveHostID.GetUntracked()
	req := protocol.SendSessionMessageRequest{SessionID: id, Text: text, Attachments: files, ClientMessageID: newClientMessageID()}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		ag, err := cl.SendMessage(ctx, req)
		s.Scope.Post(func() {
			if err != nil {
				s.NotifyError(err.Error())
				restore()
				return
			}
			if host == s.ActiveHostID.GetUntracked() {
				s.upsertSession(ag)
			}
		})
	}()
}

// AllowSideChatChanges lets side chat id work as its mode allows, or holds it to reading again.
func (s *AppState) AllowSideChatChanges(id string, allow bool) {
	cl := s.askedClient()
	if cl == nil || id == "" {
		return
	}
	host := s.ActiveHostID.GetUntracked()
	readOnly := !allow
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		a, err := cl.UpdateSession(ctx, protocol.UpdateSessionRequest{SessionID: id, ReadOnly: &readOnly})
		s.Scope.Post(func() {
			if err != nil {
				s.NotifyError(err.Error())
				return
			}
			if host != s.ActiveHostID.GetUntracked() {
				return
			}
			s.upsertSession(a)
			if a.ReadOnly != readOnly {
				// A daemon from before the switch keeps the side chat as free as it was.
				s.NotifyError(locales.DaemonFeatureUnavailable(s.Scope))
			}
		})
	}()
}

// StopSideChat interrupts side chat id's running turn.
func (s *AppState) StopSideChat(id string) { s.abortSession(id) }

// SideChatAnswer is the side chat's latest finished assistant reply in rows, or "".
func SideChatAnswer(rows []protocol.TimelineRow) string {
	for i := len(rows) - 1; i >= 0; i-- {
		item := rows[i].Item
		if item.Type == protocol.TimelineAssistantMessage && !item.Streaming && strings.TrimSpace(item.Text) != "" {
			return item.Text
		}
	}
	return ""
}

// AddSideChatToChat brings side chat id's latest answer into its parent's composer as a quoted chip (T3 Code "Add to chat") and shows the parent, so the next prompt carries it.
func (s *AppState) AddSideChatToChat(id string) {
	side := s.sessionUntracked(id)
	if side == nil || side.SideChatOf == "" {
		return
	}
	answer, clipped := protocol.ClipResponseQuote(SideChatAnswer(s.TimelineSignal(id).GetUntracked()))
	if answer == "" {
		s.NotifyError(locales.SideChatNoAnswer(s.Scope))
		return
	}
	att := protocol.SessionAttachment{Type: protocol.AttachmentSideChatResult, Name: side.Title, Path: side.ID, MimeType: "application/kaji-side-chat-result", Data: answer}
	if s.SelectedSessionID.GetUntracked() != side.SideChatOf {
		s.SelectSession(side.SideChatOf)
	}
	key := s.Chat.SessionDraftKey(side.SideChatOf)
	for _, a := range s.Chat.Draft(key).Attachments {
		if AttachmentKey(a) == AttachmentKey(att) {
			return
		}
	}
	s.Chat.appendAttachment(key, att)
	if clipped {
		s.NotifyInfo(locales.ComposerQuoteClipped(s.Scope, strconv.Itoa(protocol.ResponseQuoteMaxChars)))
	}
}

// OpenSideChatInMain shows side chat id in the main conversation, where its questions and approvals can be answered in full.
func (s *AppState) OpenSideChatInMain(id string) {
	s.releaseSideChatPane(id)
	s.SelectSession(id)
}
