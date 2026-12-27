# Agent Note: The pages a turn read stand under its reply

Status: implemented

## Problem

A session that looks something up opens web pages, and its answer names some of them or none. To check the answer, a user had to unfold the turn's work and go through its tool calls. A link in the text is no proof either: a model can write an address it never opened.

## Decision

- **A line under the reply that ends a turn says how many pages the turn read** and opens the list of them, on the desktop and on phones. It is closed at first, and is not there when the turn read none.
- **The list comes from tool calls alone**, never from the words of the reply: calls that fetch a page, and those that open one in Kaji's browser. A call that failed or was refused does not count, and neither does a search, as its results were not opened.
- **Each row is a link that shows the address it leads to**, with nothing in its place. A page opened twice is listed once, wherever in it the call pointed. A user name and password in an address are neither shown nor opened, and the project's own server on this computer is left out.
- **Codex says that it opens a page with the same kind of item as a search.** The daemon now records those as a page with its address. Before, they were searches for an address.
- **No numbers in the text.** They would need the model to cite, and a number that points to the wrong page is worse than none.

## Alternatives considered

- **List the results of searches too**: a turn can have dozens, and most of them were not read.
- **Titles instead of addresses**: a title is what a page says about itself, and the tool calls do not carry it.

## Consequences

- Pages that a subagent read belong to its own conversation and are not listed in the one that started it.
- Codex sessions from before this change list no pages.
- A page read through a command such as `curl` is not listed.

## Verification

`pages_test.go` covers what counts as a page, the turn it belongs to and the order. `TestReplyListsThePagesItsTurnRead` covers the line, the list and a press. `TestCodexToolRowsSayWhatHappened` has a page that Codex opened.
