# Agent Note: A bot gets into Feishu with a QR code

Status: implemented

## Problem

To let a bot answer in Feishu or Lark, one had to make an app in the developer console, switch on the bot, several permissions and an event there, publish a version, and copy the App ID and the secret into Kaji. Each missed step leaves a bot that connects and receives nothing.

## Decision

- The official Go SDK, which the daemon already uses, has a registration for this (`scene/registration`, the device flow of RFC 8628): it gives a page, the user confirms it in Feishu or Lark, and the service hands out the ID and secret of a new app. Kaji asks for the permissions and the event that its text for making an app by hand names, and fills in the name of the bot.
- The daemon runs the registration and saves the connector itself. The secret goes from the service into the store like one typed by hand, and is in no answer to a client, no log and no page.
- `bot.app_scan.start` gives the page and `bot.app_scan.finish` waits for the end or cancels. The scan does not depend on a client that waits: a phone leaves Kaji to confirm, may lose its connection there, and asks again when it is back. The end can be asked for during ten minutes.
- Only Feishu is offered. When an account of international Lark confirms the page, Lark makes the app but never hands out its ID and secret, and the scan stays unanswered ([larksuite/cli#2873](https://github.com/larksuite/cli/issues/2873), open since October 2026, and seen with a real account on 2026-12-29). For Lark the form leads to the developer console instead, and `--scan` says so. The page does not tell which account opened it, so a way to the form stays under the code: the app of a Lark account exists by then.
- What an app of Lark needs does not have to be clicked together: with the typed App ID the form leads to `page/launcher?clientID=…&addons=…`, the page `lark-cli` uses for apps that exist. It switches on the bot, the permissions and the event and publishes a version. It carries no `user_code`, so the fault above does not touch it; it was tried with a real Lark app on 2026-12-29, before the permission for reactions was added to the list (`FeishuAppScopes` in `packages/protocol/bot_app_page.go`).
- An app without a bot is a state of its own (`no_bot`, code 11205), with a button to that page. It is tried again every minute. An app whose ID or secret was refused is tried again too, after a minute and then after twice as long each time up to 15 minutes, because the refusal may only last until its owner has published it. The refused token of Telegram or Discord stays final: only another one helps.
- In an organization that approves apps, the connector is on before anybody can find the bot. One line says so beside the page's button, and in the connector until the first message arrives.
- Messages of Feishu and Lark carry only the ID of their sender. For a person who was not answered, Kaji asks once for the name, with the permission to read messages that files need too. In a group that takes a further permission, which Kaji does not ask for, so the ID stays there.
- The daemon still understands an answer from Lark and then saves a `lark` connector. Once Lark repairs its side, only the offer has to come back.
- A new code for a bot replaces the one shown before.
- A phone cannot scan its own screen, so the page can also be opened there.
- Whoever scanned the code may not ask the bot because of that. Who Can Ask decides as before.
- Both requests need the same right as saving a connector.

## Alternatives considered

- The `lark-cli` program, which others start for this: a download of another program that keeps the secret in a store of its own, for the same registration.
- The same page without an App ID, which should make a new app of Lark: nobody has tried it, and one would still copy the ID and secret by hand.
- Letting the user pick an existing app on the page: its messages may already go to another program, and one can still type its ID and secret.
- Sending the secret to the app, which then saves the connector: it would pass through a phone and a relay for nothing.

## Consequences

- No new dependency.
- The code of Feishu works for an hour, but Kaji waits for ten minutes and says so: the SDK reads `expire_in`, the service sends `expires_in`, and no option changes the time.
- The SDK asks with a client of its own that Kaji cannot replace. One request that fails while it waits ends the scan, and the user gets a new code. It also prints `tenant brand: feishu` to the daemon's standard output, which holds nothing private.
- Tested against a stand-in of the service. The real service gave a code for the page, but nobody has confirmed one with a Feishu account yet.
