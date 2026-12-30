package state

import (
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// ChatPictureMessage is a message of the conversation that a picture can show.
type ChatPictureMessage struct {
	Row  int64
	User bool
	Text string
}

// ChatPictureState is the dialog that makes a picture of some messages of a conversation.
type ChatPictureState struct {
	app      *AppState
	title    string
	Messages *core.Signal[[]ChatPictureMessage] // empty while the dialog is closed
	chosen   *core.Signal[map[int64]bool]
}

func newChatPictureState(cx *core.Scope, app *AppState) *ChatPictureState {
	return &ChatPictureState{app: app, Messages: core.NewSignalFunc(cx, []ChatPictureMessage(nil), nil), chosen: core.NewSignalFunc(cx, map[int64]bool{}, nil)}
}

// Available reports whether this device can draw a whole page as a picture.
func (p *ChatPictureState) Available() bool {
	env := p.app.Scope.Env()
	if !env.HasWebView() {
		return false
	}
	switch env.OS() {
	case core.OSMacOS, core.OSWindows, core.OSLinux:
		return true
	}
	return false
}

// Open reads the selected session's whole conversation and opens the dialog with its last question and answer chosen.
func (p *ChatPictureState) Open() {
	p.app.readActiveConversation(func(snap protocol.SessionSnapshot, rows []protocol.TimelineRow) {
		var messages []ChatPictureMessage
		for _, r := range rows {
			user := r.Item.Type == protocol.TimelineUserMessage
			if text := strings.TrimSpace(r.Item.Text); text != "" && (user || r.Item.Type == protocol.TimelineAssistantMessage) {
				messages = append(messages, ChatPictureMessage{Row: r.Sequence, User: user, Text: protocol.MaskKeys(text)})
			}
		}
		if len(messages) == 0 {
			p.app.NotifyError(locales.ChatNothingToExport(p.app.Scope))
			return
		}
		p.title = snap.Title
		p.chosen.Set(lastExchange(messages))
		p.Messages.Set(messages)
	})
}

// lastExchange is the last message and, when that is an answer, the question before it.
func lastExchange(messages []ChatPictureMessage) map[int64]bool {
	last := len(messages) - 1
	out := map[int64]bool{messages[last].Row: true}
	for i := last; i >= 0; i-- {
		if messages[i].User {
			out[messages[i].Row] = true
			break
		}
	}
	return out
}

func (p *ChatPictureState) Close() { p.Messages.Set(nil) }

func (p *ChatPictureState) Has(row int64) bool { return p.chosen.Get()[row] }

func (p *ChatPictureState) HasAll() bool { return len(p.chosen.Get()) == len(p.Messages.Get()) }

// Choose puts a message into the picture or takes it out.
func (p *ChatPictureState) Choose(row int64, on bool) {
	next := map[int64]bool{}
	for k := range p.chosen.GetUntracked() {
		next[k] = true
	}
	if delete(next, row); on {
		next[row] = true
	}
	p.chosen.Set(next)
}

// ChooseAll puts every message into the picture, or none.
func (p *ChatPictureState) ChooseAll(on bool) {
	next := map[int64]bool{}
	if on {
		for _, m := range p.Messages.GetUntracked() {
			next[m.Row] = true
		}
	}
	p.chosen.Set(next)
}

// Chosen are the messages of the picture in the order of the conversation.
func (p *ChatPictureState) Chosen() []ChatPictureMessage {
	chosen := p.chosen.Get()
	var out []ChatPictureMessage
	for _, m := range p.Messages.Get() {
		if chosen[m.Row] {
			out = append(out, m)
		}
	}
	return out
}

// Copy puts the finished picture on the clipboard.
func (p *ChatPictureState) Copy(png []byte) {
	p.app.Scope.SetClipboardImage(png)
	p.app.NotifyInfo(locales.ChatPictureCopied(p.app.Scope))
}

// Save writes the finished picture to a place the user chooses.
func (p *ChatPictureState) Save(png []byte) {
	p.app.SaveHere(conversationFileName(p.title, ConversationPicture), png)
}
