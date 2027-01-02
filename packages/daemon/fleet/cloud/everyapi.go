//go:build !js

package cloud

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"os/exec"
	"strconv"
	"strings"
	"time"

	jsonv2 "github.com/go-json-experiment/json"
	"github.com/yldm-ai/kaji/packages/daemon/internal/childenv"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// Tokens issues the EveryAPI tokens of nodes. Each node has one of its own, found by its name, which stops working when the node is destroyed. The account that they belong to never leaves this computer.
type Tokens interface {
	// Issue creates a token called name, which works only from address and spends at most quotaUSD, or any amount with protocol.UnlimitedEveryAPIQuotaUSD.
	Issue(ctx context.Context, name, address string, quotaUSD float64) (Token, error)
	// Revoke deletes the tokens called name; it succeeds when there is none.
	Revoke(ctx context.Context, name string) error
}

// Token is what a node needs to use EveryAPI.
type Token struct {
	Key string
	// Gateway is the address of the account's gateway.
	Gateway string
}

// tokenTTL ends the token of a node that was never destroyed, for example because its daemon is gone.
const tokenTTL = 90 * day

// isTokenKey reports whether s matches ^[A-Za-z0-9_-]{32,}$: what the CLI prints for a key (48 letters and digits, with or without the "sk-everyapi-" prefix). A message or a masked key does not match.
func isTokenKey(s string) bool {
	if len(s) < 32 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

// EveryAPI issues tokens with the everyapi CLI of this computer, under the account that is signed in there.
type EveryAPI struct {
	// Run and HTTP replace the CLI and the network (tests).
	Run  func(ctx context.Context, args ...string) (string, error)
	HTTP *http.Client
}

// NewEveryAPI uses the installed CLI.
func NewEveryAPI() EveryAPI {
	return EveryAPI{Run: runEveryAPI, HTTP: &http.Client{Timeout: callTimeout}}
}

func runEveryAPI(ctx context.Context, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "everyapi", args...)
	// Only a CLI without a language in its settings follows this, so what it prints for people is never read by its words.
	cmd.Env = append(childenv.Environ(), "EVERYAPI_LANG=en")
	cmd.WaitDelay = time.Second
	var out, problem bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &problem
	err := cmd.Run()
	switch {
	case errors.Is(err, exec.ErrNotFound):
		return "", errors.New("the everyapi CLI is not installed on the daemon's computer")
	case ctx.Err() != nil:
		return "", ctx.Err()
	case err != nil:
		// Not the standard output, which can hold a key.
		return "", fmt.Errorf("everyapi %s: %w: %s", args[0], err, strings.TrimSpace(problem.String()))
	}
	return out.String(), nil
}

// find returns the IDs of the tokens called name. A line of the list is "  [#42] name — Enabled, group=(auto)".
func (e EveryAPI) find(ctx context.Context, name string) ([]string, error) {
	ids, err := e.ids(ctx)
	return ids[name], err
}

// Account returns why this computer cannot issue tokens. A computer that only has the key of a node is not signed in to an account.
func (e EveryAPI) Account(ctx context.Context) error {
	_, err := e.ids(ctx)
	return err
}

// ids returns the IDs of all tokens by their name.
func (e EveryAPI) ids(ctx context.Context) (map[string][]string, error) {
	out, err := e.Run(ctx, "token", "list")
	if err != nil {
		return nil, err
	}
	ids := map[string][]string{}
	for line := range strings.Lines(out) {
		id, rest, ok := strings.Cut(strings.TrimPrefix(strings.TrimSpace(line), "[#"), "] ")
		if !ok {
			continue
		}
		at := strings.LastIndex(rest, " — ")
		if _, err := strconv.Atoi(id); err == nil && at >= 0 {
			ids[rest[:at]] = append(ids[rest[:at]], id)
		}
	}
	return ids, nil
}

// Credential returns the address of the account's API, with its /v1, and the key that the account's requests use.
func (e EveryAPI) Credential(ctx context.Context) (baseURL, key string, err error) {
	out, err := e.Run(ctx, "auth", "credential")
	if err != nil {
		return "", "", err
	}
	var account struct {
		BaseURL string `json:"base_url"`
		APIKey  string `json:"api_key"`
	}
	// The parser's error could quote the account's key.
	if jsonv2.Unmarshal([]byte(out), &account, cloudJSONUnmarshalOpts) != nil || account.BaseURL == "" {
		return "", "", errors.New("the everyapi CLI does not name its gateway")
	}
	return account.BaseURL, account.APIKey, nil
}

// gateway returns the address of the account's gateway and how many units of quota it counts for one USD.
func (e EveryAPI) gateway(ctx context.Context) (address string, perUSD float64, err error) {
	base, _, err := e.Credential(ctx)
	if err != nil {
		return "", 0, err
	}
	address = strings.TrimSuffix(base, "/v1")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address+"/api/status", nil)
	if err != nil {
		return "", 0, err
	}
	resp, err := e.HTTP.Do(req)
	if err != nil {
		return "", 0, err
	}
	defer resp.Body.Close()
	var status struct {
		Data struct {
			QuotaPerUnit float64 `json:"quota_per_unit"`
		} `json:"data"`
	}
	if err := jsonv2.UnmarshalRead(resp.Body, &status, cloudJSONUnmarshalOpts); err != nil || status.Data.QuotaPerUnit <= 0 {
		return "", 0, fmt.Errorf("%s does not say what its quota is worth (%s)", address, resp.Status)
	}
	return address, status.Data.QuotaPerUnit, nil
}

