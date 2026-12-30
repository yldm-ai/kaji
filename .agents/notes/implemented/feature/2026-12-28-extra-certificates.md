# Agent Note: Extra certificates for company networks

Status: implemented

## Problem

Many company proxies open encrypted connections and sign them again with a certificate of the company. Kaji could name the proxy, but not that certificate, so agents behind it failed with certificate errors unless the daemon was started from a shell with the right variables. The kinds of program an agent runs each read another variable.

## Decision

- `proxy.ca_file` in config.yaml, and Settings > Daemon, name a PEM file on the host. It counts without a proxy as well, since some networks inspect connections without one.
- `packages/daemon/internal/proxyenv` puts the variables over the daemon's environment, like those of the proxy. `NODE_EXTRA_CA_CERTS` names the file itself, because Node adds it to its own certificates. OpenSSL, Go, curl, Python's requests and git take a file in place of the system's certificates, so `SSL_CERT_FILE`, `CURL_CA_BUNDLE`, `REQUESTS_CA_BUNDLE` and `GIT_SSL_CAINFO` name `trusted-certificates.pem` in the daemon's home, which holds the system's and the extra ones. Windows keeps no such file of its own; there `CODEX_CA_CERTIFICATE` is set for Codex, which adds it as well, and the other programs go on asking Windows.
- **Settings copies the certificates** into `own-certificates.pem` in the daemon's home and sets that path. Programs read the file whenever they start, and a file in a project could be changed by an agent that may write nothing outside of it. A path in config.yaml is used as it is, because whoever writes there can change everything.
- Only certificates are copied from the file. A key next to them stays where it is.
- A file without a certificate is refused when it is set. One that disappears later does not keep other settings from being saved.
- What starts afterwards follows a change at once, and an idle session's worker is replaced before its next turn. The daemon's own requests follow after a restart, and the row says so while that is the case (`ProxyConfig.CAPending`).

## Alternatives considered

- **Changing the certificates of the daemon's transport while it runs**: Go reads them without a lock when it opens a connection, so it would be a data race. Checking certificates with code of our own would avoid that, at the price of a security check that Kaji would have to keep right.
- **Turning the check of certificates off for a host**: everybody on the way could then read and change what agents send.
- **Pasting the certificate into the app**: companies hand it out as a file that their tools keep up to date, and other programs need a file anyway.

## Consequences

- When a company replaces its certificates, the user chooses the file again. A path written into config.yaml follows the file.
- On macOS, programs that read one of the four variables no longer see certificates that are only in the keychain. All of a company's certificates belong in the file.
- The bundle is written when the setting is read. Certificates that the system gains later are in it from the daemon's next start on.
- An older app or daemon does not know the setting: the app shows the row only when the daemon announces `ownCertificates`, and a config from an older app leaves the file as it is.

## Verification

- `TestTrust` in `packages/daemon/internal/proxyenv` covers the variables, the bundle, files that are refused and a server whose certificate only the file has. `TestOwnCertificates` in `packages/daemon/server` covers the setting, an older client and the copy, a chosen file that changes afterwards and one that is gone.
- The scenario `TestKajiAcceptSettings` enters a file and sees the row name the restart.
