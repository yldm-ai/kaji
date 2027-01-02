//go:build !js

package providers

import (
	"context"
	"errors"
	"time"
)

const (
	// signedOutTTL is how long the answer "no account" is kept. It is short, as the user signs in to make the agent work.
	signedOutTTL  = time.Minute
	signInTimeout = 10 * time.Second
)

var (
	errClaudeSignedOut      = errors.New("Claude Code is not signed in; run `claude auth login`")
	errCodexSignedOut       = errors.New("Codex is not signed in; run `codex login`")
	errPiSignedOut          = errors.New("Pi is not signed in; run `pi` and enter /login, or set the API key of a model provider")
	errAntigravitySignedOut = errors.New("Antigravity is not signed in; run `agy login`")
	errGrokSignedOut        = errors.New("Grok is not signed in; run `grok login`")
)

// signInError is what the entry of a provider without an account says.
func (c *ClaudeProvider) signInError() error { return errClaudeSignedOut }
func (c *CodexProvider) signInError() error  { return errCodexSignedOut }
func (p *PiRPCProvider) signInError() error  { return errPiSignedOut }
func (p *ACPProvider) signInError() error {
	if p.spec.Vendor == "grok" {
		return errGrokSignedOut
	}
	return errAntigravitySignedOut
}

// askSignedOut is lacksAccount for the regular reading of the catalog. It leaves out a command of the user's own: that need not know the question and could send it to a model, every ten minutes.
func (p *profileProvider) askSignedOut(ctx context.Context) bool {
	if len(p.launch.Command) > 0 {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, signInTimeout)
	defer cancel()
	return p.lacksAccount(ctx)
}
