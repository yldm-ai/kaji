# Agent Note: Previews keep code blocks, file patterns and names

Status: implemented

## Problem

`protocol.PlainMarkdown` makes the one-line previews of messages. It took the fences off a code block and then read the code as Markdown, so `w*h*d` became `whd`, and comments, quotes and links in code lost their marks. In a sentence it took any two stars for emphasis: "src/a*.go and lib/b*.go" lost both, and `__init__.py` became `init.py`.

## Decision

- **Fenced code is left out of all passes.** The text around the blocks is stripped part by part, and the code is copied, so no mark reaches across a block. Fences pair as in CommonMark: the closing one has the same character, is at least as long and has nothing behind it. A block without an end lasts until the end of the text.
- **A fence without a language that nothing closes is only dropped**, and what follows it stays Markdown. Such a text usually begins in the middle of a block. CommonMark would take the rest for code.
- **Stars follow the flanking rules of CommonMark**, with two differences. Only ASCII punctuation counts, and a Chinese or Japanese word next to the marks never keeps them from being emphasis, since these languages put no space there: `这是**“重点”**内容` is bold.
- **Patterns and names win where CommonMark sees emphasis**: a single star next to a slash or before an extension (`src/*.go`, `*.go,*.md`), two stars around a path (`**/dist/**`), and underscores that a path, a call or an extension goes on from (`__init__.py`, `__init__()`, `src/__tests__`). In messages of agents these are far more common than italics in such a place.

## Alternatives considered

- **Use goldmark**, which the daemon has for chat services: the function runs for every message in every list, also in the clients, and has to stay a pass over one buffer. goldmark would also take the marks from `src/*.go`.
- **Replace the marks in fenced code with other bytes**, as is done for code spans: each pass at the beginning of a line has marks of its own, digits among them.
- **The flanking rules alone**: `src/*.go and lib/*.go` is emphasis by them.

## Consequences

`w*h*d` outside of code still becomes `whd`, and `"__main__"` in quotes becomes `"main"`, as Markdown shows them. Emphasis that has a pattern in it, as in `**src/*.go**`, keeps its marks. A code block in a quote is read as one code span.

## Verification required

`TestPlainMarkdownKeepsPatternsAndDottedNames`, `TestPlainMarkdownKeepsFencedCode`, `TestPlainMarkdownKeepsNamesAndCode`, `TestPlainMarkdownParityWithRegex`, `BenchmarkPlainMarkdown_Rich`.
