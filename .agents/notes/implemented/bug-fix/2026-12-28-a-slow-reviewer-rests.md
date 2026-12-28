# Agent Note: A reviewer that is always late rests

Status: implemented

## Problem

In Auto mode a model reviews the requests that Kaji's own rules cannot decide. It has 10 seconds, and then the request goes to the user. Nothing remembered that it had been late, so with a slow model or a service that does not answer, every request reached the user 10 seconds late, and each one paid for a review nobody used.

## Decision

- After three late answers in a row the reviewer is not asked for 30 minutes. A request that comes meanwhile goes to the user at once, the way it does after a late answer: with the same card, and with the one notice of the session that the review is not available.
- The rest is only about asking the model. It allows nothing, and a request waits for the user however long nobody looks.
- Requests of the same moment meet the same outage, which counts once.
- After the rest one request asks again while others go to the user. An answer in time ends the count, another late one begins the next rest.
- An error that comes at once, such as a used-up quota, holds nobody up and does not count. Neither does a turn that ends while the reviewer thinks.
- Each choice of models counts for itself, so a change in the settings or another model of the session asks at once.

## Alternatives considered

- **A shorter limit**: it would also cut off models that answer after 6 seconds, which most small ones do under load.
- **Asking the user while the reviewer still thinks**: the card would vanish under the user's finger when the review allows the request.

## Consequences

- When a service recovers within the half hour, requests that the review would have allowed still come to the user until it is over. Restarting the daemon ends it.

## Verification

- `TestReviewerThatIsAlwaysLateRests` goes through the counts and the times with a clock of its own.
- `TestRequestsWaitForTheUserWhileTheReviewerRests` proves with real turns that each request waits and that the reviewer is not asked.
