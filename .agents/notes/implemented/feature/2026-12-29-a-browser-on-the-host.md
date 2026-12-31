# Agent Note: A browser on the host

Status: implemented

## Problem

The `browser_*` tools work in the browser of a connected Kaji app. A host without a screen runs schedules and bots with nobody connected, and there every browser tool answered that no host is connected. A phone does not help either, because its app has no web view for them.

## Decision

- With "Browser of this host" (`browser_on_host`), the daemon starts a Chrome or Chromium that is installed on its computer, without a window. The setting is off by default, belongs to one host and is not copied to another one, and counts only while the browser tools are on. Like the other settings of a host, only a client with `daemon.manage` changes it.
- The broker knows it as the spare host. It opens tabs only while no app that shows web pages is connected. Tabs that it has stay in it, so that work goes on when an app connects in the middle of it.
- Kaji installs no browser. When none is found, the first command and the settings say what to install. Chromium as a snap is passed over, because it may not write to a hidden folder such as Kaji's home. On Windows it is not offered yet.
- It starts with the first command and stops 15 minutes after the last one, when the last session with a tab ends, with the daemon, and when the setting is turned off. Commands go over a pipe between the daemon and Chrome (`--remote-debugging-pipe`), so there is no port that others could use.
- **Every session has a browser context of its own**: pages, cookies, storage and downloads. Two sessions that work at the same time reach nothing of each other, also in the same workspace, and a session for a group chat gets nothing from the owner's. A context goes when its session is archived, closed or deleted. A caller that is no open session of this daemon is refused, because no end of a session would clear up after it.
- **Nothing stays on the disk.** Each run has a new folder below `browser` in Kaji's home, for its user only (0700), with Chrome's profile, temporary files, crash reports and the downloads. It is removed when the browser stops. When the browser stops for want of use, or a session has not used it for 15 minutes while others work, the daemon keeps the cookies of the session in memory and puts them back, so that a session that goes on stays signed in.
- **A daemon that is killed takes the browser with it.** Chrome 159 on macOS goes on when its pipe breaks while it has pages in a browser context, so a small shell waits beside it for the end of the daemon, ends Chrome and removes its folder (`watch_unix.go`). On Linux the kernel ends Chrome with the daemon as well. The next daemon removes what is left all the same, also with the setting off.
- Chrome's own sandbox stays on. Where Chrome cannot start with it, such as as root or under Ubuntu's AppArmor rule, the error says so.
- It runs all commands of the app's browser except `hand_over` and `wait_for_user`, because nobody sits at it. For the same reason a step that pays (`browserauto.PaymentOf`) is refused, where the app asks its user.
- Addresses pass `protocol.ValidateBrowserCommand` as in the app, which takes only http and https. Chrome itself keeps pages and scripts from `file:`, `chrome:` and the like, and a test holds it to that.
- **Every connection goes through a proxy of the daemon's own** (`guard.go`), one for each session, that looks at the address it really connects to. A check of the URL alone would miss redirects, scripts in a page and names that resolve to another address later. No session reaches a port that the daemon's process listens on, since the daemon trusts connections from its own computer, or the link-local addresses where a cloud machine hands out its credentials. A session for a group chat reaches only the internet: neither this computer nor its local network. The rules for addresses are those of the `web_fetch` tool, in `packages/daemon/internal/webaddr`. Loopback does not go past the proxy, and WebRTC sends nothing without it.
- The user's own proxy, if there is one, stands behind that one. A name that only it can look up is passed on without its address, as `web_fetch` does. When it takes a password, the guards ask Chrome for one that is made up for the run, so that no other program of the computer borrows the user's.
- A session keeps at most 50 tabs and pushes out only its own. Those that other sessions left open do not count, or 50 runs of a schedule would lock out everybody after them.
- Files for an upload are read by the daemon from the session's folder, and a download is saved into it, by the same code as for the app (`browsertools.ResolveUploadFiles`, `browsertools.SaveDownload`). Until then a download lies under an ID that Chrome made up, never under the name that the page chose. A tab gives at most 10 files, and all files together at most 1 GB.
- The scripts that read and describe a page moved from the apps to `packages/daemon/agents/browserauto`, so that both browsers give a session the same snapshot, references, dialogs and judgement of payments.

## Alternatives considered

- Playwright or Puppeteer: they need Node and download a browser of their own.
- To write the protocol by hand: `chromedp` is maintained, under the MIT license and written in Go.
- The system's web view (WebKitGTK) in a hidden window: it needs a display, and the daemon has no user interface libraries.
- A debugging port on the loopback address: every user of the computer could then control the browser with its sign-ins.
- To leave the sandbox out where it does not start: pages come from anywhere, and the browser runs as the user who has the projects and keys.
- To check only the address of a command, or each request in Chrome (`Fetch.requestPaused`): a name can resolve to another address when Chrome connects, and requests of workers and web sockets do not pass there.
- One proxy for all sessions: it would have to tell them apart by a password, which Chrome asks for page by page.
- One profile that stays in Kaji's home, with the sign-ins of the owner for all sessions that are not for a group: every session, also one that reads a page somebody else wrote, would act as the owner on each site that was ever signed in to, and the cookies would lie on the disk for every program of the user. It would save a schedule from signing in at each run. An early version had it.
- To let Chrome end by itself when its pipe breaks: see above.

## Consequences

- A schedule that starts a new session for each run signs in at each run. A schedule that goes on in one session stays signed in, except on sites that keep the sign-in in the page's storage and not in cookies: that storage goes when the browser stops.
- Files that a session has not saved are gone when the browser stops.
- A session of the owner opens a server that it runs on this computer, but not through an address that the daemon itself serves for it. A session for a group opens neither.
- This is no sandbox for the agent: a session that has a shell can read what its user can.
- Certificates from the setting for an own certificate authority do not count in Chrome, which asks the system.

## Verification

- `packages/daemon/agents/hostbrowser` runs an installed Chrome against pages of a local server: forms, dialogs, windows, a page that cannot be reached, sessions that share nothing, the end of a session, stopping, a crash of the browser and of the daemon with nothing left on the disk, addresses of the host, payments, downloads and a proxy with a password. Without a browser these tests are skipped. `KAJI_BROWSER_PATH` names one.
- `TestPagesStayWhereTheirSessionMayGo` opens a page that tries a redirect, a script, a frame, a picture, a web socket, WebRTC and WebTransport against a server of the computer, for a session of a group and one of the owner. It ran with Chrome 159 on Ubuntu 24.04.
- `TestOwnBrowserServesEachSessionApart` in `packages/daemon/server` does it with sessions of a daemon that are archived and deleted.
- `TestSpareBrowserStandsInForAnApp` in `packages/daemon/agents/browsertools`.
