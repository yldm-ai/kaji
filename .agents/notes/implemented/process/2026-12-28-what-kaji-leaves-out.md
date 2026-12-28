# Agent Note: What Kaji leaves out of comparable apps

Status: implemented

## Problem

Kaji was compared feature by feature with alma, an open source app for agents on the desktop and the phone. Most of what Kaji lacked was built. Some things were left out on purpose, and nothing said so, so each later comparison would raise them again.

## Decision

These stay out, each for the reason given.

Against the terms of a service, or a risk for the user's accounts:

- **A subscription served as an API**, and commands that print the keys of a provider. The services sell a subscription for their own apps, and an account can be closed for it.
- **Reading Twitter or Xiaohongshu with the user's sign-in** through tools that act as a browser. Both forbid it, and accounts get suspended.
- **Copying cookies or passwords out of other browsers.** The browser of the app has profiles with sign-ins of their own ([browser profiles](../feature/2026-12-26-browser-profiles-keep-sign-ins-apart.md)).

More of the user's life than a task needs:

- **A recorder of everything on the screen**, and a look back at the day made from it. A session sees the screen when the user lets it, for one task.
- **Reading the notices of other apps** and passing them to an agent. They hold codes for signing in and messages of other people, who did not agree to it.
- **A password for unlocking a computer kept on the phone.** Whoever holds the unlocked phone would have the computer too. The remote desktop asks for it each time.

A service that somebody has to run:

- **An account, a cloud and a community of the maker's own.** Hosts belong to the user, devices reach them directly or over a network the user chose, and `kaji daemon export` carries the data to another computer.
- **Team pages and channels where people write to each other.** People have such an app already. Kaji's bots take part in it, and access can be given to a person without an account.

Another product:

- **A companion with moods, tiredness, travels, selfies or a voice for singing**, games, live coding of music, seasonal decoration and the looks of old versions of Windows.
- **An advertisement for the app in commits and pull requests.**

Kaji does it in another way:

- **A legion with ranks.** The arena, workflows, missions, swarms and profiles divide work by what has to be done, and say who does what.
- **Boards as files in the repository.** The daemon and every clone would write the same file, and each merge would have to settle it. Boards are in the daemon's database and follow GitHub issues.
- **Going on by itself when a reply announces a next step.** It would spend a turn on a guess about a sentence. A goal does it because the user asked for it, and `/goal` sets one in the middle of a session.
- **Private chats that no memory sees.** Kaji collects nothing across sessions by itself, so there is nothing to switch off. What sessions share are rules that the user approved.
- **Snooze, mute, a color and Done for several selected workspaces.** Read, unread, pin, label and archive work for a selection ([more for selected workspaces](../feature/2026-12-28-more-for-selected-workspaces.md)), as those are what a long list is tidied with. The other four are a decision about one conversation, and each more entry makes the menu of the selection longer for everybody.
- **Making a .pptx**, with a way to point at an element of a slide. Design makes slides as an HTML page, in the look the user picks, and shows them in the browser of the app, where an element can be pointed at. In a .pptx that exists the app shows the slides and edits their text. A new file for PowerPoint that is good to edit needs layouts and masters, and an agent can write one with a skill when somebody asks for it.
- **Running inside another terminal multiplexer** and moving chats between the two. Sessions and terminals live in the daemon already and outlast the app.
- **Switches for the way an agent edits files, picks its tools or keeps pictures.** They belong to the agent, which has its own settings.
- **Rewriting the output of a command before the model of Kaji's own agent reads it**, to save tokens. The model would decide on a text the command did not print. A long output loses its middle, and the model is told where the whole one is.
- **Half filled dialogs of the settings kept after their window closes.** Kaji's settings are a page of the main window, which stays open while the user fetches a key from a website.
- **Ignoring a click on a row that just moved under the pointer.** The sidebar holds its layout while the pointer rests on it, so its rows do not move there.
- **Folding every project with one click, a theme tried while one moves through the list, an update at a quiet hour.** Each is a small convenience with a key or a setting of its own. Sections fold one by one, and an update restarts the daemon only after its work has ended.

## Alternatives considered

- **One note for each**: a page of notes about things that do not exist hides those about things that do.
- **Building them switched off**: every one would still have to be kept working and safe, and a switch says that it is recommended to somebody.

## Consequences

- A comparison with another app starts from this list. A point leaves it when its reason no longer holds, for example when a service offers an official way in, and then gets a note of its own.
- Points that other notes decide are not repeated here, such as memory that a model fills by itself ([the host keeps rules](../feature/2026-12-26-the-host-keeps-rules.md)).

## Verification

Six readers compared the two apps by their code on 2026-12-28, without running alma. A seventh read alma's desktop app the same day for what no text names, by the headings and comments of its files and the code where something looked new. The reasons were checked against Kaji's notes and code, not against the current terms of each service.
