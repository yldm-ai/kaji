//go:build !js && !windows

package providers

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestSignedOut(t *testing.T) {
	withoutOpenAIKeys(t)
	const codex = `#!/bin/sh
while IFS= read -r line; do
	id=$(printf '%%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
	case $line in
	*'"initialize"'*) echo '{"jsonrpc":"2.0","id":'$id',"result":{}}' ;;
	*'"account/read"'*) echo '{"jsonrpc":"2.0","id":'$id',%s}' ;;
	esac
done
`
	const pi = `#!/bin/sh
while IFS= read -r line; do
	echo '{"id":"probe-1","type":"response","success":true,"data":%s}'
done
`
	// Without the version it would take "auth status" for a prompt, so it notes that it was asked.
	const claude = `#!/bin/sh
case $1 in
--version) echo '%s (Claude Code)' ;;
*) echo "$@" >> "$0.asked"; %s ;;
esac
`
	for _, c := range []struct {
		name, provider, program string
		env                     map[string]string
		want, asked             bool
	}{
		{name: "Codex without an account", provider: "codex", program: fmt.Sprintf(codex, `"result":{"account":null,"requiresOpenaiAuth":true}`), want: true},
		{name: "Codex with an account", provider: "codex", program: fmt.Sprintf(codex, `"result":{"account":{"type":"chatgpt"},"requiresOpenaiAuth":true}`)},
		{name: "Codex with a model provider that needs none", provider: "codex", program: fmt.Sprintf(codex, `"result":{"account":null,"requiresOpenaiAuth":false}`)},
		{name: "Codex at an address of its own", provider: "codex", env: map[string]string{"OPENAI_BASE_URL": "https://relay.example.com/"}, program: fmt.Sprintf(codex, `"result":{"account":null,"requiresOpenaiAuth":true}`)},
		{name: "Codex with a key", provider: "codex", env: map[string]string{"OPENAI_API_KEY": "sk-test"}, program: fmt.Sprintf(codex, `"result":{"account":null,"requiresOpenaiAuth":true}`)},
		{name: "Codex that does not know the question", provider: "codex", program: fmt.Sprintf(codex, `"error":{"code":-32601,"message":"unknown method"}`)},
		{name: "Codex that ends at once", provider: "codex", program: "#!/bin/sh\nexit 1\n"},
		{name: "Claude Code without an account", provider: "claude", program: fmt.Sprintf(claude, "2.1.358", `echo '{"loggedIn": false}'; exit 1`), want: true, asked: true},
		{name: "Claude Code with an account", provider: "claude", program: fmt.Sprintf(claude, "2.1.358", `echo '{"loggedIn": true}'`), asked: true},
		{name: "Claude Code with a notice before the answer", provider: "claude", program: fmt.Sprintf(claude, "2.1.358", `echo "A new version is available"; echo '{"loggedIn": false}'; exit 1`), want: true, asked: true},
		{name: "Claude Code without a clear answer", provider: "claude", program: fmt.Sprintf(claude, "2.1.358", `echo 'Not logged in'; exit 1`), asked: true},
		{name: "Claude Code that would take it for a prompt", provider: "claude", program: fmt.Sprintf(claude, "2.1.40", `echo '{"loggedIn": false}'; exit 1`)},
		{name: "Pi without a model to use", provider: "pi", program: fmt.Sprintf(pi, `{"models":[]}`), want: true},
		{name: "Pi with a model", provider: "pi", program: fmt.Sprintf(pi, `{"models":[{"provider":"anthropic","id":"claude-x"}]}`)},
		{name: "Pi without a clear answer", provider: "pi", program: fmt.Sprintf(pi, `{}`)},
		{name: "Pi that ends at once", provider: "pi", program: "#!/bin/sh\nexit 1\n"},
		{name: "an agent that cannot tell", provider: "opencode", program: "#!/bin/sh\nexit 1\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			bin := filepath.Join(t.TempDir(), "agent")
			if err := writeProgram(bin, c.program); err != nil {
				t.Fatal(err)
			}
			reg := NewRegistry(protocol.DaemonConfig{Providers: map[string]protocol.ProviderUserConf{c.provider: {BinaryPath: bin, Env: c.env}}})
			t.Cleanup(reg.Close)
			prov, ok := reg.Get(c.provider)
			if !ok {
				t.Fatalf("no provider %s", c.provider)
			}
			if got := SignedOut(t.Context(), prov); got != c.want {
				t.Errorf("signed out = %v, want %v", got, c.want)
			}
			if _, err := os.Stat(bin + ".asked"); (err == nil) != c.asked {
				t.Errorf("asked for the account = %v, want %v", err == nil, c.asked)
			}
		})
	}
}
