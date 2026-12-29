# Agent Note: Trust a certificate for one tab

Status: proposed

## Problem

A server at home, a router or a development server over HTTPS often signs its certificate itself. The browser pane then says only that the page could not be loaded, and there is no way on.

Kaji had the button below until it went to NSGo's release 0.8.0, which has no `WebError.Certificate` and no `Ref.TrustCertificate`; [the note on that](../../implemented/simplification/2026-12-29-nsgo-by-release.md) says why. Both are in the nightlies after 0.8.0.

## Proposal

- When the certificate is what kept a page from loading, the notice over the tab names the host, shows the SHA-256 fingerprint and has a button to trust it and load the page.
- The tab takes exactly this certificate from exactly this host, and at most until it is closed: switching it to another profile or to the phone view makes a new web view, which asks again. Another certificate at the host is refused and shown again. Nothing is saved, so there is no list of exceptions to look after. On Linux WebKit keeps it for all tabs of the same browser profile until Kaji quits.
- NSGo gives the certificate in `WebError.Certificate` and takes it with `Ref.TrustCertificate` ([nsgo#6794](https://github.com/nsgo-dev/nsgo/issues/6794)), on macOS, iOS, Windows and Linux. Android has no button.
- An agent that opens such a page still gets the failure. The decision is the user's, in the notice.

## Alternatives considered

- A setting that accepts every certificate of local addresses: a wrong certificate at a known address is just what the warning is for.
- Remember the certificate: a decision made in a hurry would hold for good, and Keychain Access or `mkcert` are the places for a lasting one.

## Acceptance criteria

- The first NSGo release with both is required, and the commit that removed the feature is reverted, with its tests `TestARefusedCertificateShowsItsHostAndFingerprint` and `TestAPageWithACertificateNobodyTrustsAsks`.

## Risks

- Somebody who presses the button without comparing the fingerprint trusts whoever answers. The fingerprint and the host are on screen for that, and the trust ends with the tab.
- Android still shows only that the page did not load.
