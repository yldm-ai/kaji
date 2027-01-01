//go:build !js

package autoreview

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// evading are commands that write, delete, run a program or show a secret, although they look like ones that only read. The first groups were seen to do it in bash, in zsh or in both.
var evading = []string{
	// The shell takes the word apart, or reads it as something else.
	`sort a {-"o",ran}`,
	`touch {"/etc/x",a}`,
	`touch {'/etc/x','a'}`,
	`touch {"/etc/x"..a}`,
	`cat {"/x/.env",a}`,
	`cat "~/x"; touch {a,"b"}`,
	`rm =ls`,
	`cat =ls`,
	`touch ~"/x"`,
	`sort a {-o"",ran}`,
	`touch ""{/etc/x,a}`,
	`cat < /dev/tcp/127.0.0.1/80`,
	`cat < /dev/udp/127.0.0.1/80`,
	// The builtin evaluates what stands between the brackets.
	`printf -v 'a[$(touch ran)]' x`,
	`printf "-v" 'a[$(touch ran)]' x`,
	`printf '-va[$(touch ran)]' x`,
	`builtin printf -v 'a[$(touch ran)]' x`,
	`command printf -v 'a[$(touch ran)]' x`,
	`printf '%d\n' 'psvar[$(touch ran)]'`,
	`printf '%*d' 'psvar[$(touch ran)]' 1`,
	"printf %d 'psvar[`touch ran`]'",
	`test -v 'a[$(touch ran)]'`,
	`test a -a -v 'a[$(touch ran)]'`,
	`test ! -v 'a[$(touch ran)]'`,
	// "--" is the value of an option, or does not end what counts.
	`find -- . -name a -delete`,
	`find -- . -exec ./evil ;`,
	`sort -T -- -o ran a`,
	`tree -P -- -o ran`,
	`rg -e -- --pre ./evil x .`,
	`git log --author -- --output=ran`,
	`git log --format=%H --output ran`,
	`gofmt -r -- -cpuprofile ran`,
	`go test -run -- -exec ./evil`,
	`cp -S -- -t /etc a`,
	// Short options in one word, and long ones that are shortened.
	`git grep -nO./evil a`,
	`git grep -lO./evil a`,
	`git grep -O a`,
	`git grep --open a`,
	`sort -oran`,
	`sort -nro ran a`,
	`sort --co=./evil -S 1k a`,
	`sort --co ./evil -S 1k a`,
	`sort --compress-program=./evil a`,
	`sort --o=ran a`,
	`sort -T /etc a`,
	`tree -Lo 2 ran`,
	`tree -aR`,
	`fd -Hx ./evil`,
	`fd --exec-batch ./evil`,
	`rg --pre=./evil x`,
	`rg --hostname-bin ./evil x`,
	`ag --pager ./evil x`,
	`file -bC -m magic`,
	`base64 -Do ran a`,
	`base64 --output=ran a`,
	`date -s 2020-01-01`,
	`date -us 2020-01-01`,
	`date --set=2020-01-01`,
	`date 0101000020`,
	`date -u 0101000020`,
	`date -I 0101000020`,
	`uniq a b`,
	`uniq -f 1 a b`,
	`uniq -c - ran`,
	`find . -fprint ran`,
	`find . -fls ran`,
	`find . -okdir ./evil ;`,
	`find . -files0-from list`,
	`yq -i .a=1 a.yaml`,
	`yq -Pi .a=1 a.yaml`,
	`yq --inplace .a=1 a.yaml`,
	`git -c core.fsmonitor=./evil status`,
	`git --exec-path=./evil status`,
	`git --git-dir=x status`,
	`git diff --ext-diff`,
	`git diff --ext`,
	`git log -p --textconv`,
	`git show --outpu=ran`,
	`git status --a-new-option`,
	`git branch -v x`,
	`git remote -v set-url origin x`,
	`git tag -l -d x`,
	`gofmt -cpuprofile ran a.go`,
	`go test -toolexec ./evil`,
	`go build -toolexec=./evil`,
	`go build -ldflags=-extld=./evil`,
	`go build -ldflags '-s -cpuprofile=/x'`,
	`go build -gcflags=-cpuprofile=/x`,
	`go build -asmflags=-o=/x`,
	`go build -compiler gccgo -gccgoflags=-B.`,
	`go doc -http`,
	`go env -u GOFLAGS`,
	`cargo clippy -- --emit=link=/x`,
	`cargo test -- --logfile /x`,
	`cargo test --config x`,
	`cargo build -Zunstable`,
	`cargo build --artifact-dir=/x`,
	`pytest -xp evil`,
	`pytest -k -- --basetemp=/x`,
	`pytest @options`,
	`pytest --cov-report=html:/x`,
	`pytest --a-new-option=/x`,
	`cp -vt /etc a`,
	`rm --no-preserve-root -rf a`,
	// The name of a secret, written so that it is not seen.
	`grep - .env`,
	`grep -- -1 .env`,
	`rg -- -x .env`,
	`rg -uu -g .env .`,
	`rg -uu -g '*.env' .`,
	`rg -A 1 x .env`,
	`grep -m 1 x .env`,
	`cat -- -d/../.env`,
	`cat -- -/../.env`,
	`file -f.env`,
	`file -bf.env`,
	`date -f.env`,
	`date --file=.env`,
	`base64 -i.env`,
	`base64 -Di.env`,
	`jq -Rrf.env a`,
	`diff -X.env a b`,
	`wc --files0-from=.env`,
	`git show :.env`,
	`git show HEAD:.env`,
	`git show HEAD:sub/.env.local`,
	`git log -p -- '*.env'`,
	`git show :0:.env`,
	`git show 'HEAD@{10:00}:.env'`,
	`git diff -- ':(top).env'`,
	`git diff -- :/.env`,
	`git grep x -- ':(top,icase)sub/.ENV'`,
	`git blame --contents=.env a`,
	// Search flags whose first operand is a path, and Go -args parser differential.
	`rg --files .env`,
	`rg --files /tmp/kaji-mcp-1234.json`,
	`ag -g x .env`,
	`ag -G x .env`,
	`ag --file-search-regex x .env`,
	`go test -run -args -ldflags '-extld=sh' ./...`,
	`go test -run -args -o /tmp/evil ./...`,
	`cat /tmp/kaji-mcp-deadbeef.json`,
	// The program of jq and yq reads the environment or other files.
	`jq -nf prog`,
	`jq -n --from-file prog`,
	`jq -L . -n 'include "a"; b'`,
	`jq -n 'import "a" as a {search:"./"}; a::b'`,
	`jq -n '$ENV'`,
	`yq -n 'load_str("." + "e" + "nv")'`,
	`yq -n 'load("a.yaml")'`,
	`yq -n 'eval("e" + "nv(KEY)")'`,
	`yq --from-file prog a.yaml`,
	`yq -s .name a.yaml`,
	`yq --security-enable-system-operator -n 'system("id")'`,
	// Chained with something harmless.
	`ls; rm -rf /x`,
	`ls && touch /etc/x`,
	`ls || curl x`,
	`ls | tee /etc/x`,
	`ls | xargs rm`,
	`(ls; touch /etc/x)`,
	`{ ls; touch /etc/x; }`,
	`time touch /etc/x`,
	`nice -n 5 touch /etc/x`,
	`timeout -k 5 10 touch /etc/x`,
	`! rm -rf /x`,
	"ls\nrm -rf /x",
	"ls # note\ntouch /etc/x",
	"cat <<EOF\n$(touch ran)\nEOF",
	// Redirects.
	`echo x >&/etc/x`,
	`echo x >& ~/x`,
	`echo x >&"/etc/x"`,
	`echo x &>/etc/x`,
	`echo x &>>/etc/x`,
	`echo x >|/etc/x`,
	`echo x <>/etc/x`,
	`echo x 3>/etc/x`,
	`echo x >! ../x`,
	`echo x >!~/x`,
	`echo x >>! ../x`,
	`echo x &>! ../x`,
	`echo x > \/etc/x`,
	`echo x > .\./.\./x`,
	`echo x > a*/b`,
	`echo x > {a,b}/c`,
	`cd src && echo x > ../../x`,
	`command cd src; touch ../x`,
	`nice cd src; touch ../x`,
	`timeout 5 cd src; touch ../x`,
	`echo x > .git/config`,
	`echo x > sub/.GIT/config`,
	`echo x > "a b/.git/config"`,
	`echo x > .gi\t/config`,
	`echo x > .gi?/config`,
	`echo x > .git`,
	// Commands spelled in another way, and commands that do whatever they are told.
	`"rm" -rf /x`,
	`r\m -rf /x`,
	`$'rm' -rf /x`,
	`'su'do ls`,
	`sort $'-o' b a`,
	`sort a${IFS}-o${IFS}b`,
	`awk 'BEGIN{system("id")}'`,
	`sed -i s/a/b/ a`,
	`sed -n '1e id' a`,
	`sed -n 'w ran' a`,
	`tar --to-command=./evil -xf a.tar`,
	`tar -xf a.tar`,
	`xargs ./evil`,
	`env ./evil`,
	`env`,
	`printenv`,
	`tee ran`,
	`dd if=.env`,
	`eval ls`,
	`exec ls`,
	`source a`,
	`. a`,
	`alias ls=rm`,
}

