# Agent Note: Report a problem

Status: implemented

## Problem

Nothing in the app said where a problem goes, and a report without the versions needs a question first.

## Decision

- "Report a problem" in Settings, About, in the new Help menu and in the command center opens a new issue of Kaji's public repository in the system's browser. The headings of a useful report and the versions of the app, the system and the daemon are filled in.
- **Kaji sends nothing.** The user reads, completes and submits the issue on GitHub's page. The address names versions and platforms only, never a host, an account, a folder or a conversation. More detail stays a choice: Settings, Daemon, Diagnostics copies it.
- The Help menu carries the system's help role, which puts macOS's search of the menus into it, and lists the keyboard shortcuts.

## Alternatives considered

- **Adding the daemon's report to the address**: it names the computer and folders, the page is public, and an address holds only a few kilobytes.
- **A form in the app that posts for the user**: it needs an account's token or a service of Kaji's own.

## Consequences

- Reporting takes a GitHub account.

## Verification

`TestProblemURL` covers the address and that the host's name is not in it. The settings scenario presses the button.
