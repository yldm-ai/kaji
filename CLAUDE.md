# Kaji

## Monorepo Layout

Kaji is a Go workspace (`go.work`) monorepo with independent modules under `apps/` and `packages/`:

- `apps`: One Go module for all clients. `apps/*/nsgo.yaml` finds them, and there is no list of them to keep. Each client is a directory with an `nsgo.yaml` and a `main` package, and keeps what only it has in an `internal/` of its own, which Go closes to the others:
  - `apps/ade`: The desktop app for macOS, Linux and the browser (the ADE). It opens the console, `apps/internal/ui/desktop`.
  - `apps/studio`: Kaji Studio, the 3D world with the same console inside, with its own bundle ID, `studio-v` tags and update feed. Only it has the shell of the world and the 3D scenes.
  - The Desktop View menu contains parallel comparisons and change review.
  - `apps/muse` opens the main conversation and side chats. Team, inbox, board and canvas share its window.
  - `apps/ops` opens computers and deployments. Operators run automations and dispatch quick tasks there.
  - `apps/companion`: The app for iPhone and iPad for following and answering sessions away from the computer. It says which tabs and pages it shows and takes them from `apps/internal/ui/phone`. Terminals, scripts and file editing stay out of it.
- `apps/internal`: What the clients share: `state`, the screens and controls in `ui`, `uitest` with the scenarios of the tests, `content` for what works on chats, documents, pictures and web pages without a user interface, and `system` for the computer the app runs on and its daemon. A new package goes into one of these (`apps/clients_test.go`). Two layouts stand on them: `ui/desktop` for computers, and `ui/phone` for phones and tablets with its controls, pages and `shell`. It knows no client. `workspace`, `sidebar` and `screens` exist twice: `ui/<name>` holds what several layouts use, and `ui/desktop/<name>` what only the console on computers shows; the first never imports the second. The texts, icons and sounds of the clients are here too, in `locales`, `assets` and `resources`: what lies directly below `apps` is a program or `tools`.
- `apps/tools/kaji-stage`: A module of its own without private dependencies: the program that renders the preview of a 3D model.
- `apps/tools/advisories`: A module of its own, only for this repository: `make advisories` compares the dependencies with the security advisories of their repositories.
- `apps/cli`: Standalone `kaji` CLI and daemon runner (also bundled into desktop builds as `kaji-cli` via `apps/ade/nsgo.yaml`).
- `apps/site`: Official Kaji website built with TanStack Start/Router/Query, Tailwind CSS v4, and Vite+ (`vp`).
- `apps/pages`: The Cloudflare Worker for visuals that people share as a public page (`make pages-check`, `make pages-test`).
- `packages/protocol`: Wire protocol types, codecs, and shared `diffrank` subpackage.
- `packages/sshtunnel`: SSH tunnel transport and remote host bootstrap.
- `packages/relay`: Embedded Tailscale node, AnyTLS client, end-to-end encryption and pairing offers.
- `packages/client`: Go client SDK and WebSocket driver.
- `packages/daemon`: Pure-Go self-hosted daemon. `server` puts the subsystems together, `store` and `config` are what they build on, and the rest is grouped by what it is about. A group is only a directory: a new subsystem goes into one, never beside them (`packages/daemon/layout_test.go`).
  - `agents`: sessions, providers and what agents are given: prompts, skills, profiles, MCP, tool hooks, usage.
  - `automation`: schedules, workflows, boards, bots, and the chat services and webhooks they use.
  - `repo`: Git, GitHub and other hosts, worktrees, review.
  - `workspace`: files, terminals, scripts, ports and deploys of a project.
  - `fleet`: other hosts, cloud machines, placement and tunnels.
  - `screen`: the remote desktop, its video, phones and emulators.
  - `media`: canvas, pictures, 3D models, speech, shared pages.
  - `system`: the daemon's process, service, secrets, power, resources and clean-up of its computer.
  - `release`: building, publishing, rolling out and serving Kaji itself.
- `deploy`: How the daemon is installed as a service: `docker` for the image, `anytls` for the kit that lets a computer join through an AnyTLS server of its own.
- `plugins`: The plugins that `packages/daemon/plugins/directory.yaml` offers. Installed daemons fetch both by their path on `main`, so neither moves.

Imports go one way: `protocol` and `sshtunnel` import nothing else of Kaji, `relay` only `protocol`, `client` only these three, and `daemon` may import all four. The client is linked into phones and browsers, so only its tests may import the daemon. Inside the daemon, `server` puts the subsystems together and they do not import it (`rollout`, which starts one to check a build, does). What several subsystems need goes into `packages/daemon/internal/`.

## Adding a Client