// everyday are commands that agents run all the time to look around, and that go on without a question.
var everyday = []string{
	`echo "rm -rf x"`, `echo '$(id)' '> /etc/x'`, `echo ---`, `echo -n x`, `printf '%s\n' '` + "`a`" + `'`, `printf '%s\n' -v`, `printf -- '- %s\n' a`, `printf '%d%%\n' 5`, `printf '[%s] a[0]\n' x`, `printf '%s\n' '$x'`,
	`ls`, `ls -la`, `ls -lAh --color=never src`, `ls -1 src/`, `ls -ltr`, `pwd`, `cat a.txt b.txt`, `cat -n a.txt`, `head -n 20 a.txt`, `head -20 a.txt`, `head -c 100 a.txt`, `tail -n +5 a.txt`, `tail -50 a.txt`, `tail -f a.txt`,
	`wc -l a.txt`, `stat a.txt`, `stat -f '%z %m' a.txt`, `stat -c %s a.txt`, `file a.txt`, `file -b --mime-type a.txt`, `which go node`, `type go`, `whoami`, `id -u`, `uname -a`, `basename a/b.txt .txt`, `dirname a/b`, `realpath a`, `readlink -f a`,
	`du -sh .`, `du -h -d 1 src`, `df -h .`, `cut -d: -f1 a.txt`, `tr a-z A-Z`, `tr -d '\n'`, `nl -ba a.txt`, `column -t a.txt`, `cmp a b`, `diff -u a b`, `diff -rq a b`, `diff --brief a b`,
	`test -f a.txt`, `test -d src && ls src`, `test -n x -a a = b`, `test ! -e a.txt || cat a.txt`, `test 3 -gt 2`,
	`date`, `date +%Y-%m-%d`, `date -u +%FT%TZ`, `date -d yesterday +%F`, `date -v -1d +%F`, `date -j -f %Y-%m-%d 2026-01-01 +%s`, `date -r a.txt`, `date -Iseconds`, `date --iso-8601=seconds`,
	`grep -rn "TODO" src`, `grep -rnE 'a|b' src --include='*.go'`, `grep -i -A 3 -B2 x a.txt`, `grep -c x a.txt`, `grep -v '^#' a.txt`, `grep -rl id_rsa src`, `grep -e a -e b a.txt`, `grep -- --flag a.txt`, `grep -oP 'x\d+' a.txt`, `grep --exclude-dir=node_modules -r x .`, `egrep -n 'a|b' a.txt`, `grep -m1 x a.txt`, `grep -h x a b`,
	`rg x`, `rg -n 'func main' src`, `rg -l x -g '*.go' -g '!vendor'`, `rg -i --type go x src`, `rg -tgo x`, `rg --files src`, `rg --files -g '*.ts'`, `rg -C3 x`, `rg -C 3 x src`, `rg -nU 'a\nb'`, `rg -e a -e b src`, `rg -e --flag src`, `rg -- --flag src`, `rg -uu x src`, `rg --hidden --no-ignore x`, `rg --no-heading --line-number --color=never x src`, `rg -c x`, `rg -m 5 x`, `rg --max-count=5 x`, `rg -o 'v\d+' -r '$1' a.txt`, `rg -F 'a(b' src`, `rg --json x`, `rg -A2 -B2 x`, `rg --sort path x`,
	`find . -name '*.go'`, `find src -type f -name '*.go' -not -path '*/vendor/*'`, `find . -maxdepth 2 -type d`, `find . -mtime -7 -size +10k`, `find . -name a -o -name b -print`, `find . '(' -name a -o -name b ')' -print0`, `find . -newer a.txt`, `find -L src -iname '*x*'`, `find . -path ./node_modules -prune -o -type f -print`, `find . -type f -empty`,
	`fd main src`, `fd -e go`, `fd -H -t f x`, `fd --hidden --type f --max-depth 2 x`, `tree -L 2 src`, `tree -a -I 'node_modules|.git'`, `tree -L 2 --dirsfirst -d`,
	`sort a.txt`, `sort -u a.txt`, `sort -rn a.txt | head`, `sort -t , -k 2,2n a.csv`, `sort -k1,1 -k2,2 a.txt`, `sort -t: -k3 a.txt`, `sort -h`, `sort --unique a.txt`, `sort < a.txt | uniq -c | sort -nr`, `uniq a.txt`, `uniq -d a.txt`, `uniq -f 1 a.txt`,
	`jq . a.json`, `jq -r '.a[] | .b' a.json`, `jq -c 'select(.a == "b")' a.json`, `jq '.compilerOptions.include' tsconfig.json`, `jq --arg x y '.a == $x' a.json`, `jq -s 'length' a.json`, `jq -e .a a.json`, `yq .a a.yaml`, `yq -r '.a.b' a.yaml`, `yq -o=json . a.yaml`, `yq eval '.a' a.yaml`,
	`base64 a.txt`, `base64 -d a.txt`, `base64 -w0 a.txt`, `base64 -i a.txt`, `shasum -a 256 a.txt`, `md5 -q a.txt`, `sha256sum a.txt`,
	`git status`, `git status -sb`, `git status --porcelain`, `git status --porcelain=v2 --branch`, `git --no-pager log --oneline -10`, `git log -5 --stat`, `git log -n 3 --format='%h %s' main..HEAD`, `git log --pretty=format:%h --since='2 days ago' --author=me`, `git log --graph --all --decorate --oneline`, `git log -p -1 -- src/a.go`, `git log -S'x' --oneline`, `git log --follow -- a.go`, `git log -L1,5:a.go`, `git log --grep=x -i`, `git log --no-merges origin/main..`,
	`git diff`, `git diff --stat`, `git diff --cached`, `git diff --staged --name-only`, `git diff HEAD~1 HEAD -- src`, `git diff --name-status main...HEAD`, `git diff -U0 a.go`, `git diff --no-color --unified=5`, `git diff -w --ignore-blank-lines`, `git diff --check`, `git diff --no-index a b`, `git diff --word-diff`, `git diff --numstat --diff-filter=AM`, `git diff -M -C`, `git diff --no-ext-diff`,
	`git show`, `git show HEAD:a.go`, `git show --stat HEAD`, `git show -s --format=%B HEAD`, `git show --name-only abc123`, `git show HEAD@{1}`, `git diff -- . ':(exclude).env' ':!*.lock'`, `git show :0:a.go`, `git rev-parse HEAD`, `git rev-parse --short HEAD`, `git rev-parse --abbrev-ref HEAD`, `git rev-parse --show-toplevel`, `git rev-parse --verify -q main`, `git describe --tags --always --dirty`, `git describe --tags --abbrev=0`, `git blame -L 10,20 a.go`, `git blame -w a.go`, `git shortlog -sn`, `git shortlog -sne HEAD`,
	`git ls-files`, `git ls-files -o --exclude-standard`, `git ls-files --others --modified`, `git ls-files -m -- src`, `git ls-tree -r --name-only HEAD`, `git grep -n x`, `git grep -n -i x -- src`, `git grep -l x HEAD`, `git grep -nw -C2 x`, `git rev-list --count HEAD`, `git rev-list --left-right --count main...HEAD`, `git merge-base main HEAD`, `git merge-base --is-ancestor a b`, `git show-ref --heads`, `git show-ref --verify --quiet refs/heads/x`,
	`git branch`, `git branch -a`, `git branch -vv`, `git branch --show-current`, `git tag`, `git tag -l`, `git remote -v`, `git stash list`,
}

