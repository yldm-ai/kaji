# Agent Note: The terminal chat comes back

Status: implemented

## Problem

`kaji attach` over SSH, a tailnet or a laptop that slept ended with an error as soon as its connection broke. The person had to start it again, got the last sixty rows a second time and lost what stood in the message box.

## Decision

- **The chat stays open and connects again by itself**, first after half a second and then up to every fifteen. The status line says so, and the reason of the last failed try stands above the message box. It gives up only when the host answers that the session is gone or that it no longer speaks the same protocol.
- **It asks for the rows after the last one it knows**, or from the first one that was still being written, and also for those that were taken back. What was finished before is not printed again, an open row goes on with its whole text, and one that was taken back disappears. After a long absence it prints the last sixty rows and names `kaji logs` for the others, as at the start.
- **Without a connection nothing is sent.** Text can be written and stays in its box. An open permission or question closes and opens again when the session still waits for it, so nothing is answered that somebody else settled in the meantime.
- **A message whose answer was lost keeps its ID** when it is sent again unchanged. The host takes an ID once, so the session does not get the message twice.
- **A question shows exactly what is decided.** Characters that a terminal would act on or not show are written out as `<U+202E>`, as `kaji permit ls` does, also in the choices. A title and a choice stay on one line each, so no line break draws a choice that is not there. A tool with neither command nor file shows the input it is given below the agent's description, and `kaji permit ls --json` has the input too.
- **Every connection is dialed as the command was**, with the same flags for host, home and connected computer. Waiting grows with `github.com/cenkalti/backoff/v5` (MIT), which the daemon uses already.

## Alternatives considered

- **Restoring the subscription inside the client**: the chat also listens to sessions that begin under it and has to join two readings of the timeline anyway; a fresh connection has no state of the old one to clean up.
- **Sending waiting messages by itself after coming back**: the session may have gone on for hours, and the message may no longer fit.
- **The same for `--plain`, `--json` and `kaji logs --follow`**: scripts read the end of the command as the end of the connection and start it again themselves.

## Consequences

- The chat never ends because of the network. Ctrl+C leaves it.
- A turn that ended in the meantime shows its rows, but not how long it took.

## Verification

`TestChatShowsWhatIsAllowed` and `TestVisible` for the questions. `chat_connection_test.go`: rows once and in order after a lost connection, the end of a long absence, a question that closes, a message sent again under its ID, a session that is gone, and the dialing against a real daemon.
