# Agent Note: Clients stand side by side over shared code

Status: implemented

## Problem

Kaji Studio and the phone's app are projects of their own ([the phone is a project of its own](2026-12-26-the-phone-is-a-project-of-its-own.md)), but they lay inside `apps/kaji`, the desktop app, because Go lets nobody outside that directory import its `internal`. Everything the clients share was the desktop app's private code, and what belongs to one client only, such as the 3D world, stood among it. Dozens of clients for different uses are to come. Each would have had to go into the desktop app's directory too, and only a test with a list of names kept them out of each other's packages.

## Decision

- **A client is a directory below `apps`** with a `main` package, an `nsgo.yaml` and an `internal` of its own: `apps/ade`, `apps/studio`, `apps/companion`, `apps/coordinator`, `apps/flow`, `apps/canvas`, `apps/chat`, `apps/pilot`, `apps/arena`, `apps/inbox`, `apps/ops`, `apps/automation` and `apps/review`. Go closes that `internal` to the other clients and to the shared code, also in tests.
- **Shared code is `apps/internal`**, and so are the texts, icons and sounds of the clients (`locales`, `assets`, `resources`), so that everything else below `apps` is a program or `tools`. It knows no client. What two clients use lies here, such as the desktop's console, which Kaji and Studio open, and the office, which Studio and the phone show.
- **Below `apps/internal` a package lies in a group**: `state`, `ui`, `uitest`, `content` for what works on chats, documents, pictures and web pages without a user interface, and `system` for the computer the app runs on and its daemon. `localbuild` stays beside them, because installed apps recognize a checkout of Kaji by `apps/internal/localbuild/desktop.go`. `TestSharedCodeIsGrouped` refuses others.
- **All clients are one Go module, `apps/go.mod`.** The CLI and `apps/tools/kaji-stage` stay modules of their own, because a server builds them without the clients' private modules.
- **The backend has no list of clients.** Whatever lies below `apps` and is neither the CLI nor a tool is one (`devrelease.IsClient`). `make check`, `make test` and `apps/clients_test.go` find them by their `nsgo.yaml`.
- **Shared scenarios get the root from the client that runs them** (`fixture.Phone`, `fixture.Studio`, set in a client's `TestMain`). Each is run by one client: the desktop runs those that need only the console, the phone's app also those that show the console beside the phone, and Studio also those that show both shells of the desktop.
- **A client is named after what it is for**, not after a platform or the brand, since several clients will be for phones and all are Kaji: `ade` for writing code with agents at a computer, `studio` for the company and its world, `companion` for following and answering sessions away from the computer. The names, IDs, tags and update feeds of the installed apps have nothing to do with it and stay. What reads the desktop app's version from a commit also knows its place from before, `apps/kaji` (`devrelease.VersionFiles` and `.github/scripts`).
- **A client states what it is, and shared code does not ask.** A client for computers is a value of `desktop.Client`: its name, title, window limits, theme, layout, and what its first run and its releases do. Kaji Desktop is `desktop.ADE`, and Studio's lies in `apps/studio/internal/shell`. The window, the menus, the tray and the notifications are one `desktop.Root` for all.
- **Coordinator gives the main chat and its side chats one column.** The client owns the list and the choice of main chat. The daemon already keeps the parent, routes messages, and enforces each side chat’s permissions. Selecting a task opens that same conversation. Bringing an answer back puts it in the parent’s draft for review.
- **Flow follows a project from the board into a task.** The daemon owns the four card statuses, the worktrees and the sessions. Flow shows a request for input or a failure in a fifth column, so another client still sees the original status. Accepting work completes a card. Only the separate Git controls can merge a branch.
- **A proposed task carries only a title and a prompt.** The metadata model splits a goal without tools. The user picks the tasks to create. Existing board settings decide whether those cards start automatically. A daemon without `BoardPlanning` still accepts hand-written tasks.
- **Phones have the same split as computers.** `apps/internal/ui/phone` holds the controls, the navigation, the pages and the shell, and a client is a value of `shell.Client` in it: its tabs in their order, its theme, and pages of its own by their route. The first tab is where the app starts and where back leads, and whatever leads to a tab that the client leaves out opens the first one. A page that the navigation does not know lies over any other, so a client adds one without a change to the shared code. `apps/companion` is that value and its `main`.
- **Any number of clients share the computer's daemon.** Each holds a lock with its name in the daemon's home, and the last one that quits decides whether the daemon stops. Kaji Desktop and Studio keep `desktop.lock` and `studio.lock`, which their earlier releases look for. Every other client holds `client-<name>.lock`.
- **Only Kaji Desktop is numbered together with the daemon** (`localdaemon.BundledVersion`). Every other client has numbers of its own, and says which daemon it goes with only when its build was told (`backendVersion`).

- **Each focused client supplies its home page.** The shared window in `apps/internal/ui/desktop/focus` accepts a title, icon, destination and page constructor. Following a notification, opening a workspace or going to settings leaves a way back to that page. Pilot supplies a default system key through its client options. The other apps leave that key free.
- **A canvas keeps positions and links on this computer, separately for each daemon.** Session identifiers name the nodes. A link alone starts no work. The user can put the preview of the last finished reply into another session’s draft and review it before sending. Moving a card or removing a link changes no session.
- **A bot step in a linear workflow keeps two identifiers.** The workflow records its workspace and bot. The engine checks the workspace and resolves project membership and permissions for each run, even after a team changes. A missing bot cannot silently become a demo session. The server advertises `workflowBots` and manual workflows run only after a separate action.

- **Each standalone Mac client has its own update feed.** The manual Studio workflow builds one selected app. The directory names its bundle suffix, version tags and feed. Publishing one app leaves the other version counters and the latest Desktop release alone. The app keeps its updater off outside the direct distribution channel. A configured feed does not imply a signed installer exists yet.

## Alternatives considered

- **A module per client**: each would carry a `go.mod` of 380 lines and its `go.sum`, and every new version of NSGo would change all of them. It separates no versions, since `go.work` chooses one for all.
- **A module `packages/app` for the shared code**: the backend and the CLI could import it, and it would need the same dependencies as the clients in a second `go.mod`. An `internal` directory says who may use it, and Go enforces that.
- **An interface that each client implements**: most of it would be the same in every client, and a client that says nothing about something would still need a method for it. A struct of values leaves that empty.
- **Leave the phone's layout in `apps/companion/internal` until a second client for phones needs it**, as it was at first: Go closes it to every other client, so the second one would begin with moving 300 files or with a copy. Several clients for phones are planned, and the desktop's console is shared for the same reason.
- **Let a client for phones only hide tabs of the companion**: it could not bring a page of its own, which is what such a client is for.
- **Keep the clients below `apps/kaji`**: no move, and the desktop app stays the parent of every other client.

## Consequences

- A new client needs no change in the backend, the Makefile or the tests of the boundaries.
- A computer that runs `kaji rollout watch` checks a new commit by the rules of its own version. One from before `devrelease.IsClient` cannot check or build a commit with this layout, and has to be updated first.
- An installed app from before this change looks for the program in `apps/kaji` when it builds itself from a local checkout, and refuses a commit with this layout as "expected a Kaji repository". It has to take one normal update first. The code of now builds both layouts.
- A release of Kaji Desktop or Studio from before the open set of locks does not see a third client. When it quits as the last of the two, it stops a daemon that it manages under that client, which then has to start one.
- A branch from before the move gets its changes to moved files by Git's rename detection. New files that it added to a moved directory, and imports of `apps/internal` in them, need the new path.

## Verification

`TestIndependentReleaseChannels` compares the macOS apps with the manual workflow and checks each feed. `.github/scripts/next-version_test.sh` tags the same commit for each app and checks that another release of the commit gets no number for that app.

Seeing an outgoing message proves only that the client sent it. With `KAJI_LIVE_CODEX_GUI=1` and `KAJI_LIVE_CODEX_HOME` pointing to a signed-in Codex home, the `TestLive` cases in Flow and the eight focused clients use a real account and may incur charges. Run only those packages and cases. The daemon and checkout are temporary. Most task tests commit a random release identifier to that checkout and ask the agent to read it without putting the answer in the prompt. Review checks the requested edit on disk, Chat checks both replies in the window, and Inbox opens an actual failed turn.

Each of the eight focused applications has a `TestFocused` scenario against an isolated daemon and Git repository. `TestTeamWorkflowBot` runs a workflow, removes the bot from the project team and checks that the next run fails without creating a session.

`TestClientsLinkOnlyTheirOwn` looks at everything that each client links for each of its targets. `TestAClientChoosesItsTabsAndPages` starts a client for phones with one common tab, a tab and a page of its own and a replaced page. `TestImportBoundaries` checks what Go leaves open: the CLI and the tools import no shared code of the clients, nothing shared brings the console or the phone's layout along, and `approot` and `hostview` know no layout. `TestRolloutOfClientsInOneModule` checks and builds a commit in which nothing names one of the clients. `TestCoordinateTasks` opens two tasks from the same main chat, checks their permissions against the daemon and brings one result back to the draft. `TestFlowDelivery` follows two worktrees through a review and a revision. `TestMetadataGenerationDaemonFlows` checks the planning request and `TestBoardPlanLimits` checks which suggestions the daemon accepts.
