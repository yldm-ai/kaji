# Agent Note: A start shows the right page once

Status: implemented

## Problem

Until the daemon answered, Home took its empty lists for the truth. Every start therefore opened on the welcome page with "Add project" and "Try demo". A new user saw it covered by the first-run wizard, a returning user saw it replaced by their own projects. That took a quarter of a second when the daemon ran, and more than a second when the login shell had to be read before the daemon could start.

## Decision

- **Home knows whether its host answered** (`HomeState.Starting`). Until then it shows Kaji's mark alone, and after 400 ms a line that Kaji starts. A host that cannot be reached is not starting: Home looks then as before.
- **Desktop opens the wizard with its first frame.** Whether a client is new is a setting of its own (`kaji.onboardingCompleted`), and the language and the look need no host. The time the daemon needs passes while the user makes the first two choices.
- **From the agents on the wizard needs the host.** The agents page says that Kaji starts and holds the Next button, or says why the host cannot be reached and offers what may help.
- **Studio waits as before**, because its wizard asks for the company, and only the host knows whether there is one.
- **The daemon still gets the whole environment of the login shell.** The shell is read while the window comes up, so nothing is left to save but the shell's own time.

## Alternatives considered

- **Keep the projects of the last start on this computer** and show them at once: an old list invites clicks on what is gone, and the lists are there a few milliseconds after the daemon.
- **Start the daemon before the shell is read** and hand the environment in later: agents started in between would not find their tools.
- **Keep the environment of the last start**: it holds keys and tokens, which do not belong in a file of Kaji's, and it is wrong after every change of a shell file.

## Consequences

- A test that looks for the welcome page has to wait for it, as nearly all of them did.
- The phone's app has its own pages and is not changed.

## Verification

- `TestANewClientStartsInTheWizard` and `TestAKnownClientStartsWithoutTheWelcomePage` in `apps/kaji/internal/ui/desktop` start the app on a host that does not answer yet.