func (e EveryAPI) Issue(ctx context.Context, name, address string, quotaUSD float64) (Token, error) {
	return e.IssueFor(ctx, name, address, quotaUSD, tokenTTL)
}

// IssueFor creates a token that ends after ttl. Without an address it works from everywhere, for computers whose address changes.
func (e EveryAPI) IssueFor(ctx context.Context, name, address string, quotaUSD float64, ttl time.Duration) (Token, error) {
	gateway, perUSD, err := e.gateway(ctx)
	if err != nil {
		return Token{}, err
	}
	// It ends by itself and works from one address where that is known: agents run whatever a repository tells them on a machine with an open SSH port.
	args := []string{"token", "create", "--name", name, "--expires", strconv.FormatInt(time.Now().Add(ttl).Unix(), 10)}
	if quotaUSD == protocol.UnlimitedEveryAPIQuotaUSD {
		args = append(args, "--unlimited")
	} else {
		args = append(args, "--quota", strconv.FormatInt(max(int64(quotaUSD*perUSD), 1), 10))
	}
	if address != "" {
		args = append(args, "--ip", address)
	}
	if _, err := e.Run(ctx, args...); err != nil {
		return Token{}, err
	}
	return e.key(ctx, name, gateway)
}

// Unlimit takes the limit off the token called name. Its key, address and end stay. A token that is used up is enabled again too, because the gateway marks it as exhausted.
func (e EveryAPI) Unlimit(ctx context.Context, name string, usedUp bool) error {
	ids, err := e.find(ctx, name)
	if err != nil {
		return err
	}
	if len(ids) != 1 {
		return fmt.Errorf("everyapi lists %d tokens called %s instead of one", len(ids), name)
	}
	if _, err := e.Run(ctx, "token", "update", ids[0], "--unlimited"); err != nil || !usedUp {
		return err
	}
	_, err = e.Run(ctx, "token", "enable", ids[0])
	return err
}

// key reads the key of the only token called name. The CLI does not tell the ID of a new one.
func (e EveryAPI) key(ctx context.Context, name, gateway string) (Token, error) {
	ids, err := e.find(ctx, name)
	if err != nil {
		return Token{}, err
	}
	if len(ids) != 1 {
		return Token{}, fmt.Errorf("everyapi lists %d tokens called %s instead of one", len(ids), name)
	}
	key, err := e.Run(ctx, "token", "key", ids[0])
	if err != nil {
		return Token{}, err
	}
	key = strings.TrimSpace(key)
	if !isTokenKey(key) {
		return Token{}, fmt.Errorf("everyapi printed no key for the token %s", name)
	}
	return Token{Key: key, Gateway: gateway}, nil
}

func (e EveryAPI) Revoke(ctx context.Context, name string) error {
	ids, err := e.find(ctx, name)
	for _, id := range ids {
		_, failed := e.Run(ctx, "token", "revoke", id, "-y")
		err = errors.Join(err, failed)
	}
	return err
}

// tokenScript writes the node's token where the everyapi CLI reads it and starts each agent once through the gateway, which refuses a key that does not work. The file has no access to the account, only the key.
func tokenScript(t Token) (string, error) {
	creds := struct {
		APIBase  string `json:"api_base"`
		RelayKey string `json:"relay_key"`
	}{APIBase: t.Gateway, RelayKey: t.Key}
	b, err := jsonv2.Marshal(&creds, cloudJSONMarshalOpts)
	if err != nil {
		return "", err
	}
	const head = `umask 077
mkdir -p "$HOME/.config/everyapi" || exit 1
base64 -d >"$HOME/.config/everyapi/credentials.json" <<'KAJI_TOKEN' || exit 1
`
	const tail = `KAJI_TOKEN
failed=0
for agent in claude codex antigravity; do
  if ! problem=$(timeout 60 everyapi use "$agent" -- --version 2>&1 </dev/null); then
    echo "$agent: $problem"
    failed=1
  fi
done
# A node from an older image has no Pi or OpenCode, and its other agents work without them.
for agent in pi opencode; do
  if command -v "$agent" >/dev/null && ! problem=$(timeout 60 everyapi use "$agent" -- --version 2>&1 </dev/null); then
    echo "$agent: $problem"
    failed=1
  fi
done
exit "$failed"
`
	enc := base64.StdEncoding.EncodeToString(b)
	wrapped := wrap(enc)
	var sb strings.Builder
	sb.Grow(len(head) + len(wrapped) + len(tail))
	sb.WriteString(head)
	sb.WriteString(wrapped)
	sb.WriteString(tail)
	return sb.String(), nil
}
