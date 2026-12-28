# Agent Note: the web and questions for Kaji's own agent

Status: implemented

## Problem

Kaji's own agent had a shell and the MCP servers. To read a page it had to call `curl` and wade through HTML, it could not search, and it could only end its turn with a question, without the card the other agents get.

## Decision

- Three tools run in Kaji and not in the shell: `web_fetch`, `web_search` and `ask_user`. The library hands their calls to the application (`builtin.Driver.Tools`). In a conversation they carry the names the other agents use, so rows, permission cards and rules work as they are.
- **Fetching** takes http and https only, at most 5 MB and 30 seconds, and turns a page into Markdown. It asks for permission as a command does.
- **Pages of the host and its local network are refused** until the user allows them in Provider settings. The address is checked as the connection is made, so a name that changes its address and a redirect are both caught. The computer's own addresses and the networks of its interfaces count as local even when they are public, as a server's are, and those of a home with IPv6. With local pages allowed, only the address the agent names leads to one: once a request went to the internet, no redirect leads back inside. Link-local addresses and `fd00:ec2::/32`, where a cloud machine hands out its credentials, stay refused. A redirect does not tell the next server the address before. Names such as `router.lan` are refused before any lookup. Behind a proxy that connects itself, the name is looked up and checked before.
- **Searching** needs a service the user sets up: Brave Search, Tavily or a SearXNG of their own. Without one the tool is not offered and nothing goes anywhere. Its key is kept as the model key is: it never comes back to a client, commands do not see it, and another service does not get it.
- What a page or a search returns stands in tags whose name the page cannot know, introduced as untrusted information. Errors repeat no words of the server outside of such tags.
- What the agent may do on the web is read from the user's settings and not from a session's options, as another agent can start a session.

## Alternatives considered

- **A question to the user for every local page**: in auto mode a model answers it, and a session with nobody to ask would need the setting anyway.
- **Fetching through the browser panel**: it shows the user's signed-in pages, needs a window, and is there as `browser_*` for pages that only a browser can show.
- **A search engine without a key, read from its result pages**: against the terms of those that matter.

## Consequences

The agent can still reach the local network with a command such as `curl`, which it has to ask for like any other. Proxies that take a computer's whole traffic answer every name with an address of 198.18.0.0/15; that range is let through for names, except the computer's own address in it, and such a proxy decides where the request goes. Behind an HTTP proxy, a name whose lookup fails here is let through, as in a company's network only the proxy may be able to look it up. If such a proxy runs on this computer, a name made for it can lead into the local network. On a network that reaches IPv4 only over NAT64, an address of 64:ff9b::/96 counts as the IPv4 address at its end, so sites without IPv6 can be read and the local network stays closed. A network that translates at a prefix of its own cannot be told from any other with IPv6; there its translator decides whether an address leads inside. Pages that build themselves with scripts hold no text here.

New modules in `packages/daemon`: `code.dny.dev/ssrf` for the address check, `codeberg.org/readeck/go-readability/v2` for the main text of an article, `github.com/JohannesKaufmann/html-to-markdown/v2` for Markdown.

## Verification required

`TestKajiReadsPages`, `TestKajiKeepsOffLocalPages`, `TestKajiLeavesLocalPagesToTheirAddress`, `TestKajiSearchesWithTheUsersService`, `TestKajiOffersTheToolsItCanRun`, `TestKajiAgentAsksBeforeItFetches`, `TestKajiAgentAsksTheUser`, `TestAnotherSearchServiceGetsNoKey`, `TestCLIAddsAnotherModelService`, `TestKajiAgentSetup`.
