# Agent Note: The user takes a page over and approves payments

Status: implemented

## Problem

A session could drive every page of the browser, also one the user is signed in to ([profiles](2026-12-26-browser-profiles-keep-sign-ins-apart.md) keep the sign-ins). It had no way to leave a password, a one-time code or a CAPTCHA to the user, the user had no way to keep it off a page, and nothing stood between a session and the button that buys.

## Decision

- **A tab is held until the user decides** (`BrowserHold`): because they took it over, because a session gave it to them (`browser_hand_over`), or because a step would pay. A bar over the page says which, and the small view and a notification lead there.
- **The app enforces it**, in `handleAutomation` and again in `guard`, right before a command acts. The app has the page and the user; the daemon and the session only hear the answer.
- **While the user is at a page, nothing reads it either.** It can show a password or a card. The result of a command that was running when the user took over is dropped.
- **The app finds payments itself.** `PaymentScript` collects what a click, a key, a drag or a script would press, and `PaymentOf` judges it: words that pay in several languages, words that finish something at a checkout or beside card fields, and frames of payment services. The session is not asked whether it is about to pay.
- **On a page that takes payments every `browser_evaluate` is asked about**, since a script can press everything.
- **An approval is for one step**: the same session, tab, address, command, button and amount, once, within five minutes. Anything else asks again. While a payment waits, commands that would change the page are refused.
- **A held step fails at once** with `browser_approval_required`, and the session repeats it after `browser_wait_for_user`. Each wait ends after 45 seconds and is called again, as some agents give up on a tool after a minute.
- **The user's own servers are left out** unless the frame of a payment service shows, since sessions test shops there.
- If the page does not answer the check, the command does not run.

## Alternatives considered

- **Let the session say when it pays**: simple and exact when it does, but a session that errs, or follows a text in the page, pays without asking.
- **Hold the click open until the user answers**: one call fewer for the session. The broker and agents give up earlier than a user answers, and the click could then happen after the session was told that it failed.
- **The daemon's permission requests**: they already reach phones and the inbox. The daemon sees `@e3`, not a button or a price, and agents that run without asking would skip them.
- **An approval for a site or a session**: fewer questions, but the next price is not the one the user saw.

## Consequences

- A label that sounds like a payment and is none costs the user a press.
- This guards against mistakes, not against a session that sets out to deceive: a script on a page without a sign of payments can call a shop's server, and a button with a harmless name on a page that looks like no checkout passes. Buttons inside a payment service's frame are known only as that frame.
- A session whose turn has ended does not start again when the user gives the tab back.
- Holds and approvals are gone after a restart of the app. A payment then asks again.

## Verification

- `TestPaymentOf` in `apps/kaji/internal/browserauto`, `TestTakenOverTabIsTheUsers` and `TestPaymentNeedsAnApprovalOfItsOwn` in `apps/kaji/internal/state`.
- The scenario `TestKajiBrowserControl` goes through the daemon and the bar over the page.
