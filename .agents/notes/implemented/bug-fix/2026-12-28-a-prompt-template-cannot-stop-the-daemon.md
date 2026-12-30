# Agent Note: A prompt template cannot stop the daemon

Status: implemented

## Problem

Saved prompts are Handlebars templates that `packages/daemon/agents/prompts` renders with `github.com/aymerick/raymond`. In this library a block helper (`if`, `unless`, `with`, `each`, `equal`) writes the innermost block it stands in, also when it is called as a value. In `{{#if a}}{{if a}}{{/if}}` the inner helper therefore writes the block around it, which holds the helper again, until the stack is full. Go ends the process then, and no `recover` stops that. `{{#if a}}{{equal a a}}{{/if}}` does the same.

A helper in parentheses, `{{#if (if a)}}…{{/if}}`, writes its block once more for its value, so forty of them inside each other write the innermost text 2^40 times. `{{#each @root}}` inside itself multiplies in the same way.

The template need not be saved by the user. A prompt file of a checked-out repository can take the name of a built-in prompt such as `review`, and a client that may only read may render prompts.

## Decision

`checkTemplate` reads the parsed template and refuses a block helper that is called as a value inside a block, with the line and the way to write it. It runs before a template reaches `raymond.Parse`, for every caller of `Render`, and when a prompt is saved. A block helper in the head of a block stays allowed: `{{#if (equal kind "bug")}}` works and ends.

`repeatedChars` bounds how much text the parsed template could write beyond writing each part once, from the nesting, the number of values and their length. Above one million characters the template is refused. A rendered prompt has at most 10 000 characters, so a template that is any good stays far below.

## Alternatives considered

- **Allow only what the fast path renders** (`{{name}}`, `if` and `unless`): prompts that use `each`, `with`, `equal` or `lookup` would break.
- **Render in a process of its own, or with a time limit**: raymond cannot be stopped from outside, and a goroutine that recurses still ends the process.
- **Change the library**: its repository is archived and takes no changes, and so is the fork of it that was maintained longest.

## Consequences

- A template that called such a helper as a value inside a block, and rendered only because its condition was false, is refused now.
- Outside every block these helpers still write nothing, as before.

## Verification required

`TestATemplateThatNeverEnds` and `TestLibraryRefusesATemplateThatNeverEnds` end the test process without the check. `TestATemplateThatRepeats` does not finish without the bound. `TestAnyTemplateEnds` renders 4 000 random templates.