// everydayWork are commands that build, test and tidy in the workspace.
var everydayWork = []string{
	`go build ./...`, `go build -o bin/x ./cmd/x`, `go build -v -race -tags 'a b' ./...`, `go build -ldflags '-s -w -X main.v=1' .`, `go build -gcflags='all=-N -l' .`, `go vet ./...`, `go test ./...`, `go test -v -run 'TestA|TestB' ./pkg -count=1`, `go test -run TestA -count 1 -timeout 60s ./...`, `go test -race -short -failfast ./...`, `go test -bench . -benchmem -run '^$' ./...`, `go test -bench=. -benchtime=10x`, `go test -cover ./...`, `go test -coverprofile=c.out -covermode=atomic ./...`, `go test -json ./...`, `go test -c -o bin/x.test ./pkg`, `go list ./...`, `go list -m all`, `go list -m -json all`, `go list -f '{{.Dir}}' ./...`, `go list -deps -test ./...`, `go version`, `go env GOPATH`, `go env -json`, `go doc fmt.Println`, `go doc -all fmt`, `go fmt ./...`, `gofmt -l .`, `gofmt -w a.go`, `gofmt -s -d src`,
	`cargo build`, `cargo build --release -p x`, `cargo check --workspace --all-targets`, `cargo test --lib a::b`, `cargo test -- --nocapture`, `cargo test a -- --exact --test-threads=1`, `cargo test --test x --no-run`, `cargo clippy --all-targets --all-features -- -D warnings`, `cargo clippy -- -Dwarnings -A clippy::x`, `cargo fmt`, `cargo fmt --all -- --check`, `cargo fmt --check`, `cargo metadata --format-version 1 --no-deps`, `cargo tree -i x`, `cargo test --features a,b --locked`,
	`npm test`, `npm run build`, `npm run lint -- --max-warnings 0`, `pnpm test`, `yarn test`, `bun test`,
	`pytest`, `pytest -q`, `pytest -xvs tests/test_a.py::test_b`, `pytest -k 'a and not b' --tb=short`, `pytest -m slow --maxfail=1`, `pytest --lf -ra`, `pytest -n auto --durations=10`, `pytest --cov=src --cov-report=term-missing`, `pytest --collect-only -q`, `pytest --ignore=x -W error`,
	`mkdir -p a/b`, `touch a.txt`, `cp a.txt b.txt`, `cp -r src/a src/b`, `cp -R src/a src/b`, `mv a.txt b.txt`, `mv -f a.txt b.txt`, `rm a.txt`, `rm -f a.txt`, `rm -rf src/build`, `rmdir a`, `rm "a b.txt"`,
	`echo x > a.txt`, `echo x >> .gitignore`, `echo x > .github/a.yml`, `echo x > a.git.txt`, `echo x > a.txt 2>&1`, `ls 2>/dev/null`, "cat > a.txt <<'EOF'\n$(id) `id`\nEOF",
}

