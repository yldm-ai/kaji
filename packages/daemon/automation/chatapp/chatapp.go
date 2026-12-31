//go:build !js

// Package chatapp reads and writes messages in chat services through their official bot interfaces. It opens connections to the service and is never called by it, so the computer needs no public address.
package chatapp

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	retryFirst   = 2 * time.Second
	retryLongest = time.Minute
)

var (
	// ErrToken reports that the service refused the bot's token or the secret of its app.
	ErrToken = errors.New("the token was refused")
	// ErrNoBot reports that the app has no bot.
	ErrNoBot = errors.New("the app has no bot")
	// ErrTaken reports that another program receives this bot's messages.
	ErrTaken = errors.New("another program already receives the messages of this bot")
)

// Person is who wrote a message.
type Person struct {
	// ID never changes, unlike Username.
	ID       string
	Username string
	Name     string
}

// Address is where a message goes: a chat, a topic in it, and the message it answers. Message is empty when it answers none.
type Address struct {
	Chat, Thread, Message string
}

// Message is what someone wrote to the bot.
type Message struct {
	Address
	// Place is the name of the group, and empty in a conversation with the bot alone.
	Place string
	From  Person
	// Text is empty when the message has none, as a sticker.
	Text string
	// Files came with the message. A message may have only files.
	Files []File
	// Relayed is set when From sent on words that somebody else or another bot wrote. Only Telegram tells it; forwarded messages of Discord have no text.
	Relayed bool
}

// Account is the bot in the chat service.
type Account struct {
	// Name is how people find the bot, and empty when the service does not tell it.
	Name string
	// URL is the page from which one writes to the bot or adds it to a server.
	URL string
}

// App is one bot in one chat service.
type App interface {
	// Listen receives messages until ctx ends or the service refuses the bot. ready gets what the service knows about the bot once it accepted it, and may be called again. Messages in a group that are not for the bot are left out.
	Listen(ctx context.Context, ready func(Account), got func(Message)) error
	// Send writes text of any length.
	Send(ctx context.Context, to Address, text string) error
	// SendFile sends one file, a picture as a photo that shows in the chat.
	SendFile(ctx context.Context, to Address, file Upload) error
	// Typing shows for a few seconds that an answer is being written.
	Typing(ctx context.Context, to Address) error
}

// answerer is a service that shows formatting only in messages of another kind. Its Send leaves text as it is, which is what a request for approval needs: nobody may approve something that the service drew differently.
type answerer interface {
	SendAnswer(ctx context.Context, to Address, text string) error
}

// senderNamer is a service whose messages carry only the ID of who wrote them.
type senderNamer interface {
	SenderName(ctx context.Context, message string) (string, error)
}

// SenderName asks who wrote a message, and is empty when the service does not say.
func SenderName(ctx context.Context, app App, message string) string {
	if a, ok := app.(senderNamer); ok {
		if name, err := a.SenderName(ctx, message); err == nil {
			return name
		}
	}
	return ""
}

// marker is a service that shows on a message itself that the bot works on it, until undo.
type marker interface {
	Mark(ctx context.Context, to Address) (undo func(context.Context), err error)
}

// Mark shows on the message that to answers that the bot works on it. ok is false for a service without such a sign, and when the bot may not set it.
func Mark(ctx context.Context, app App, to Address) (undo func(context.Context), ok bool) {
	m, has := app.(marker)
	if !has || to.Message == "" {
		return nil, false
	}
	undo, err := m.Mark(ctx, to)
	return undo, err == nil
}

// SendAnswer writes what an agent answered, with its formatting as far as the service shows it.
func SendAnswer(ctx context.Context, app App, to Address, text string) error {
	if a, ok := app.(answerer); ok {
		return a.SendAnswer(ctx, to, text)
	}
	return app.Send(ctx, to, text)
}

// parts counts the messages that one text became.
type parts struct{ sent, of int }

