# Agent Note: Agents read a page as Markdown and answer its dialogs

Status: implemented

## Problem

An agent that wanted the text of a page had the accessibility snapshot, which lists elements to act on and loses tables, code and links, or it wrote its own script for `browser_evaluate`. A confirm or prompt was always dismissed while a browser tool ran, so an agent could not test what comes after "OK".

## Decision

- **`browser_read`** returns the page as Markdown as it stands after its scripts ran, in parts of 40,000 characters that end with a line. It takes the main content (`main`, or a single article), else the page without its navigation, sidebars and footer; `whole` takes everything and `ref` one element. The result says where the next part starts.
- **The page is copied, not changed.** A script builds plain HTML of what is shown: no hidden elements, scripts or inline pictures, full addresses, open shadow roots and frames of the same origin included. The app turns it into Markdown, so only the part asked for travels to the daemon.
- **The conversion is a library**, `github.com/JohannesKaufmann/html-to-markdown/v2` (MIT, pure Go), with its table and strikethrough plugins.
- **`browser_dialog` gives the answer ahead.** A page stops until its dialog is answered, so it can't be asked first. The answer holds for one confirm or prompt. It is used while a tool runs, and for ten seconds after the action, since a page may ask late. A question that the user's own click opens at another time is shown to the user as before.
- **A dismissed dialog says how to accept it**, so an agent finds the tool when it needs it.
- Reading needs the permission to read the workspace, answering the one to change it, as with the other browser tools. Both stay behind the switch for browser tools.

## Alternatives considered

- **Readability to find the article**: it guesses, and drops parts of documentation and dashboards. Pages name their main content more often than not, and `whole` is there for the rest.
- **Hold the dialog open and let the agent answer it**, as a debugger connection of Chrome can: the web views of macOS and Linux stop the page and every script in it, so no other tool could look at the page meanwhile.
- **Accept every confirm**: an agent would agree to things it has not read.

## Consequences

- The answer is gone when another page loads, and a dialog inside a frame or a "leave this page?" question does not get it.
- An older app answers that it does not know the two tools.
- `browser_export` and downloads as tools are not part of this.

## Verification

`read_test.go` covers the Markdown, the parts and, with node, the order of answers and the user's own clicks. `TestKajiBrowserAutomationLivePage` reads a real page and answers its dialog in a real web view.