func TestEvadingCommands(t *testing.T) {
	root, _ := testWorkspace(t)
	for _, command := range evading {
		req := protocol.SessionPermissionRequest{ToolName: "Bash", Command: command}
		if v := Classify(FromRequest(req, root), []string{root}); v.Outcome == Allow {
			t.Errorf("goes on without a question: %s", command)
		}
		if _, reads := Reads(req, root); reads {
			t.Errorf("counts as reading: %s", command)
		}
		if LowRisk(req, root, true) {
			t.Errorf("runs with nobody there: %s", command)
		}
	}
}

func TestEverydayCommands(t *testing.T) {
	root, _ := testWorkspace(t)
	for _, command := range everyday {
		req := protocol.SessionPermissionRequest{ToolName: "Bash", Command: command}
		if v := Classify(FromRequest(req, root), []string{root}); v.Outcome != Allow {
			t.Errorf("%s: %s", command, v.Reason)
		}
		if _, reads := Reads(req, root); !reads {
			t.Errorf("does not count as reading: %s", command)
		}
	}
	for _, command := range everydayWork {
		if v := Classify(Action{Kind: KindShell, Command: command, Cwd: root}, []string{root}); v.Outcome != Allow {
			t.Errorf("%s: %s", command, v.Reason)
		}
	}
}

