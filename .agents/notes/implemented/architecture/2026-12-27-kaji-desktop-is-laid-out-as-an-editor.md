# Agent Note: Kaji Desktop is laid out as an editor

Status: implemented

## Problem

[Kaji Desktop and Kaji Studio are two apps](2026-12-26-the-phone-is-a-project-of-its-own.md), but Kaji Desktop showed the console of Studio's desk as it was: the round stripe of stations, the constellation in Settings, the world's colours, and each tool in the place of the conversation. People who come from an editor look for their projects at the left, the conversation in the middle, files and diffs beside it and a terminal below. Studio must stay as it is.

## Decision

Kaji Desktop arranges the pages it shares with Studio in a window of its own.

- **`desktop.standalone` lays out the window and `desktop.Console` lays out Studio's desk.** Both fill themselves with the same `pages`, so a fix to a pane reaches both. Kaji Desktop puts the workspace menu, branch and ship controls in the window title bar alongside history, search and the panel buttons. The workspace page adds its own header only in Studio. The call panel counts the title bar once and clears the document tabs below it.
- **State asks for a pane, the client decides its place.** `AppState.ShowPane` replaces setting `ActivePane` to a tool. Studio shows the tool in the place of the conversation, as before. In Kaji Desktop it opens in the split beside the conversation, with a tab for each open tool, and terminals open in the dock below. A layout that Studio saved with a tool in the conversation's place is moved beside it when Kaji Desktop restores it.
- **The root says which client it is, not a boot option.** `desktop.Root` calls `AppState.UseWorkbench` when it has no Studio layout, before anything shows. Further windows and tests that build a `Root` get the right layout without passing it on.
- **Shared pages ask `AppState.Workbench` where the world shows through them.** Settings list their pages at the left, headers and toolbars are flat, and Home, the fleet, the bots and the first run have no artwork. Desktop uses its own light and dark palettes. A dark variant replaces only the dark palette. Studio keeps the colours of its world.
- **An empty conversation shows the workspace folder and the tools that act on it.** Files selects the file tree even when the side panel last showed ports. Terminal follows the title bar's visibility rule and toggles the same dock. Changes opens the review beside the draft. The controls and suggestions scroll with the conversation so the message box stays reachable in a short pane.
- **The sidebar puts requests for input and unread failures first.** Each conversation appears once, in the first applicable group of attention, pinned, running and recent. Pins belong to a host and a session on this desktop, so two hosts can use the same session ID. These groups follow the workspace filters, yield to search and disappear in the archive. The session menu also works from search results. Folding the conversations keeps each group’s expansion state. Folding the projects leaves the conversation groups within reach.
- **Starting and resuming work use the same workspace selection as the tabs.** A project with one visible checkout opens its draft directly. Where there are several, the project button asks for the checkout first. A new conversation offers the last three top-level chats in this workspace and can open one beside the draft. The tab menu lists open tabs in strip order so a long row can be navigated without scrolling it or changing its geometry.
- **The expanded composer keeps its input while previewing Markdown.** The toolbar uses the native field's UTF-16 selection and insert command so undo stays in the input. Preview hides that input and renders the draft locally. Returning to source restores focus. The compact input and the studio keep their ordinary controls.
- **A terminal profile on the start page creates its shell before revealing the dock.** Opening an empty dock first would start a default shell as well. A reply for another workspace must leave the current dock alone.
- **The composer shows where the next message goes.** Its footer switches workspaces through the usual selection path and opens the current branch's changes. A separate effort picker appears when the model has several levels and the accessories have room. The configuration menu keeps every option at smaller widths.
- **The title bar keeps files, review and the terminal.** Desktop windows at least 1100 points wide also have a right rail for pinned tools. Opening a tool from the menu uses the same split as a pinned button. Only the pin submenu and the button context menu change which buttons stay visible. Hidden tools remain hidden in both menus. Focus mode hides the rail.
- **Session tabs keep their width when selected.** The fill and text colour change while the title keeps its weight. A heavier title moved neighbouring tabs even with space to spare.
- **Searching the sidebar replaces grouping controls with All and Sessions.** All previews the three most recently updated matching sessions above the workspaces, which use their own names during search. Sessions keeps the query and shows fifty matches at a time. Each match opens its own conversation, even if the workspace would restore another one.
- **Closing a tab leaves the session running.** Desktop remembers closed tabs by host and workspace for the life of the window. The sidebar and the restore menu open them again. Closing the selected tab picks a neighbour outside the split, or the workspace draft when none remains. Selecting the split's session would put the conversation just closed back on screen.
- **The narrowest Desktop window is 808 points wide.** The left column takes 22% of the window, bounded between 248 and 316 points. Its first 50 points hold the destinations, which stay in place as tasks scroll. The conversation and an open file each need 280 points. Files and Ports share the header of the right panel. At widths that cannot fit that panel the same tabs appear in a sheet. Only Studio reserves a separate strip for the tools and keeps its 600-point minimum.

## Alternatives considered

- **Restyle `Console` for both**: one layout to maintain. Studio's desk would change too, and a tool could still take the place of the conversation.
- **A setting that switches the layout**: every user of either app would have to find it, and both layouts would have to work in both windows.
- **Copies of the pages for Kaji Desktop**: no question for `Workbench` in shared code. Every fix to a pane or to Settings would then be made twice.
- **Keep the 600 points of Studio**: a narrower window. With a file open the send button lay over the message box.

## Consequences

- Home offers a project, an imported conversation or the demo. Projects, the session fleet and automations sit above the workspace groups. They stay reachable when a filter hides every workspace.
- Code that opens a tool must call `ShowPane`. Setting `ActivePane` to a tool puts it in the place of the conversation in Kaji Desktop too.
- Both clients share the stored layout of a workspace, and each shows it in its own way.
- The filter reads session snapshots in the visible workspace groups. Searching older messages can contact the other computers, so the user asks for global chat search explicitly.
- The office stays reachable from the sidebar, which starts Kaji Studio. A link to the office in Kaji Desktop leaves its page as it is.

## Verification

`TestWorkbenchOpensToolsBesideTheConversation` and `TestStudioShowsToolsInTheConversationsPlace` cover where a pane goes. The scenarios `TestKajiDesktopWorkbench`, `TestKajiDesktopHasNoWorld`, `TestKajiDesktopNarrowWindow` and `TestKajiDesktopLight` start the root of Kaji Desktop on a daemon and measure where the panes lie. They check that the workspace actions appear only in the title bar and fit between search and review at minimum width. `TestDesktopSessionStart` exercises the folder, both tools, a hidden terminal, demo prompts and a narrow conversation with a draft. `TestDesktopWorkspaceList` and `TestDesktopSessionSearch` cover remote workspaces, the session preview, paging, opening an older chat, clearing the filter and passing the query to global search. `TestWorkbenchSessionTabGeometry` checks that selecting each of three visible conversations keeps all three frames in place. `TestWorkbenchCloseSessionTabs` checks closing, restoring and returning to a workspace. The state tests cover drafts, splits and host isolation. `TestDesktopSessionShortcuts` checks session visibility, paging and navigation. `TestDesktopQuickControls` exercises the effort picker, draft switching, review and tool pins. The other desktop scenarios run in Studio's window and keep that unchanged.

`TestDesktopWritingAndResume` checks profile choices, formatting, preview, narrow layouts and draft recovery. `TestWritingSelection` covers Unicode ranges and multiline lists. `TestDesktopSessionActions` and `TestWorkbenchCloseSessionTabs` exercise project drafts and switching through the tab list.
