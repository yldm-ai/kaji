# Agent Note: Files that a reply names

Status: implemented

## Problem

Below a reply stands a button for each file that it names as code. Only names of source files in Latin letters got one. A chart, a report, a table or a video that the agent just made had none, neither had `文档/说明.md`, `app/[id]/page.tsx` or `src/routes/+page.svelte`. A name that starts with "http", such as `http_client.go`, was taken for an address.

## Decision

- Every kind of file that Kaji shows counts: pictures, tables, web pages, Office documents, PDFs, videos, sounds and archives. The lists are those the viewers use, so a new viewer brings its buttons along.
- Letters of all languages count, and the names of folders that web frameworks use: "@", "+", "(" and "[" at the start of a folder or file.
- These names count only between a backtick that opens a piece of code and the one that closes it. The search also looks between two pieces of code, so that it goes on after a backtick without a partner, and Chinese or Japanese text has no spaces that tell it from a name.
- An address needs no check of its own: a name has no ":" but the one before its line.

## Alternatives considered

- Names with spaces: `go run cmd/main.go` cannot be told from a name, and most full paths with spaces are outside the workspace, where a file does not open.
- Asking the computer which names are files: a question for each reply, also for the old ones that scroll by, and none while the computer is out of reach.

## Consequences

- A reply that names many files has more buttons below it than before.
- A name with a space in it still gets none, since nothing tells it from a command.
- A button does not know whether its file is still there.

## Verification

- `TestNamedFilesOfAllKindsAreFound` has the names of each kind and what is no name.
- The scenario `FileReferences` opens a table in a folder with a Chinese name from its button.
