( cd apps/kaji && go tool nsgo i18n > ../../s.txt 2>&1; echo "i18n $?" )
( cd packages/daemon && go test ./providers ./session -run 'Error|Retry|FailedTurn|SignIn|Refused|Passing|UsageLimit|Limit' > ../../s.txt 2>&1; echo "daemon $?"; grep -E '^(---|ok|FAIL|\s+---|.*\.go:[0-9]+:)' ../../s.txt | cut -c1-300 | head -40 )
cd apps/kaji
go vet ./internal/state ./internal/ui/... ./internal/uitest/chat > ../../s.txt 2>&1; echo "vet $?"; head -30 ../../s.txt
go test ./internal/state -run 'Resend|Edit|Again|Repair|Dispatch' > ../../s.txt 2>&1; echo "state $?"; grep -E '^(---|ok|FAIL|\s+---|.*\.go:[0-9]+:)' ../../s.txt | cut -c1-300 | head -40
go tool nsgo test -run '^TestKaji(FailedTurn|TurnRetry|BackupModel)$' -v github.com/yldm-ai/kaji/apps/kaji > ../../s.txt 2>&1; echo "scen $?"; grep -E '^(---|===|ok|FAIL|\s+---|.*\.go:[0-9]+:)' ../../s.txt | cut -c1-400 | head -80
exit 0
