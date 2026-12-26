# Agent Note: Credentials stay with their server

Status: implemented

## Problem

A redirect or an address that a server names itself can lead a request to another host. Kaji sent some credentials along: the token of a connected computer in the check whether it is online, the password of a daemon in the greeting after its address had led elsewhere, and the headers of an MCP server of type `sse` to the address that server names for messages.

A server that a command starts often runs beside or below that command, as with a wrapper script or a package runner. Ending the connection to such an MCP server ended the command only, so a test could leave a process running.

## Decision

`protocol.SameServer` says which address a credential is for: the saved host, encrypted if the saved address is. Connections to a daemon and the requests to connected computers follow a redirect only there (`client.SameServerOnly`) and otherwise fail with an error that names the new address. The headers of an MCP server go only there; its messages still go where it says.

An MCP server of type `stdio` gets its own process group, and the group ends with the connection. The command still has the time of the protocol to end by itself first.

The other clients with a key were read. The list of models and Ollama follow no redirect, and neither do event webhooks and the test of a webhook. Speech, usage, GitHub and the cloud providers use the standard `Authorization` header, which the HTTP library drops for another host. The MCP library refuses a redirect to another host by itself. The Kaji agent's own client is part of nsgo-agio and is repaired there (nsgo-dev/nsgo-agio#69).

## Alternatives considered

- **Follow no redirect at all**: a proxy in front of a daemon often leads from http to https.
- **Follow to another host and leave the password out**: the daemon there would only refuse the connection, with a reason that explains nothing.

## Consequences

A daemon or a computer that moved and left a redirect has to be saved at its new address.

## Verification required

`TestPasswordStaysWithTheSavedServer`, `TestSameServerIsFollowed`, `TestHostTokenStaysWithItsHost`, `TestMCPCredentialsStayWithTheirServer` and `TestMCPServerLeavesNoProcessBehind`.
