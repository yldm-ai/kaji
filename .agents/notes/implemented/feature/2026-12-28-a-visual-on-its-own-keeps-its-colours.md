# Agent Note: A visual on its own keeps its colours and opens in the browser

Status: implemented

## Problem

A visual styles itself with Kaji's colours, which come from the app's script. Copied or saved, the page had none of them: text without its accent, boxes without their background. A large visual could also be seen only as wide as the app.

## Decision

- Copying and saving put the colours of the light and the dark theme into the page, and `data-theme` follows the system. They come after the policy that the daemon put in, and before the page's own styles, which still win.
- On a computer a visual has a button that opens it in the browser. A visual is untrusted, and a browser lets a page of its own go anywhere, to Kaji's pages on this computer as well. So the browser gets a document of Kaji's that shows the visual in a frame with an origin of its own, which may run scripts and nothing more (`sandbox="allow-scripts"`). The frame inherits the policy of the document around it (`protocol.VisualCSP`), whatever the page says itself, and that policy lets no frame load an address. The visual therefore has the network of the card, no local files, and no way to another page.
- The policy is in `packages/protocol`, where the daemon and the app use the same one.
- The file for the browser lies in the app's cache folder, readable for the user alone. Files older than a day are removed when the next one is written.

## Alternatives considered

- **Opening the stored page as it is**: the policy in a page does not limit where the page itself goes, and as a file it would stand among the user's other files.
- **Serving it from the daemon**: the daemon would then have a page of an agent under its own address.
- **Letting links leave the frame**: in the card a link asks before it opens. The browser has no such question, so links to other pages do nothing there. Links to a place in the page scroll.

## Consequences

- `kaji.prompt` does nothing in the browser, as there is no message box.
- The program that opens is the one the system has for web pages.
- A saved or copied page is the user's own file and stands without the frame, as before.

## Verification

- `TestAVisualOnItsOwnHasItsColours`, `TestAVisualInTheBrowserKeepsItsLimits`, `TestVisualsForTheBrowserDoNotPileUp`, and the scenario of visuals in the chat.
- A page that tries fetch, beacon, WebSocket, a window, a frame, a form, storage, a local picture, the page around it, and to leave by address, refresh, link and parent, opened from a file in headless Chrome and in WebKit on macOS against a local server. In the frame no request arrived, with the page's own policy and without it. The same page without the frame reached the server in each of the ways to leave. Firefox was not tried.
