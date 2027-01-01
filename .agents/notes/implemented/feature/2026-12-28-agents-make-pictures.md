# Agent Note: pictures made by a service of the user

Status: implemented

## Problem

A session could show pictures but not make them. Only Codex brings a tool for that, for its own accounts. An agent asked for an icon or an illustration drew an SVG, or wrote a script that called some service with a key it had to be given in the conversation.

## Decision

- `make_picture` is a tool of Kaji, so every agent that gets Kaji's tools has it. With `images` it edits or combines pictures.
- **Off until the user sets up a service** in Settings > Session tools or with `kaji daemon pictures`: its address and a model. Without both the tool is not offered, and nothing goes anywhere.
- The service must speak the **Images API of OpenAI**, which OpenAI, many other services and programs on the user's own computers do. The request is made with OpenAI's Go library. It is not created with `openai.NewClient`, as that takes keys and addresses from the environment of the daemon.
- **The key** is sealed by the daemon together with the server it belongs to. No client gets it back, it is hidden in outputs, and another server never gets it: changing the server drops the key. A redirect to another address ends the request.
- **Files**: the tool reads and writes inside the working directory of the session only, also through links. A file to edit must really be a picture, so the tool cannot send other files. Whether the target is free is checked before the service is asked, so that nobody pays for a picture that has no place. The ending of the file follows the format that came back.
- The service is asked **once** for each call, without the library's repeats, since each request may cost money.
- The agent gets a copy of at most 1024 points a side, which every model takes and which the conversation shows. The file keeps its size.
- Codex gives up on a tool after a minute, which is too short for a large picture. Kaji's own server now has five and a half minutes there.

## Alternatives considered

- **The community library go-openai**: it has no dependencies, but it edits a single picture and always sends an empty size and format, which services refuse.
- **Version 4 of OpenAI's library**: it sends a key over plain HTTP to no address by default, and with its option `WithUnsafeAllowHTTP` only to the computer itself. A service on the local network that has a key and no certificate would stop working, so Kaji stays on version 3.
- **An interface for each service**: the common API covers most of them, and one that only has its own is reached through a gateway the user runs.
- **Loading the picture from an address the service answers with**: Kaji asks for the picture itself. An address would be one more server that the user did not name.

## Consequences

- What a picture costs is not known: the API does not tell. It is not part of a session's cost, and limits on cost do not count it. The tool's description says so to the agent, and each agent's own permission mode decides whether a call asks the user.
- A session that runs already gets the tool when its agent starts again.
- The tool belongs to the tool group "Visual replies" and is off with it.

## Verification required

- `packages/daemon/agents/mcp/tools_pictures_test.go`: with a service in the test, what is asked, what is written, what is refused before anything is sent, and errors without the key.
- `packages/daemon/media/picturemaker/service_test.go`: plain HTTP on this computer and for addresses of a local network, with a key and without one, redirects, and an answer above the limit.
- `packages/daemon/server/picture_service_test.go`: where the key is and who gets it.
- `TestKajiPictureService`: the settings.
- Not tried: a real service, as that needs an account and costs money.
