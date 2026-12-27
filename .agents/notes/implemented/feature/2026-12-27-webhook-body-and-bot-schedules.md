# Agent Note: The request body for webhook schedules, and schedules for every bot

Status: implemented

## Problem

A schedule started by a webhook gave its session only the flat metadata of the delivery: event, repository, number, sender. A sender of its own, a form or an alert, has none of these, so the agent learned that something came in but not what. GitHub's default content type sends the JSON inside a form, so the action was missing too and a filter such as `pull_request.opened` never matched.

Only a bot made from a template had schedules. The schedule form could neither choose a bot nor show that a schedule belonged to one, and a schedule whose bot was deleted failed at every fire for ever.

## Decision

`{{payload}}` in the prompt of a schedule with a webhook is the request body, `{{payload.issue.title}}` or `{{payload.commits[0].message}}` one field of it. The values are read when the delivery arrives and wait with the event in its queue, so they survive a restart. The body itself is not kept, and `SaveScheduleRun` leaves the values out, so neither the history nor a client gets them. At most 16,000 bytes of a whole body and 2,000 of a field reach the prompt, without control characters and with credentials redacted, each inside the event's tag with its random name, which the prompt introduces as data and not as instructions. A run by hand or by the clock says that there is no payload.

A form with the single field `payload` that holds JSON is read as that JSON, after its signature was checked against the bytes that came.

The target of a schedule can be a bot, in the form and with `kaji schedule create --bot`. The daemon checks the bot when the schedule is made and completes the schedule when the bot is gone, as it does for a deleted session or folder.

## Alternatives considered

Always adding the whole body to the prompt was rejected: most GitHub bodies are tens of kilobytes that the agent does not need, and text by strangers should reach a prompt only when its owner asks for it. A name such as `(see payload.issue.title below)` in the place of a value would keep strangers' text out of the sentence, but the tag does that already and the prompt stays readable. Placeholders for workflows were left out, because their variables also reach shell steps.

## Consequences

An older daemon ignores the new field of a queued event and sends the placeholder as it is written, so the app names it only when the daemon says that it knows it (`ServerFeatures.WebhookPayload`). An older app shows a bot's schedule as before.

## Verification

`webhook_body_test.go` covers paths, limits, redaction, forms, the framing of hostile text, the way of a delivery to its session, the history that keeps no values, and schedules of a bot whose bot is deleted.
