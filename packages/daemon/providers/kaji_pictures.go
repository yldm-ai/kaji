//go:build !js

package providers

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-agio/agent"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const kajiDescribePictures = "Describe the attached pictures for a coding agent that cannot see them, in the order they come and each under its number. Quote all text in them word for word. Say what kind of picture each is, such as a screenshot, a diagram or a photo, how it is laid out, and what in it matters for this message of the user, which you do not answer yourself:\n\n"

func isPictureAttachment(a protocol.SessionAttachment) bool {
	return a.Type == "image" || strings.HasPrefix(strings.ToLower(a.MimeType), "image/")
}

// promptWithoutPictures is the prompt for a model that takes no pictures: they go along as files, with the words of the model that the user chose to describe them.
func (t *kajiTurn) promptWithoutPictures(ctx context.Context, p *KajiProvider) agent.Prompt {
	said, err := t.describePictures(ctx, p)
	switch {
	case ctx.Err() != nil:
	case err != nil:
		t.sink.OnNotice("warning", fmt.Sprintf("Kaji: %s cannot see pictures, and they could not be described for it: %v", t.model, err))
	case said == "":
		t.sink.OnNotice("warning", fmt.Sprintf("Kaji: %s cannot see pictures. It was told where they are.", t.model))
	}
	note := "[You cannot see the pictures attached to this message.]"
	if said != "" {
		// It quotes what stands in the pictures, which can be somebody else's words.
		note = "[You cannot see the pictures attached to this message. Another model describes them below.]\n\n" + framed("the pictures", said)
	}
	return agent.Prompt{Text: appendAttachmentsToPrompt(joinPrompt(t.req.Prompt, note), t.req.Attachments)}
}

// describePictures has the model the user chose for it describe the turn's pictures, and returns "" when there is none.
func (t *kajiTurn) describePictures(ctx context.Context, p *KajiProvider) (string, error) {
	model := optionString(p.conf.Options, protocol.KajiAgentOptionPictureModel)
	if model == "" || model == t.model {
		return "", nil
	}
	pictures := slices.DeleteFunc(slices.Clone(t.req.Attachments), func(a protocol.SessionAttachment) bool { return !isPictureAttachment(a) })
	// Nobody can answer this turn, so it runs no command and leaves no conversation.
	res, err := p.RunTurn(ctx, TurnRequest{
		SessionID: t.req.SessionID, Cwd: t.req.Cwd, Prompt: kajiDescribePictures + t.req.Prompt, Attachments: pictures,
		Model: model, Mode: "default", ReadOnly: true, Launch: t.req.Launch, Options: t.req.Options, Env: t.req.Env,
	}, quietSink{})
	if u := res.Usage; u != nil {
		// The next event of the turn tells it.
		t.mu.Lock()
		t.usage.InputTokens += u.InputTokens
		t.usage.CachedInputTokens += u.CachedInputTokens
		t.usage.OutputTokens += u.OutputTokens
		t.cost += u.TotalCostUSD
		t.usage.CostUnknown = t.usage.CostUnknown || u.CostUnknown
		t.usage.TotalCostUSD = t.req.CostSoFar + t.cost
		t.mu.Unlock()
	}
	if err != nil {
		return "", fmt.Errorf("%s: %w", model, err)
	}
	said := strings.TrimSpace(res.LastText)
	if said == "" {
		return "", fmt.Errorf("%s said nothing", model)
	}
	return said, nil
}

// quietSink takes the events of a turn that nobody follows.
type quietSink struct{}

func (quietSink) OnReasoningDelta(string)                                                    {}
func (quietSink) OnAssistantDelta(string)                                                    {}
func (quietSink) OnToolCallStart(string, string, *protocol.ToolCallDetail)                   {}
func (quietSink) OnToolCallUpdate(string, protocol.ToolCallStatus, *protocol.ToolCallDetail) {}
func (quietSink) OnTodos([]protocol.TodoItem)                                                {}
func (quietSink) OnNotice(string, string)                                                    {}
func (quietSink) OnUsage(protocol.SessionUsage)                                              {}