// failed is the error of the part after those that were sent. Whoever sends the text again must know that its start is in the chat already.
func (p parts) failed(err error) error {
	if p.sent == 0 {
		return err
	}
	return fmt.Errorf("only %d of the %d parts of the text arrived, so sending it again repeats them: %w", p.sent, p.of, err)
}

// sendParts sends one part after the other and stops at the first that fails.
func sendParts(texts []string, send func(i int, part string) error) error {
	for i, part := range texts {
		if err := send(i, part); err != nil {
			return parts{sent: i, of: len(texts)}.failed(err)
		}
	}
	return nil
}

// withRetry does a call again while again says that it can work later, after the wait again names or a growing one.
func withRetry(ctx context.Context, call func() error, again func(error) (bool, time.Duration)) error {
	wait := retryFirst
	for try := 0; ; try++ {
		err := call()
		if err == nil || try == 4 {
			return err
		}
		later, pause := again(err)
		if !later {
			return err
		}
		if pause <= 0 {
			pause = wait
		}
		wait *= 2
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(pause):
		}
	}
}

// split cuts text into parts of at most limit UTF-16 units, which is how the services count, at a line or a word where it can.
func split(text string, limit int) []string {
	var parts []string
	for text = strings.TrimSpace(text); text != ""; {
		end := unitsEnd(text, limit)
		blank := " \n"
		if end < len(text) {
			if i := strings.LastIndexByte(text[:end], '\n'); i > end/2 {
				// The next line keeps its indentation, which code needs.
				end, blank = i, "\n"
			} else if i := strings.LastIndexByte(text[:end], ' '); i > end/2 {
				end = i
			}
		}
		if part := strings.TrimRight(text[:end], " \n"); part != "" {
			parts = append(parts, part)
		}
		text = strings.TrimLeft(text[end:], blank)
	}
	return parts
}

// unitsEnd is the number of bytes at the start of text that hold at most limit UTF-16 units.
func unitsEnd(text string, limit int) int {
	units := 0
	for i, r := range text {
		if units++; r > 0xffff {
			units++
		}
		if units > limit {
			return i
		}
	}
	return len(text)
}

// cutMention removes the first @name from text and reports whether there was one.
func cutMention(text, name string) (string, bool) {
	needle := "@" + strings.ToLower(name)
	if name == "" {
		return text, false
	}
	lower := strings.ToLower(text)
	if len(lower) != len(text) {
		// A letter whose lower case has another length would shift the positions.
		lower = text
	}
	for from := 0; ; {
		i := strings.Index(lower[from:], needle)
		if i < 0 {
			return text, false
		}
		i += from
		end := i + len(needle)
		if next, _ := utf8.DecodeRuneInString(lower[end:]); end == len(lower) || !isNameRune(next) {
			return strings.TrimSpace(text[:i] + text[end:]), true
		}
		from = end
	}
}

func isNameRune(r rune) bool {
	return r == '_' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z'
}

// errNoTyping ends the signs that an answer is being written in a service that has none.
var errNoTyping = errors.New("the service does not show that someone is writing")

// untilAnswered does a call until it works, ctx ends, or refusal makes an error of its answer.
func untilAnswered(ctx context.Context, call func() error, refusal func(error) error) error {
	for wait := retryFirst; ; wait = min(2*wait, retryLongest) {
		err := call()
		if err == nil || ctx.Err() != nil {
			return nil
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
}

// inOrder hands messages on one after the other without holding up the connection they came from. stop waits for the one that is being handled.
func inOrder(ctx context.Context, got func(Message)) (take func(Message), stop func()) {
	ctx, cancel := context.WithCancel(ctx)
	queue, done := make(chan Message, 64), make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-ctx.Done():
				return
			case m := <-queue:
				got(m)
			}
		}
	}()
	take = func(m Message) {
		select {
		case <-ctx.Done():
		case queue <- m:
		}
	}
	return take, func() {
		cancel()
		<-done
	}
}
