# Agent Note: Trust a certificate until Kaji quits

Status: implemented

## Problem

A server at home, a router or a development server over HTTPS often signs its certificate itself. The browser pane then said only that the page could not be loaded, and there was no way on.

## Decision

- When the certificate is what kept a page from loading, the notice over the tab names the host, shows the SHA-256 fingerprint and has a button to trust it and load the page.
- Every tab of the same browser profile takes exactly this certificate from exactly this host until Kaji quits, and the button says so. A tab in another profile asks again. Another certificate at the host is refused and shown again. Linux does neither: WebKit there takes any certificate of the host from then on, in every profile. Nothing is saved, so there is no list of exceptions to look after.
- NSGo gives the certificate in `WebError.Certificate` and takes it with `Ref.TrustCertificate` ([nsgo#6794](https://github.com/nsgo-dev/nsgo/issues/6794)), on macOS, iOS, Windows and Linux. Android has no button.
- An agent that opens such a page still gets the failure. The decision is the user's, in the notice.

## Alternatives considered

- A setting that accepts every certificate of local addresses: a wrong certificate at a known address is just what the warning is for.
- Trust it in one tab only, which the button first promised: the web engines keep the decision for the whole browser profile. WebKit gives another tab a connection that the first one opened, or takes the certificate without asking, so the second tab opened the page and the promise was wrong ([nsgo#7351](https://github.com/nsgo-dev/nsgo/issues/7351)).
- Remember the certificate: a decision made in a hurry would hold for good, and Keychain Access or `mkcert` are the places for a lasting one.

## Verification

- `TestARefusedCertificateShowsItsHostAndFingerprint` and `TestAPageWithACertificateNobodyTrustsAsks`, which also checks that the whole fingerprint is on screen.
- NSGo's `TestWebViewTrustsOneCertificate` and `TestWebViewsShareATrustedCertificate` load real pages over TLS on the desktops.
- The real app on macOS with a self-signed server: the fingerprint is the one `openssl` prints, a second tab opens the page without a notice, and a new certificate at the same address asks again.

## Consequences

- Somebody who presses the button without comparing the fingerprint trusts whoever answers. The fingerprint and the host are on screen for that, and the trust ends when Kaji quits.
- Android still shows only that the page did not load.
