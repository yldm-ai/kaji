# Agent Note: Addresses in code are links

Status: implemented

## Problem

An agent that starts a server names it in code: `localhost:5173` or `http://192.0.2.20:8788/`. Markdown makes links of addresses in plain text only, so this one had to be selected, copied and pasted into a browser, which on a phone takes several careful presses. For a connected computer it did not even work then, because its `localhost` is not the phone's, while Kaji can carry the connection there for any link.

## Decision

`chatview.LinkCode` puts a link around each piece of code that is wholly an address, before the Markdown is shown. `chatview.CodeAddress` says what counts: an address with its `http://` or `https://`, or this computer with a port (`localhost`, `*.localhost`, an address of the loopback network), which opens with `http://` before it. The link goes to exactly the address that is shown, and nothing opens without a press. `reading.Text` applies it in the views that take the presses of their links: the replies on the desktop and the phone and the quick answer. A press goes the way of every other link, so an address of a connected computer opens through its forward.

The places are found with goldmark, which Kaji uses already for pictures of conversations: its syntax tree has the exact position of code in text, and tells it from blocks of code and from code that is a link. A regular expression looks first whether the text has code that starts as an address does. Most replies have none and are not parsed a second time.

## Alternatives considered

- **A hook in NSGo's TextView**: it would save the second parsing, and it would be a second way to make links beside the one Markdown has. The text with a link in it is all that is needed.
- **Only regular expressions**: they find code inside blocks and inside links too, and a link in a link breaks both.
- **Also other hosts with a port (`192.168.1.20:3000`, `studio.local:8788`)**, as Alma does: an agent that names a server for other devices writes the whole address as a rule, and each kind of name more is one more way to take something for an address that is none.
- **Also plain names with a port**: `main.go:12` and `node:22` read the same.
- **Also addresses with a user before the host**: `http://example.com@evil.example/` leads to `evil.example`.
- **Also addresses a server listens on (`0.0.0.0:8080`)**: they say where a server listens and not where to go.
- **Also in Markdown files**: code in a file is an example as often as an address, and the file viewer shows a file as it is written.

## Consequences

An address in code is underlined as links are and keeps the look of code. Copying a reply still gives the text the agent wrote. Bots' conversations, plans and the texts of settings keep their code as it is, because their views do not know which computer it is about.

## Verification

`TestCodeAddress` and `TestLinkCode` hold the rule and the places, `TestTextOpensAddressesInCode` the views, and `TestKajiCodeInReplies` presses an address in a reply on the desktop and on the phone.
