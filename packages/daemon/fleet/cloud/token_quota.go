//go:build !js

package cloud

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// TokenQuota is what a token may still spend. LeftUSD is below zero when the last request cost more than was left.
type TokenQuota struct {
	LeftUSD   float64
	Unlimited bool
}

// State judges the quota of a token that was issued with limit US dollars.
func (q TokenQuota) State(limit float64) protocol.NodeQuotaState {
	if q.Unlimited {
		return ""
	}
	return protocol.NodeQuotaOf(q.LeftUSD, limit)
}

// Quota returns what the tokens with these names have left, as far as that can be read. It changes nothing.
func (e EveryAPI) Quota(ctx context.Context, names []string) (map[string]TokenQuota, error) {
	_, perUSD, err := e.gateway(ctx)
	if err != nil {
		return nil, err
	}
	ids, err := e.ids(ctx)
	if err != nil {
		return nil, err
	}
	out := map[string]TokenQuota{}
	for _, name := range names {
		if len(ids[name]) != 1 {
			continue
		}
		shown, e := e.Run(ctx, "token", "show", ids[name][0])
		if e == nil {
			var q TokenQuota
			if q, e = parseQuota(shown, perUSD); e == nil {
				out[name] = q
			}
		}
		if e != nil {
			// The others are still worth knowing.
			err = errors.Join(err, fmt.Errorf("%s: %w", name, e))
		}
	}
	return out, err
}

// The CLI prints in the language of its own settings, which wins over EVERYAPI_LANG, so these go by the shape of the line and not by its words: "quota:  -39075 remain / 25039075 used", "额度：  剩余 -39075 / 已用 25039075", and without a limit "quota:  unlimited (used 1578052)". What is left comes first in every language.
var (
	quotaLeft      = regexp.MustCompile(`(?m)[:：][ \t]+(?:\p{L}+ )?(-?\d+)(?: \p{L}+)? / (?:\p{L}+ )?\d+(?: \p{L}+)?[ \t\r]*$`)
	quotaUnlimited = regexp.MustCompile(`(?m)[:：][ \t]+\p{L}+(?: \p{L}+)* ?[(（]\p{L}+ \d+[)）][ \t\r]*$`)
)

// parseQuota reads the quota from what `everyapi token show` prints.
func parseQuota(shown string, perUSD float64) (TokenQuota, error) {
	if m := quotaLeft.FindStringSubmatch(shown); m != nil {
		left, err := strconv.ParseFloat(m[1], 64)
		return TokenQuota{LeftUSD: left / perUSD}, err
	}
	if quotaUnlimited.MatchString(shown) {
		return TokenQuota{Unlimited: true}, nil
	}
	return TokenQuota{}, errors.New("everyapi does not show what a token has left")
}

// Key returns the key of the token called name.
func (e EveryAPI) Key(ctx context.Context, name string) (Token, error) {
	gateway, _, err := e.gateway(ctx)
	if err != nil {
		return Token{}, err
	}
	return e.key(ctx, name, gateway)
}

// RestoreToken puts the key of a cloud node back that the everyapi CLI deleted there. The token stays the same, and so does what it may spend.
func (m *Manager) RestoreToken(ctx context.Context, host string, key func(ctx context.Context, name string) (Token, error)) error {
	n := m.byHost(host)
	if n == nil {
		return errors.New("there is no such cloud node")
	}
	rec := m.record(n)
	if rec.Node.Phase != protocol.CloudNodeReady {
		return errors.New("the cloud node is not ready")
	}
	target, err := nodeTarget(m.dir(rec.Node.ID), rec.Node.Address)
	if err != nil {
		return err
	}
	token, err := key(ctx, tokenName(rec.Node.ID))
	if err != nil {
		return err
	}
	script, err := tokenScript(token)
	if err != nil {
		return err
	}
	if _, err := m.o.Run(ctx, target, unlessSignedIn+script); err != nil {
		return errors.New(strings.ReplaceAll(err.Error(), token.Key, "[key]"))
	}
	return nil
}

// unlessSignedIn ends a script on a node where somebody signed in to an account.
const unlessSignedIn = `if grep -Eqs '"access_token": *"[^"]' "$HOME/.config/everyapi/credentials.json"; then exit 0; fi
`
