# Agent Note: The phone works in the projects of every computer

Status: implemented

## Problem

After [a phone starts work on any computer](2026-12-29-a-phone-starts-work-on-any-computer.md), a session could run on every computer, but only in a project that the active one has too. A project that exists on one computer only, and every project while the phone showed a cloud node, still needed "Switch to this computer".

## Decision

- `RemoteHost` carries the projects of its computer. They come with the first poll, then every five minutes, and at once when a workspace names an unknown project. A background session lists them when it connects and subscribes to `project_update`, which nobody gets without asking.
- A daemon tells every client with `project_removed` that a project is no longer in Kaji, and passes on what a computer it is linked to says about its own, with the host's ID in `hostId`. An event that has a `hostId` already is not passed on, so it goes one link far and never in a circle. What changes on a computer behind a link otherwise waits for the next list.
- The project list of a new conversation ends with "On other computers": the projects of computers that answer and that the active one has no clone of, by repository. A repository that several of them have is there once, on the computer that worked on it last. Each row names its computer.
- Such a project is picked by `RemoteHostKey(host, project)`, so drafts, files, branches, records of failed starts and the last choice work as for any other project. `callFor` sends what concerns it to its computer: the upload of files, the list of branches and the creation of the workspace. A computer that the phone has no session with gets one for the call, routed through the daemon that is linked to it.
- "Runs on" stays about the task. The active daemon passes a task on where it can. Otherwise a choice picks the clone of the same repository on the chosen computer, or the project it worked on last, and the row names that project before it is chosen.
- "Start here" on the page of a computer does the same, and "Switch to this computer" is gone from there. A computer without a project is entered, because its first project is made on it. The settings keep the list of paired computers with its way to connect.
- The Spaces page, which [lists the whole fleet](../bug-fix/2026-12-29-spaces-on-the-phone-lists-the-whole-fleet.md), names the active computer above its projects as well, and the + beside another one starts work there in the same way.

## Alternatives considered

- Entering the computer when one of its projects is picked. It needs no requests to other computers, and it changes every page behind the new conversation and takes seconds before the first word can be typed.
- Listing each clone. With nine computers most repositories would be there several times, and the choice of the computer is a question of its own.
- Listing the projects of every computer more often. Each list goes over the link of each computer all day, for something that seldom happens.
- Merging the workspaces of a repository from all computers into one group on the Spaces page. The active computer's groups can be sorted, folded and selected by its own records, which the others do not have.

## Consequences

- The agents and models on offer are those of the active computer. One that the other computer lacks fails there with its reason, and the task stays for another try.
- A computer with an older daemon does not send `project_removed`: a project removed there stays in the lists until the next poll, or until the background session connects again.
- A mission still runs on the active computer, so its project list has no projects of others.
- The desktop app keeps its lists. It names the active computer and its projects at all times.

## Verification

- `TestHomeProjectsOfOtherComputers`: what is listed and once, the search, and what a chosen computer does to the project and the text.
- `TestKajiPhoneWorksInAProjectElsewhere`: with two daemons, a phone on one of them starts a session in a project that only the other has, with a file and from another branch, stays where it is, and opens the workspace from the Spaces page.
- `TestProjectsOfOtherComputersFollowThem`: a project removed on the active computer, on one with a background session and on one behind the active daemon's link leaves each list, and one added on a computer with a background session appears.
- `TestKajiMobileHostSwitch` starts work on a paired computer without projects from its page.
