//go:build !js

package chatapp

import (
	"cmp"
	"context"
	"errors"
	"io"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
)

// telegramLimit is the longest message Telegram takes.
const telegramLimit = 4096

// telegramRich is how much of an answer goes into one message with formatting. Telegram takes 32768 characters, but also only 500 paragraphs, list items and rows of tables.
const telegramRich = 16000

// telegramPhoto is the largest picture Telegram takes as a photo.
const telegramPhoto = 10 << 20

// telegramOf stands between the ID of the bot and the number of a message. Every bot counts the messages of its conversations from 1, so the number alone would name an old message once another bot takes over.
const telegramOf = "/"

type telegram struct {
	token  string
	server string
}

// NewTelegram is the bot that @BotFather gave the token for. server replaces the address of Telegram, for tests.
func NewTelegram(token, server string) App { return &telegram{token: token, server: server} }

func (t *telegram) client(more ...bot.Option) (*bot.Bot, error) {
	options := append([]bot.Option{bot.WithSkipGetMe()}, more...)
	if t.server != "" {
		options = append(options, bot.WithServerURL(t.server))
	}
	return bot.New(t.token, options...)
}

func (t *telegram) Listen(ctx context.Context, ready func(Account), got func(Message)) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	var me *models.BotFullInfo
	albums := &albums{got: got}
	defer albums.end()
	b, err := t.client(
		bot.WithAllowedUpdates(bot.AllowedUpdates{"message"}),
		// One after the other, so that the messages of a chat keep their order.
		bot.WithNotAsyncHandlers(),
		bot.WithDefaultHandler(func(_ context.Context, b *bot.Bot, u *models.Update) {
			if u.Message == nil {
				return
			}
			m, ok := telegramMessage(u.Message, me)
			m.Files = telegramFiles(b, u.Message)
			albums.add(m, u.Message.MediaGroupID, ok)
		}),
		bot.WithErrorsHandler(func(err error) {
			// The library tries again by itself, which helps only when the connection failed.
			if refused := refusal(err); refused != nil {
				cancel(refused)
			}
		}),
	)
	if err != nil {
		return ErrToken
	}
	for wait := retryFirst; ; wait = min(2*wait, retryLongest) {
		if me, err = b.GetMe(ctx); err == nil {
			break
		}
		if refused := refusal(err); refused != nil {
			return refused
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(wait):
		}
	}
	ready(Account{Name: "@" + me.Username, URL: "https://t.me/" + me.Username})
	b.Start(ctx)
	if err := context.Cause(ctx); !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	return nil
}

func refusal(err error) error {
	switch {
	case errors.Is(err, bot.ErrorUnauthorized), errors.Is(err, bot.ErrorNotFound), errors.Is(err, bot.ErrorForbidden):
		return ErrToken
	case errors.Is(err, bot.ErrorConflict):
		return ErrTaken
	}
	return nil
}

func telegramMessage(m *models.Message, me *models.BotFullInfo) (Message, bool) {
	if m == nil || m.From == nil || m.From.IsBot {
		return Message{}, false
	}
	out := Message{
		Address: Address{Chat: strconv.FormatInt(m.Chat.ID, 10), Message: strconv.FormatInt(me.ID, 10) + telegramOf + strconv.Itoa(m.ID)},
		From:    Person{ID: strconv.FormatInt(m.From.ID, 10), Username: m.From.Username, Name: strings.TrimSpace(m.From.FirstName + " " + m.From.LastName)},
		Text:    strings.TrimSpace(m.Text + m.Caption),
		Relayed: m.ForwardOrigin != nil || m.ViaBot != nil,
	}
	if m.IsTopicMessage {
		out.Thread = strconv.Itoa(m.MessageThreadID)
	}
	if m.Chat.Type == models.ChatTypePrivate {
		return out, true
	}
	if out.Place = m.Chat.Title; out.Place == "" {
		out.Place = "a group"
	}
	text, mentioned := cutMention(out.Text, me.Username)
	out.Text = text
	reply := m.ReplyToMessage != nil && m.ReplyToMessage.From != nil && m.ReplyToMessage.From.ID == me.ID
	return out, mentioned || reply
}

// albumWait is how long after a photo of an album the next one may come.
const albumWait = time.Second

// albums joins the photos of an album, which Telegram sends as one message each, of which only the first has the text.
type albums struct {
	mu    sync.Mutex
	got   func(Message)
	held  *Message
	id    string
	timer *time.Timer
}

// add takes a message, and the ID of its album if it has one. ok tells whether the message is for the bot, which only the first one of an album shows in a group.
func (a *albums) add(m Message, id string, ok bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.held != nil && a.id == id && a.held.Chat == m.Chat {
		a.held.Files = append(a.held.Files, m.Files...)
		if a.held.Text == "" {
			a.held.Text = m.Text
		}
		a.timer.Reset(albumWait)
		return
	}
	a.release()
	switch {
	case !ok:
	case id == "":
		a.got(m)
	default:
		a.held, a.id = &m, id
		a.timer = time.AfterFunc(albumWait, func() {
			a.mu.Lock()
			defer a.mu.Unlock()
			if a.held == &m {
				a.release()
			}
		})
	}
}

func (a *albums) release() {
	if a.held == nil {
		return
	}
	a.timer.Stop()
	m := *a.held
	a.held = nil
	a.got(m)
}

// end hands on what is held, and waits for a message that is being handled.
func (a *albums) end() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.release()
}

