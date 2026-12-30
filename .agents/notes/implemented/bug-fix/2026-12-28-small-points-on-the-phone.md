# Agent Note: Small points on the phone

Status: implemented

## Problem

A round through the phone and tablet app in the simulator left six points that disturb without breaking anything:

- "The computer is overloaded" stood over the conversations with up to three heavy processes under it. It came and went with the load, and each time the list moved by up to four rows under the finger.
- The list column of a tablet is as wide as a small phone, but has the same actions beside its title, so of the computer's name only the first letters were left.
- The page of the demo computer showed `demo:en-US` as its address and `vdemo` as its version.
- A file of the demo could be read, and saving it to the device never ended.
- The daily rehearsal of a company that had not chosen a work language was written in Chinese, whatever language the app was in.
- A sheet opened from the message box left the keyboard up, over the lower half of the sheet, with the bubble of the autocorrection above it.

## Decision

- **One line on Control and Spaces, the whole on Hosts.** `PhonePressureLine` has the title, a chevron and the way to hide it. It opens Hosts, where `PhonePressure` names the processes with a Stop for each. *(Hosts presentation and dismissal were later refined in [quiet per-host load status on the phone](2026-12-30-quiet-phone-host-load-status.md).)*
- **In two columns the computer stands under the title.** `TabHeader` asks `PhoneColumns`. It takes a line of 28 points under the title and its buttons, and its target reaches past it to 44.
- **The demo has no address and no version.** Its host sends none, and the page of a computer leaves the address out for `HostTransportDemo`.
- **The demo hands out its files**, as a computer does.
- **The app says its language when it connects** (`HelloClientInfo.Language`). The rehearsal is written in the company's work language, else in that of the app that connected last, else, after a restart, in that of the rehearsal before. The first one waits for an app. An app that says no language, or one there is no script in, gets English.
- **The sheet takes the keyboard away in NSGo** (nsgo-dev/nsgo#6681), since every app with a sheet over a field has it. Kaji does nothing about it.

## Alternatives considered

- **Reserve the room for the pressure**: keeps the list still, and leaves an empty band on most days.
- **Show the pressure only on Hosts**: whoever waits for a slow agent would not learn why it is slow.
- **Shorten the actions beside the title on a tablet**: they are the ones used most, and the name would still be cut.
- **The language of the computer's system for the rehearsal**: a server often runs in English or `C` while its owner reads something else.
- **Ask for the language in the office first**: a question before anything can be seen.

## Consequences

- A rehearsal keeps the language it was opened in. Changing the language of the app shows from the next connection on, in the rehearsal of the next day.
- With two people in two languages at one practice office the last one to connect decides.
- A practice office that no app has ever opened has no rehearsal.

## Verification

- `TestPracticeSpeaksTheLanguageOfTheApp`, `TestPracticeOpening` (a phone in Japanese opens the office), `TestControlBellAndPressure`, `TestControlNamesItsComputerInANarrowColumn`, `TestKajiMobileDemo`, `TestDemoFiles`.
