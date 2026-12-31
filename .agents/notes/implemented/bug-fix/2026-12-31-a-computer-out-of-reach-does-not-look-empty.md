# Agent Note: A computer out of reach does not look empty

Status: implemented

## Problem

When the app started while its computer could not be reached, Home, Fleet, Team, Projects and Automations showed what they show for a computer without anything: "No workspaces yet", a welcome, a button for the first project. Only a small red dot said otherwise. A message sent after the connection was lost stayed invisible for up to 30 seconds, because the app kept the dropped client and waited for it before the message went to the outbox.

## Decision

- **A page of lists says that the computer is not connected until it answered once.** `HomeState.Unreached` is true while the connection has failed, no list ever arrived and nothing is known. `listed` in `apps/internal/ui/desktop/console.go` puts `unreachedPage` in place of the page, with the same remedy as the status line (`shellkit.ConnRemedy`). The sidebar's empty list says the same.
- **What is known stays.** Once a list has arrived, or was kept from an earlier start, the pages show it as before while the computer is away.
- **A message goes to the outbox as soon as the connection is down** (`hostAnswers`). It shows as waiting, survives the end of the app, and goes out by itself.
- **A steer waits there too, and still steers.** `OutboxEntry.Steer` has it join the running turn when it goes out, where it used to be held out of sight for up to 15 seconds because the outbox knew only messages that wait for the end of the turn. It goes behind other steers of its session, not behind the messages for later. When the answer to a steer was lost and the daemon would deliver a repeated one twice (no `IdempotentSteer`), it goes back into the composer instead.
- **A message without an answer waits in sight after two seconds** (`OutboxState.hold`). A connection can be lost for up to 30 seconds before the app notices, as when the computer sleeps. The call goes on meanwhile and counts as the flush of its host, so nothing sends the message beside it, and what is written next goes behind it. Ending the call after two seconds and sending again from the outbox was rejected: a daemon that is only slow would get every message twice and have to tell them apart.
- **A waiting message shows once.** After a reconnect the conversation or the queue can have it before the outbox hears so. The composer then leaves it out (`OutboxState.arrived`).

## Alternatives considered

- **One banner over every page**: it leaves "No projects yet" standing below it, which is false.
- **Show a held steer from a list of its own**: a second store beside the outbox, which would not survive the end of the app and would need its own way to withdraw a message.
- **An error state in each page**: five screens would each draw the same thing, and the next one would forget it.

## Consequences

- Pull requests and the task board keep their own texts for a missing connection. Settings stay open, as the connection is set up there.
- The first message of a new session that is sent in the moment before the loss is noticed still waits for the call to end, and then goes to the outbox under the same ID: making a session with a worktree takes longer than the two seconds of `showDelay`, and "waiting to be sent" would be wrong for it. So does a steer to a daemon without `IdempotentSteer`.
- A steer that waited for long joins whatever turn runs when the computer is back, and starts one when none does.

## Verification

`TestPagesOfAnUnreachedComputerDoNotLookEmpty` opens each page without a daemon. `TestAMessageShowsAsWaitingAsSoonAsTheConnectionIsLost` sends after the client lost its daemon. `TestASteerOfADroppedConnection` and `TestASteerWhoseReplyWasLost` do so for steers.
