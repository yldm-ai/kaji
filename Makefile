.PHONY: dev dev-web dev-phone release-desktop build-phone build-phone-store phone-ui phone-pending test test-app catalog check build cli changelog verify-notes test-status-page archive-note notes-board note-anchors site-dev site-build site-check site-test site-deploy pages-check pages-test vulnerabilities advisories

# A shell may still point Go at a temporary directory on an unmounted volume.
ifeq ($(origin GOTMPDIR),environment)
ifneq ($(strip $(GOTMPDIR)),)
ifeq ($(shell test -d "$$GOTMPDIR" && test -w "$$GOTMPDIR" && echo ok),)
$(warning GOTMPDIR is unavailable, using Go's default temporary directory)
unexport GOTMPDIR
endif
endif
endif

# The NSGo target of this machine, such as macos_arm64 or linux_x64; override with TARGET=web or a comma-separated list.
TARGET ?= $(subst darwin,macos,$(shell go env GOOS))_$(subst amd64,x64,$(shell go env GOARCH))

# Local builds carry a version after the newest release, the same in the app and its CLI: the app replaces a running daemon of another version.
DEV_VERSION := $(shell .github/scripts/dev-version.sh)
# Every directory below apps with an nsgo.yaml is a client.
CLIENTS := $(patsubst %/nsgo.yaml,%,$(wildcard apps/*/nsgo.yaml))
# The client that dev, dev-web and build are about, such as CLIENT=apps/muse.
CLIENT := apps/ade
SERVER := github.com/yldm-ai/kaji/packages/daemon/server

dev: cli
	KAJI_CLI_PATH="$${KAJI_CLI_PATH:-$(CURDIR)/bin/kaji}" go tool nsgo dev -version "$(DEV_VERSION)" $(CLIENT)

dev-web:
	go tool nsgo dev -target web $(CLIENT)

# The phone's app on an iOS simulator or device, which needs Xcode.
dev-phone:
	go tool nsgo dev -target ios apps/companion

# The functions for the texts in apps/internal/locales, which are not in Git. Plain go commands on the clients need them; nsgo dev, build and test write them by themselves. NSGo is told a client, since only a catalog of an app names the languages of the app.
catalog:
	go tool nsgo i18n $(CLIENT)

test: catalog
	go test ./packages/protocol/...
	go test ./packages/sshtunnel/...
	go test ./packages/relay/...
	go test ./packages/client/...
	go test ./packages/daemon/...
	go test ./apps/cli/...
	go test ./apps/tools/advisories/...
	go test -timeout 30m $(CLIENTS:%=./%/...) ./apps ./apps/internal/... ./apps/internal/locales/...

test-app:
	for client in $(CLIENTS); do go tool nsgo test -timeout 30m $$client || exit 1; done

check: catalog
	@files=$$(git ls-files -z '*.go' | xargs -0 gofmt -l) || exit 1; if [ -n "$$files" ]; then echo "Run gofmt -w on:"; echo "$$files"; exit 1; fi
	for client in $(CLIENTS); do go tool nsgo check $$client || exit 1; done
	go vet ./apps/internal/...

# "-sign -" signs a Mac build ad hoc: without it NSGo leaves the app unsigned and only writes its entitlements beside it.
build:
	go tool nsgo build -target $(TARGET) -sign - -version "$(DEV_VERSION)" -ldflags "-X $(SERVER).Version=$(DEV_VERSION) -X $(SERVER).Commit=$$(git rev-parse HEAD)" $(CLIENT)

# The desktop app for a release of the daemon that is out, such as TAG=v0.2.4.112: built, tested, signed, notarized and published from this Mac. The script says what it needs.
release-desktop:
	.github/scripts/release-desktop.sh "$(TAG)"

build-phone:
	go tool nsgo build -target ios -version "$(DEV_VERSION)" -ldflags "-X $(SERVER).Version=$(DEV_VERSION)" apps/companion

# The phone's interface for the daemon of this computer to hand out: phones that take it from there show this checkout, without a new version of the app. PHONE_UI_HOME is another Kaji home than the usual one.
phone-ui: cli
	rm -rf .dev/phone-ui
	go tool nsgo build -target web -output "$(CURDIR)/.dev/phone-ui" -version "$(DEV_VERSION)" -ldflags "-X $(SERVER).Version=$(DEV_VERSION)" apps/companion
	bin/kaji daemon phone-ui publish $(if $(PHONE_UI_HOME),--home "$(PHONE_UI_HOME)") .dev/phone-ui/*-web

# The package for the App Store and TestFlight, for `nsgo publish ios`. It has a version of its own, so it is told which release of the desktop it goes with. It is built only from a commit whose client tests passed on GitHub and whose app was accepted in the iOS simulator.
build-phone-store: PHONE = $(shell .github/scripts/phone-version.sh)
build-phone-store:
	.github/scripts/phone-accepted.sh HEAD
	.github/scripts/clients-passed.sh HEAD others shared
	$(if $(PHONE),,$(error .github/scripts/phone-version.sh gave no version))
	go tool nsgo build -channel store -target ios -version "$(word 1,$(PHONE))" -build-number "$(word 2,$(PHONE))" -ldflags "-X github.com/yldm-ai/kaji/apps/internal/system/localdaemon.backendVersion=$(word 3,$(PHONE)) -X $(SERVER).Version=$(word 3,$(PHONE))" apps/companion

# What has to be tried in the iOS simulator before the next build for TestFlight.
phone-pending:
	@.github/scripts/phone-accepted.sh --pending HEAD

cli:
	go build -ldflags "-X $(SERVER).Version=$(DEV_VERSION)" -o bin/kaji ./apps/cli

# Moves the news in changelog.d into the newest section of CHANGELOG.md.
changelog:
	go run ./apps/internal/changelog/collect apps/internal/changelog

# The decision notes in .agents/notes. The scripts need Node 22.18 or later, which runs TypeScript as it is.
NOTES_RUNNER ?= node
NOTES_SCRIPTS := .agents/skills/write-notes-like-deepseek/scripts

# The seals of archived notes are compared with those at the commit where this branch left main, since a seal rewritten in a commit always equals the one at HEAD.
verify-notes:
	$(NOTES_RUNNER) $(NOTES_SCRIPTS)/verify-agent-note-tree.ts
	$(NOTES_RUNNER) $(NOTES_SCRIPTS)/verify-agent-note-format.ts
	AGENT_NOTE_ARCHIVE_BASE_REF="$$(git merge-base origin/main HEAD 2>/dev/null || echo HEAD)" $(NOTES_RUNNER) $(NOTES_SCRIPTS)/verify-archived-agent-notes.ts

# The page a daemon serves at /status.
test-status-page:
	$(NOTES_RUNNER) --test packages/daemon/server/fleetui/test/*.test.js

archive-note:
	$(NOTES_RUNNER) $(NOTES_SCRIPTS)/archive-agent-note.ts "$(NOTE)" $(if $(SUPERSEDED_BY),--superseded-by "$(SUPERSEDED_BY)")

notes-board:
	@mkdir -p .dev
	$(NOTES_RUNNER) $(NOTES_SCRIPTS)/build-board.ts --bundle .agents/notes .dev/notes.html "Kaji decisions"

note-anchors:
	$(NOTES_RUNNER) $(NOTES_SCRIPTS)/check-note-anchors.ts

site-dev:
	pnpm --dir apps/site dev

site-build:
	pnpm --dir apps/site build

site-check:
	pnpm --dir apps/site check

site-test:
	pnpm --dir apps/site test

site-deploy:
	pnpm --dir apps/site build
	wrangler deploy --config apps/site/wrangler.jsonc

pages-check:
	pnpm --dir apps/pages run check

pages-test:
	pnpm --dir apps/pages test

# Known vulnerabilities in every go.mod and pnpm-lock.yaml, from the OSV database. It only reads these files, so it needs no private modules. What it leaves out is in .github/osv-scanner.toml.
OSV_SCANNER := github.com/google/osv-scanner/v2/cmd/osv-scanner@v2.8.1
vulnerabilities:
	go run $(OSV_SCANNER) scan source --recursive --no-call-analysis=all --config .github/osv-scanner.toml .

# The advisories that the repositories of the same packages publish on GitHub and the OSV database does not have. It sends about 470 requests to GitHub, which allows 60 an hour without a token: GITHUB_TOKEN=$(gh auth token) make advisories
advisories:
	GOBIN="$(CURDIR)/bin" go install $(OSV_SCANNER)
	GOWORK=off go run -C apps/tools/advisories . "$(CURDIR)" "$(CURDIR)/bin/osv-scanner"
