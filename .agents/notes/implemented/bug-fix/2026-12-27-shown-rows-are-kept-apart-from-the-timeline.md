# Agent Note: Shown rows are kept apart from the timeline

Status: implemented

## Problem

Several performance changes gave readers a view of shared or reused memory where each had its own copy before. Two such changes can be right alone and wrong together, and five places were:

- A stream event changes the row of a tool call in place in the timeline, and a group of tool calls became a view of the timeline's rows. A list compares the value it showed last with the new one, and both were the same memory, so nothing looked changed. The last call of a group stayed "Running", and its output stood still, until the next call or the end of the turn. The phone's line of work, its list of steps and its page of output had the same fault.
- `state` keeps an index per list of sessions, workspaces and others, found by the address of the list. The address was kept as a number, so the garbage collector could free the list and place a new one at the same address. The index of the old list then answered for the new one: a session was not found, and was added a second time.
- The Live Activity takes the time of a session's last word from the list being a new one. Since a session is updated within its list, an update no longer counted as word from the computer.
- The daemon took the body of a webhook request back into a pool when `http.Client.Do` returned. After an error the transport may still read it, so the next event could be written into a request that was being sent.
- An agent profile keeps the models of its provider under its own name, found by the address of the provider's list, again as a number. A profile could go on listing models the provider no longer had.

## Decision

- What is shown holds its own copy of the rows it groups. The timeline goes on changing rows in place.
- An index keeps the pointer to its list and not the number, so the list stays alive as long as its index, and no other list can have its address.
- The Live Activity also compares the number of the last update.
- The body of a webhook request is made for that request.

## Alternatives considered

- **The timeline copies its rows on each stream event**: it holds thousands of rows, and a stream brings many events a second. A group holds a few.
- **Lists that compare a version of the row**: every kind of row and each list would have to carry it, and one that is forgotten fails in the same silent way.
- **Pooled bodies with a wrapper that gives them back on `Close`**: the transport may close the body and still hold it, and a webhook is sent seldom enough for its memory not to matter.

## Consequences

- A row given to a view must not alias the timeline. A list that takes rows from `chatview` gets copies; one that takes them from the timeline itself makes its own.
- An address is only good for telling lists apart while something holds the list.
