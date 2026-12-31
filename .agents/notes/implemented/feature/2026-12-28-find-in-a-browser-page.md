# Agent Note: Find text in a page of the browser

Status: implemented

## Problem

Command+F worked in the conversation, files, documents, terminals and the history, but not in the pages of Kaji's browser. With a page beside the conversation the key searched the conversation, even while the keyboard was in the page.

## Decision

- The existing "Find in pane" shortcut (`pane.find`) opens a bar over the page, so one key, also a changed one, finds everywhere. It is bound a second time for the browser alone while the keyboard is in the pane (`shortcuts.BindWithin`), because the conversation beside it takes the same key wherever the keyboard is.
- Each chat on screen, the main one, the one in a split and a side chat, binds the shortcut the same way for the time the keyboard is in it (`findKey`). The key for the whole window exists only while a file or the browser shows. It used to exist always, and as the shortcut that was bound last it often took the key from a chat although there was no pane to search.
- The page is searched by its engine, through NSGo's `Ref.Find` (nsgo-dev/nsgo#7122), and not by a script: it marks the matches, scrolls to them and works in pages whose policy stops scripts. On iOS WebKit only selects the match, so NSGo scrolls to it (nsgo-dev/nsgo#7521).
- The bar says how many matches there are where the engine counts them, which macOS and Linux do up to 1,000, "No matches" everywhere, and nothing when all it knows is that there is one.
- The search belongs to its tab: another tab ends it, and so does a page that could not be loaded, whose message covers the page before. A page that loads in the tab is searched again, so the count is that of the page on screen.
- Without a page to look in the key stays with whatever else takes it, as on the start page. That holds too where web views cannot be asked (`CanFindInPages`): in the web client, whose pages are frames of other sites, and on Android.
- The bar is the one the documents have (`desktopFindBar`), and the phone's own find bar on an iPhone, opened from the browser's menu.
- The button that quotes the selected text of a page is away while the search is open, because the engine selects the match. The phone's bar takes the text as typed: its keyboard made another word of the start of one, and the page was searched for that.

## Alternatives considered

- **`window.find` through a script**: marks and counts nothing.
- **A script that wraps the matches in elements**: changes the page the user is building, which frameworks undo or break on.
- **A second shortcut for the browser**: the same key twice in the list, and two places to change it.
- **The key for the browser whenever it is on screen**: the conversation beside it could no longer be searched by key.

## Consequences

- Android's web view cannot be asked for a text yet (nsgo-dev/nsgo#7130), so its menu has no such row.
- With the keyboard in the conversation the key still searches the conversation.
- A page that changes without loading, as a single-page app does, is counted again with the next step and not by itself.

## Verification

`TestFindInAPageOfTheBrowser` and `TestTheConversationFindsWithoutAPage` in `apps/internal/ui/desktop/workspace`, `TestFindInAPageFromTheMenu` and `TestNoFindInAPageOnAndroid` in `apps/internal/ui/phone/thread`, and the scenarios `TestKajiBrowserFind` and `TestKajiFindKeySearchesTheChat` in `apps/ade`; NSGo's `TestFindInPage` runs the engines.