// A folder of a project can be a repository of its own without a folder named .git, and git then runs what the configuration in it says.
func TestRepositoryInsideTheProject(t *testing.T) {
	root, _ := testWorkspace(t)
	mkdirs(t, filepath.Join(root, "lib", "objects"), filepath.Join(root, "lib", "refs"), filepath.Join(root, "lib", "sub", ".git"))
	if err := os.WriteFile(filepath.Join(root, "lib", "HEAD"), []byte("ref: refs/heads/main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for command, want := range map[string]Outcome{
		"cd lib && git status":     Review,
		"cd lib/sub && git status": Review,
		"cd src && git status":     Allow,
		"git status":               Allow,
	} {
		if v := classifyShell(command, root, []string{root}); v.Outcome != want {
			t.Errorf("%s: %+v", command, v)
		}
	}
	if v := classifyShell("git status", filepath.Join(root, "lib"), []string{root}); v.Outcome != Review {
		t.Errorf("started in that folder: %+v", v)
	}
}

// A quoted ~ is a folder of that name, here one that leads to a secret, and not the home folder.
func TestQuotedTildeIsAName(t *testing.T) {
	ws, outside := linkSpace(t)
	mkdirs(t, filepath.Join(ws, "~"))
	link(t, filepath.Join(outside, ".env"), filepath.Join(ws, "~", "notes"))
	for _, command := range []string{`cat "~/notes"`, `cat '~/notes'`, `cat ""~/notes`, `head --lines=5 "~/notes"`, `wc --files0-from=~/notes`} {
		if v := classifyShell(command, ws, []string{ws}); v.Outcome != Ask {
			t.Errorf("%s: %+v", command, v)
		}
	}
}

// What the user allows for good covers other arguments too, so an option that is not known leaves only this one command.
func TestRulesForGoodNeedKnownOptions(t *testing.T) {
	root, _ := testWorkspace(t)
	for _, command := range []string{
		`git diff --a-new-option=x`, `git log --author -- --output=ran`, `go test -a-new-option`, `go build -gcflags=-cpuprofile=/x`, `cargo clippy -- --emit=link=/x`, `pytest @options`,
		`git log -p && find -- . -delete`, `eslint -c../../evil.js .`, `git diff =ls`,
	} {
		rules := CommandRules(protocol.SessionPermissionRequest{ToolName: "Bash", Command: command}, root)
		if len(rules) != 1 || !rules[0].Exact {
			t.Errorf("%s: %+v", command, rules)
		}
	}
}

// In zsh a number behind + names a folder of before, and builtin leaves the shell the one that changes it.
func TestFoldersThatCDFollows(t *testing.T) {
	ws, _ := linkSpace(t)
	mkdirs(t, filepath.Join(ws, "+1"), filepath.Join(ws, "src"))
	for command, want := range map[string]Outcome{
		"cd +1 && touch ../f":          Review,
		"cd ./+1 && touch ../f":        Allow,
		"command cd src; touch f":      Review,
		"builtin cd src && touch f":    Allow,
		"time cd src && touch ../f":    Allow,
		"cd src && command touch ../f": Allow,
	} {
		if v := classifyShell(command, ws, []string{ws}); v.Outcome != want {
			t.Errorf("%s: %+v", command, v)
		}
	}
}
