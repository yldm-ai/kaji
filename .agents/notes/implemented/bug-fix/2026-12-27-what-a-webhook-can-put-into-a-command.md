# Agent Note: Values of a workflow stay values in the shell

Status: implemented

## Problem

A shell step of a workflow put its `{{variables}}` into the text of the command. Such a value can come from outside: from a webhook, whose signature proves who sent it and not who wrote the words in it, or from what an earlier step printed. The shell then read the value as part of the command.

The GitHub and Linear connectors of a bot also had no memory of what they were given, so a delivery that arrived twice started the same prompt twice. Slack messages and the webhooks of schedules and workflows were already taken once.

## Decision

The command of a shell step names an environment variable where a template stands, and the environment holds the value. Kaji reads the command with a parser of the shell language to find how each template is quoted, so saved workflows keep working: a value in single or double quotes is one piece of text as before, one without quotes is split into words as before, except for a value of a webhook, which stays one argument. In a calculation, where a shell evaluates what a variable holds, only a whole number is taken. In a here-document with a quoted end word nothing is expanded, so the value is written into the text, and refused when it holds the line that ends it. A template in the place of a name stops the step with an error.

A command may hand its arguments to another program that reads them as code. For that case the fields of a webhook keep only letters, digits, spaces and `. _ / @ : # + = , [ ] -`, and no word in them begins with a sign that commands read as an option. The framed block in `{{webhook}}` is treated in the same way. Prompts of schedules, which pass no shell, keep the values as before.

A connector remembers a GitHub or Linear event for a day, by the sender's delivery id and by the hash of the body, since only the body is signed. An event the bot could not take, for example because it is paused, is forgotten, and the sender's retry counts.

The other places that run a command of the user were looked at as well. The gate of a schedule, the setup and scripts of a workspace and the hooks of plugins get values through the environment or standard input. The title and text of an issue that a board follows only become a prompt, and what an outsider wrote waits for the user.

## Alternatives considered

- **Quote each value for the shell and keep it in the text**: people already write their own quotes around a template, and quotes inside quotes would break their workflows.
- **Ask people to use environment variables themselves**: every saved workflow would stay as it is.
- **Refuse a delivery with such characters**: a display name with an apostrophe is nothing to refuse work for.
- **Remember the bodies sent to a connector of the plain webhook kind as well**: its senders have no id, and two equal bodies there can be two real events.

## Consequences

A variable that holds a command with its own quotes, pipes or redirections no longer works as a command; its words do. A sender named O'Brien arrives in a workflow as OBrien, and an address loses its query. Pressing Redeliver in GitHub within a day after the bot took the event does nothing.

## Verification required

`TestShellNeverRunsAValue` puts difficult values into every kind of place in a command and runs it with the shells of the computer. `TestShellStepsTakeValuesAsValues` runs workflows of both forms, `TestWorkflowWebhookTrigger` delivers to one, and `TestSignedEventWakesTheBotOnce` delivers GitHub and Linear events again, also after a pause.
