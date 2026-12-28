# Agent Note: Saved prompts and bots in the user's order

Status: implemented

## Problem

Saved prompts were listed by name and bots in the order they were made, the main one first. Somebody who uses two of thirty prompts every day found them wherever the alphabet put them, and a bot could not be moved at all.

## Decision

- The host keeps the order, so every connected app and the command line show the same one. It is a list of names (prompts) or IDs (bots) in `store_meta`, beside the data and not in it: built-in prompts and those of a repository have no row of their own that could hold a place.
- **An app sends the whole list it shows, and the host merges it** (`protocol.MergeOrder`): what the list leaves out keeps its place. So a move in one repository does not disturb the prompts of another, and two devices that move things at once lose nothing but the older of the two orders.
- What has no place follows the rest in the order of before: prompts by name, bots with the main one first and then by age. Without an order by hand nothing changes. With one, the main bot stands where the user put it.
- `prompt.changed` announces a new order of the prompts, as every change of the library. Bots have `bot.ordered` with all IDs, because one `bot.changed` for each moved bot would show the lists half sorted in between.
- The app moves the row at once and goes back to the host's list when the host refuses. The next move waits until the last one arrived.
- Rows move as the queued messages do, by a grip or by the entries of a menu, which also work with the keyboard. The code of the queue became `ui/handorder` for this. Prompts have the grip; a bot is dragged as a whole and opens the menu on a right click or, on the phone, when it is held.
- Editing the prompts' order needs `daemon.manage`, as editing the prompts does, and the bots' order needs `workspace.write`, as changing a bot does.
- `ServerFeatures.HandOrder` says that a host knows the requests. Lists of an older host stay as they were, without grips and menus.

## Alternatives considered

- **A number at each prompt and bot**: built-in and repository prompts would have needed rows of their own, and a move would have written many of them.
- **One request that moves one entry before another**: the host does not know which entries the app shows, so "one up" could land behind something invisible.
- **The main bot always first**: it is one drag to have it there, and a rule against the user's own order would surprise.

## Consequences

- Names of prompts that no longer exist stay in the list, up to 5000 entries, and get their place back when the prompt returns.
- `kaji bot ls` lists the bots in this order now, and no longer the last changed first.
- On the phone only bots of no department can be moved; the others stand where the company put them.

## Verification

`TestMergeOrder`, `TestMoveInOrder`, `TestSortBots`, `TestToPlace`, `TestHandOrder` in the daemon (events, a second repository, a restart) and the scenario `TestKajiHandOrder` with a desktop and a phone on one host; `TestKajiQueueControls` for the shared code.