// telegramFiles are the files of a message, of a photo the largest one.
func telegramFiles(b *bot.Bot, m *models.Message) []File {
	file := func(id, name, mimeType string, size int64) File {
		return File{Name: name, MimeType: mimeType, open: func(ctx context.Context) (io.ReadCloser, error) {
			if size > MaxFile {
				return nil, ErrFileSize
			}
			f, err := b.GetFile(ctx, &bot.GetFileParams{FileID: id})
			if err != nil {
				return nil, err
			}
			return openAddress(ctx, b.FileDownloadLink(f))
		}}
	}
	switch {
	case len(m.Photo) > 0:
		p := m.Photo[len(m.Photo)-1]
		return []File{file(p.FileID, "photo.jpg", "image/jpeg", int64(p.FileSize))}
	case m.Voice != nil:
		v := file(m.Voice.FileID, "voice.ogg", cmp.Or(m.Voice.MimeType, audioType), m.Voice.FileSize)
		v.Voice = true
		return []File{v}
	case m.Audio != nil:
		return []File{file(m.Audio.FileID, m.Audio.FileName, m.Audio.MimeType, m.Audio.FileSize)}
	case m.Video != nil:
		return []File{file(m.Video.FileID, cmp.Or(m.Video.FileName, "video.mp4"), m.Video.MimeType, m.Video.FileSize)}
	case m.VideoNote != nil:
		return []File{file(m.VideoNote.FileID, "video.mp4", "video/mp4", int64(m.VideoNote.FileSize))}
	case m.Document != nil:
		return []File{file(m.Document.FileID, m.Document.FileName, m.Document.MimeType, m.Document.FileSize)}
	}
	return nil
}

func (t *telegram) SendFile(ctx context.Context, to Address, file Upload) error {
	b, err := t.client(bot.WithHTTPClient(fileTimeout, fileClient))
	if err != nil {
		return err
	}
	chat, thread, _ := telegramAddress(to)
	return withRetry(ctx, func() error {
		data := &models.InputFileUpload{Filename: file.Name, Data: file.reader()}
		if file.picture() && len(file.Data) <= telegramPhoto {
			_, err := b.SendPhoto(ctx, &bot.SendPhotoParams{ChatID: chat, MessageThreadID: thread, Photo: data})
			// Telegram takes no picture that is very long or very wide as a photo.
			if !errors.Is(err, bot.ErrorBadRequest) {
				return err
			}
			data.Data = file.reader()
		}
		_, err := b.SendDocument(ctx, &bot.SendDocumentParams{ChatID: chat, MessageThreadID: thread, Document: data})
		return err
	}, telegramAgain)
}

func (t *telegram) Send(ctx context.Context, to Address, text string) error {
	b, err := t.client()
	if err != nil {
		return err
	}
	chat, thread, message := telegramAddress(to)
	var reply *models.ReplyParameters
	// In a group others may have written meanwhile.
	if chat < 0 && message != 0 {
		reply = &models.ReplyParameters{MessageID: message, AllowSendingWithoutReply: true}
	}
	var done parts
	plain := func(text string) error {
		texts := split(text, telegramLimit)
		// One part of the answer becomes these.
		done.of += len(texts) - 1
		for _, part := range texts {
			params := &bot.SendMessageParams{ChatID: chat, MessageThreadID: thread, Text: part, ReplyParameters: reply, LinkPreviewOptions: &models.LinkPreviewOptions{IsDisabled: bot.True()}}
			if err := withRetry(ctx, func() error {
				_, err := b.SendMessage(ctx, params)
				return err
			}, telegramAgain); err != nil {
				return done.failed(err)
			}
			done.sent++
			reply = nil
		}
		return nil
	}
	if telegramBlocks(text) == nil {
		done.of = 1
		return plain(text)
	}
	texts := splitMarkdown(text, telegramRich)
	done.of = len(texts)
	for _, part := range texts {
		blocks := telegramBlocks(part)
		if blocks != nil {
			params := &bot.SendRichMessageParams{ChatID: chat, MessageThreadID: thread, RichMessage: models.InputRichMessage{Blocks: blocks}, ReplyParameters: reply}
			err := withRetry(ctx, func() error {
				_, err := b.SendRichMessage(ctx, params)
				return err
			}, telegramAgain)
			if err == nil {
				done.sent++
				reply = nil
				continue
			}
			// Telegram refuses what is too long, too deep or too wide for it.
			if !errors.Is(err, bot.ErrorBadRequest) {
				return done.failed(err)
			}
		}
		if err := plain(part); err != nil {
			return err
		}
	}
	return nil
}

// telegramAgain reports whether a call that failed can work later, and after which wait when Telegram named one.
func telegramAgain(err error) (bool, time.Duration) {
	if busy, ok := errors.AsType[*bot.TooManyRequestsError](err); ok {
		return true, time.Duration(busy.RetryAfter) * time.Second
	}
	return refusal(err) == nil && !errors.Is(err, bot.ErrorBadRequest) && !bot.IsMigrateError(err), 0
}

func (t *telegram) Typing(ctx context.Context, to Address) error {
	b, err := t.client()
	if err != nil {
		return err
	}
	chat, thread, _ := telegramAddress(to)
	_, err = b.SendChatAction(ctx, &bot.SendChatActionParams{ChatID: chat, MessageThreadID: thread, Action: models.ChatActionTyping})
	return err
}

func telegramAddress(to Address) (chat int64, thread, message int) {
	chat, _ = strconv.ParseInt(to.Chat, 10, 64)
	thread, _ = strconv.Atoi(to.Thread)
	message, _ = strconv.Atoi(to.Message[strings.LastIndex(to.Message, telegramOf)+1:])
	return chat, thread, message
}