- Name a client after what it is for (`ade`, `companion`), never after a platform or the brand: there will be several for phones, and all are Kaji.
- Make `apps/<name>` with `main.go`, `nsgo.yaml` (`i18n.dir: ../internal/locales`, `resources: [../internal/resources]`, icons from `../internal/assets`), and its shell in `apps/<name>/internal`. It needs no `go.mod`. The build, `make check`, the backend's rollout and `apps/clients_test.go` find it by themselves.
- Add a view to its product. Desktop chooses development tools in `apps/internal/ui/desktop/tools.go`. Muse and Ops choose views in their own `internal/shell`. The view packages live under `apps/internal/ui/desktop/tools`. Run each scenario from the owning app using its client with `focused.Start`.
- Code that a second client needs moves from `apps/<name>/internal` to `apps/internal`. Shared code never asks which client it runs in: the client passes what differs, as an option or a value that its root provides. For a client on computers that is a `desktop.Client`: `desktop.ADE` is one, Muse and Ops choose their views with `desktop.Views`, and `apps/studio/internal/shell` has one with a layout of its own. For a client on phones it is a `shell.Client` of `apps/internal/ui/phone/shell`, as `apps/companion/main.go` has one: its tabs, its theme, and the pages that it adds or replaces.
- A client's tests give `fixture` its root in their `TestMain`, and run the shared scenarios that this client shows.

## Design

- Clients on computers follow `apps/internal/ui/theme`. Phones and tablets follow `apps/internal/ui/phone/DESIGN.md`, and the website `apps/site/DESIGN.md`. There is no `DESIGN.md` for the whole repository.

## Dependencies

- Use a mature third-party library wherever one exists instead of writing your own: parsers (shell, cron, dates, semver, diff, gitignore, markdown), protocols and clients, process and system stats, search, caches and similar infrastructure. Do not hand-write an implementation to avoid adding a dependency.
- Prefer a dependency that is already in the workspace module's `go.mod`, then a maintained, permissively licensed, pure Go module. Use NSGo's own API when the framework already provides the capability.
- Brand logos for AI providers and agents come from `github.com/yldm-ai/ai-logo/nsgo`.
- List every new module in the pull request with its version and what it is used for.

## Tests

- No push and no pull request starts a workflow on GitHub, and it stays so: give no workflow a `push`, `pull_request`, `pull_request_target` or `issue_comment` trigger. Run the tests of your change on your computer and write what you ran into the pull request.
- Name a test file after what it tests (`pull_requests.go` has `pull_requests_test.go`), and its benchmarks `perf_bench_test.go`, never after the round of work that adds them (`perf_pass21_test.go`). `packages/daemon/release/devrelease` refuses such a name.

## Review Limit

- While more than 20 tasks are In Review on the task board, start no new features: check, accept or repair those. Kaji holds new branches by itself (`acceptance.reviewLimit` in `kaji.yaml`). Use `--fixes <task-id>` or `fixesTask` to repair a task In Review or rejected.

## Phone UI

- Every change that the phone shows is run in the iOS simulator, tapped through and photographed before a build goes to TestFlight. Headless tests and a merge are no acceptance, and TestFlight is not where a change is tried first.
- `make build-phone-store` refuses a commit without an acceptance in `apps/companion/acceptance`. The one exception is the build of the night, `kaji rollout phone now --nightly`, which tries the app by itself and goes only to the group "Internal". Do not go around it with `nsgo build` or `nsgo publish`, and never write PASS for something that did not run in a simulator. How to try and record it is in `docs/development.md` under "The phone app".

## Decision Notes

- Before you change a design, search `.agents/notes` for the module or mechanism (`rg --hidden <keyword> .agents/notes`), so that a rejected path is not taken again.
- A non-trivial change (behavior, architecture, a contract between modules, tooling, test strategy, or a wire, disk or configuration format) carries a note in the same pull request, written as `.agents/skills/write-notes-like-deepseek/SKILL.md` describes. When a note already owns the decision, update that note instead.
- Formatting, renames, dependency patches and fixes that the diff explains by itself need none.
- Run `make verify-notes` after you write or change a note.

## Release Notes

- A pull request with a change that users can see adds one plain sentence about it in a file of its own, `apps/internal/changelog/changelog.d/<what-it-does>.md`: the heading of `CHANGELOG.md` it belongs to (`### Chat`), and the sentence as a list item under it. The app shows it in the newest section of "What's new". Do not add it to `CHANGELOG.md` itself, where pull requests conflict.
- Only highlights are written into `CHANGELOG.md`: the few lines above the first heading of the newest section, at most 8, where a new one takes the place of another.
- Releases raise their version by themselves: a breaking change ("!" after the type in the title) or a feature after a week raises MINOR, and a feature after a day raises PATCH (`.github/scripts/next-version.sh`). They need no section of their own.
- The app opens "What's new" once by itself when the changelog has a new section, so start one only for news that everybody should see, and run `make changelog` first, which moves the files of `changelog.d` into the section they belong to. Its version is one that is not released yet.
