set -u
rc=0
run() { echo "== $*"; go test -count=1 "$@" || { rc=1; echo "FAILED $*"; }; }
go vet ./packages/daemon/session ./packages/daemon/bots ./packages/daemon/schedule ./packages/daemon/server ./apps/cli/... || rc=1
run -race ./packages/daemon/session -run 'TestStop|TestAStopped|Swarm|Gather|Finish|Wake'
run ./packages/daemon/providers -run 'KajiAgent|ACP|Pi|SameFolder|Claude|Ollama'
run ./packages/daemon/bots ./packages/daemon/schedule
run ./packages/daemon/server -run 'Swarm|Abort|Session|Dispatch|Permission|Bot|Schedule'
run ./apps/cli -run 'BotPluginConnector|TestCLIAddsAnotherModelService|Schedule|Contract|Help|Completion|Stop|Swarm'
run ./apps/kaji/internal/ui/screens ./apps/kaji/internal/changelog ./apps/kaji/locales
(cd apps/kaji && echo "== scenarios" && go tool nsgo test -run '^(TestKajiAgentSetup|TestKajiPluginChats|TestKajiSwarmPanel)$' github.com/yldm-ai/kaji/apps/kaji) || { rc=1; echo "FAILED scenarios"; }
echo "joint result $rc"
exit $rc
