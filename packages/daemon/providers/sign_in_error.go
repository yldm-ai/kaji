//go:build !js

package providers

import "errors"

// SignInError is a turn failure the provider identified as a missing or refused sign-in (Claude Code authentication_failed, Codex unauthorized).
type SignInError struct {
	Message string
}

func (e *SignInError) Error() string { return e.Message }

// IsSignInError reports whether a turn failed because nobody is signed in to the agent or its key is wrong. Agents that do not name the kind of their failures are read by the status, which decides over the wording, or by the words of a refused sign-in.
func IsSignInError(err error) bool {
	if _, ok := errors.AsType[*SignInError](err); ok {
		return true
	}
	text := err.Error()
	text = text[max(len(text)-maxPassingErrorText, 0):]
	if code := lastErrorStatus(text); code != 0 {
		return code == 401
	}
	return matchesSignInErrorText(text)
}
