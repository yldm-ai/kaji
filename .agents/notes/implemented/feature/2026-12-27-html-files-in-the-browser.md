# Agent Note: The browser shows HTML files of the workspace

Status: implemented

## Problem

Sessions write reports and small sites as HTML files, and Kaji showed only their source. To see one, the user had to find it in the file manager, or start a server when the workspace was on another computer. Two smaller things were missing as well: an address without a scheme always became `http://`, which many sites refuse, and nothing led from a page in Kaji to the browser of the system.

## Decision

- **"Open in Browser" on an HTML file**: in the menu of the file list, over the open file, in the menu of a file named in a reply, and in the tools of a file on a phone.
- **The tab shows a `file://` address**, that of the file on its own computer. The same address can be typed. `webFolder` in `apps/kaji/internal/state/browser_files.go` serves the page from this device's loopback address and reads each file through the app's connection, so it works alike for a workspace on this computer, on another one and on a phone. `BrowserState.source` and `PageURL` translate between the two addresses, as they do for forwards.
- **What a page may read.** Scripts of a page can read whatever comes from its own address. They get the folder of the page and what is below it. For the rest of the workspace only requests whose answer scripts cannot read are served, told apart by `Sec-Fetch-Dest`: styles, scripts, fonts, media, and pages the user goes to. Names that start with a dot are never served, and a file outside every open workspace is refused.
- **Nobody else reads along.** The first address holds a random token, which becomes a cookie that scripts cannot see; every other request needs it. Requests under another host name are refused, which keeps pages of the internet out that point a name at this device. Each server ends with its tab.
- **A site built for the top of a server** names its files as `/assets/app.js`. What is not found from the workspace is looked for in the page's folder.
- **Addresses without a scheme** open with `https://` when they are names of the internet without a port. Numbers, single names, endings such as `.local` and `.test`, and other ports keep `http://`, which is what servers of a developer answer to.
- **A button beside the address opens the page in the system's browser.** A page of another computer goes there through the forward of the tab.

## Alternatives considered

- **Load the file with `file://` in the web view**: no server. It reads nothing from another computer, and each platform has its own rules about which neighbours the page may load.
- **Serve from the daemon**: one server instead of one for each device. The daemon would need an address that every paired device reaches, with its own access rules.
- **Serve the page's folder only**: the simplest rule, but a page in `docs/` that uses `../shared/style.css` is common.
- **Try `https` and fall back to `http`** as large browsers do: a server that does not answer on port 443 costs the wait for a time-out, and the web views do not report the reason in the same way.

## Consequences

- The page is read when it loads. After a change of the file the tab has to be reloaded.
- A page that reads a file above its own folder with `fetch` does not get it.
- When a system's web view sends no `Sec-Fetch-Dest`, only the page's folder works.
- In the system's browser, a file or a page of another computer stops loading when its tab in Kaji closes.
- The web app has no such page, because a web page cannot listen on a port.

## Verification

- `TestBrowserShowsFilesOfTheWorkspace` pairs a phone with a daemon and requests the page, its neighbours, files above its folder, hidden files, and the page as a stranger.
- `TestWebFile` and `TestBrowserAddress` cover the addresses.
- No picture was taken, and no web view loaded such a page in a test: headless tests have none.
