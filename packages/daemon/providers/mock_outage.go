//go:build !js

package providers

import (
	"context"
	"errors"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// demoOutagePrompt in a demo prompt makes the demo agent give up on its model service once, so the wait before the next try can be seen without a real outage.
const demoOutagePrompt = "during an outage"

// demoLostSessionPrompt in a demo prompt makes the demo agent forget the conversation once, so starting over with the chat history can be seen without deleting an agent's files.
const demoLostSessionPrompt = "after a long break"

// demoForgetfulPrompt in a demo prompt makes the demo agent one that cannot reopen the conversation for the next message.
const demoForgetfulPrompt = "then forget all of it"

func demoHandle(req TurnRequest) *protocol.SessionPersistenceHandle {
	handle := &protocol.SessionPersistenceHandle{Provider: "demo", ProviderSessionID: "demo-" + req.SessionID}
	if strings.Contains(strings.ToLower(req.Prompt), demoForgetfulPrompt) {
		handle.Metadata = map[string]any{neverReopensKey: true}
	}
	return handle
}

// demoRefusedPrompt in a demo prompt makes the demo agent's default model refuse the account, so a backup model can be seen taking over.
const demoRefusedPrompt = "without the fast model"

func (m *MockProvider) runDemoOutage(ctx context.Context, req TurnRequest, sink EventSink) error {
	if strings.Contains(strings.ToLower(req.Prompt), demoRefusedPrompt) && (req.Model == "" || req.Model == "kaji-fast") {
		return errors.New("API Error: 403 This account has no access to the model")
	}
	if !strings.Contains(strings.ToLower(req.Prompt), demoOutagePrompt) {
		return nil
	}
	sink.OnAssistantDelta("I'll look at the failing test first.")
	if err := m.sleep(ctx, m.StepDelay); err != nil {
		return err
	}
	return errors.New("API Error: 529 Overloaded")
}
