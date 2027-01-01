//go:build !js

package providers

import (
	"errors"

	"github.com/yldm-ai/kaji/packages/daemon/internal/stdiorpc"
)

// SignInError is a turn failure the provider identified as a missing or refused sign-in (Claude Code authentication_failed, Codex unauthorized, Muse authRequired).
type SignInError struct {
	Message string
}

func (e *SignInError) Error() string { return e.Message }

// IsSignInError reports whether a turn failed because nobody is signed in to the agent or its key is wrong. Agents that do not name the kind of their failures are read by the status, which decides over the wording, or by the words of a refused sign-in.
func IsSignInError(err error) bool {
	if err == nil {
		return false
	}
	if _, ok := errors.AsType[*SignInError](err); ok {
		return true
	}
	// The Agent Client Protocol has a code of its own for it, which other programs use for any fault of theirs.
	if rpcErr, ok := errors.AsType[*stdiorpc.Error](err); ok && rpcErr.Code == acpAuthRequired && matchesACPLoginText(rpcErr.Message) {
		return true
	}
	text := err.Error()
	text = text[max(len(text)-maxPassingErrorText, 0):]
	if code := lastErrorStatus(text); code != 0 {
		return code == 401 || code == 400 && matchesRefusedKeyText(text)
	}
	return matchesSignInErrorText(text)
}
