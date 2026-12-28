# Agent Note: Agents save pages and downloads into their folder

Status: implemented

## Problem

An agent could look at a page, but not keep it: `browser_screenshot` gives the picture to the model only. A download that an agent started went to the user's downloads folder, where a session has no business and which a session on another computer cannot reach.

## Decision

- **`browser_export`** saves a picture of the whole page as a PNG file. It uses the `screenshot` command of the app, so it works with older apps too.
- **`browser_downloads`** lists the files a tab gave to the calling session and waits for running ones. **`browser_save_download`** puts one of them into the session's folder.
- **A file that comes while a session works in a tab is the session's.** The app keeps it in a folder of its own and not in the user's downloads folder. It is in the list of downloads as before, so the user can see and take it. What the user loads in other tabs, or after the turn, goes to the downloads folder as always, and no session gets to see it. The app's copies go with their entry, and at the next start.
- **The daemon writes the file**, since the app may run on another computer than the session. A download travels in parts of 4 MB, up to 512 MB.
- **Nothing leaves the session's folder.** The daemon opens files through `os.Root`, so neither `..` nor a symbolic link leads out. Git's own files are refused, and no file is replaced.
- **The agent names every file.** The name a page gives its download is shown to the agent in quotes and never used: a page could offer `CLAUDE.md`, `.envrc` or `conftest.py`, which the next session or a tool loads by itself. The path is also what the user reads where a provider asks before the tool runs.
- **Saving needs the permission to change the workspace**, as other writes do, so a side chat that only reads cannot save. Listing needs the one to read it. Providers ask the user about these tools as about the other browser tools.
- The limit of five files before the user is asked holds for sessions too, and the list says when a page is held back.

## Alternatives considered

- **Give the page's download address to the daemon and let it load the file**: it lacks the page's sign-in, and files a page makes itself have no address that others can load.
- **Save under the download's name in a folder of its own**: instructions for agents and test files are also loaded from folders below the project, and a list of dangerous names is never complete.
- **Name the target file before the download starts**: a page may give a file on a press, a form or a timer, so the tool would have to start all of them.
- **Copy out of the user's downloads folder**: every file an agent tries would stay there.

## Consequences

- A user who starts a download in the very tab a session is working in finds it in the app's list and not in the downloads folder.
- A page as PDF is missing: NSGo's web view cannot make one yet.

## Verification

`save_test.go` covers the paths, the parts and the refusals. `TestKajiBrowserSessionFiles` has a running session take a download and a picture through the real daemon and app.
