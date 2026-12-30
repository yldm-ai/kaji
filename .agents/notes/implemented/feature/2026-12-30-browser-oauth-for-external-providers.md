# Agent Note: Browser OAuth login for Cloudflare, GitHub, Google, and Linear with daemon-sealed tokens

Status: implemented

## Problem

In Kaji's phone settings, signing in to Cloudflare required generating an API token in a separate browser dashboard, selecting permission scopes by hand, and pasting the raw secret into a mobile text field. That flow is abstract and error-prone on a phone, and leaves no unified way to connect other external services (GitHub, Google, Linear) from mobile settings. Meanwhile, keeping raw API tokens on phones weakens credential isolation compared to sealing credentials inside the paired computer's encrypted secret store.

This partly supersedes the token-storage and sign-in choice in [the Cloudflare console](2026-12-26-cloudflare-console.md) and connects alongside [GitHub project import](2026-12-26-daemon-imports-projects-from-github.md).

## Decision

External provider sign-in uses OAuth 2.0 with PKCE (`S256`) driven by the daemon (`packages/daemon/system/providerauth`) over a dedicated RPC family (`provider_auth.*` in `packages/protocol/provider_oauth.go`), with raw API token paste kept only as a collapsed Advanced fallback.

- **Tap Connect -> system browser -> deep-link callback -> daemon-sealed token**:
  - `provider_auth.start` validates `redirect_uri` against an explicit allowlist (`kaji://oauth/callback`, `paseo://oauth/callback`, or loopback `http://127.0.0.1|localhost|::1:<port>/(oauth/)?callback`), generates a single-use cryptographic `state` (10-minute TTL, constant-time verified) and PKCE verifier (`S256`), and returns the authorization URL.
  - The app opens the URL in the system browser (`Scope.OpenURL`). When the provider redirects to `kaji://oauth/callback?...`, `approot` intercepts the callback before `Cloudflare.Leave(...)` so the active sign-in page stays open and hands `provider`, `state`, and `code` to `provider_auth.complete`.
  - The daemon exchanges the authorization code for tokens, verifies the signed-in account identity, encrypts and stores the credential bundle in its internal secret store (`d.secrets.GetInternal` / `SetInternal` / `DeleteInternal`), masks every token in daemon logs/output via `d.secrets.Mask`, and broadcasts `provider_auth.changed` with sanitized status metadata only (never raw tokens).
- **Daemon proxy for Cloudflare console**:
  - `provider_auth.proxy` forwards scoped Cloudflare API calls (`GET`, `POST`, `PUT`, `PATCH`, `DELETE`) on behalf of connected clients using the daemon-sealed token (with automatic refresh-token rotation when expired).
  - The proxy rejects non-relative paths, `..` traversal, protocol-relative paths, host/header overrides (never allowing callers to pass `Authorization` or `Cookie`), and enforces an 8 MiB response limit.
  - `apps/internal/state/cloudflare.go` wires `session.Config.HTTPClient` to `ProviderAuthState.CloudflareProxyClient()` whenever a daemon-stored Cloudflare credential is active, so `nsgo-cloudflare`'s `console.View` runs on phones without ever holding a raw token on the device. Standalone `cftest` tests passing `CloudflareHTTP` keep their existing direct path.
- **Unified across Cloudflare, GitHub, Google, and Linear**:
  - `provider_auth.list` reports live status across all four providers, integrating with existing GitHub import (`d.imports.github`) and Google Workspace (`googlework`) accounts when already signed in, and feeding `d.git.GitHubToken` and `d.git.LinearToken` on the daemon.
  - Pending OAuth flows report to the daemon update gate (`update_gate.go`) so auto-restarts wait while a browser sign-in is in flight.
- **Collapsed Advanced fallback & Liquid Glass phone UI**:
  - `apps/internal/ui/providerauth` provides `AccountsListView` and `ConnectView` with plain-language copy (`en`, `zh-Hans`, `ja`), a floating Liquid Glass back pill header, opaque rounded cards (no glass-on-glass), a primary one-tap browser connect button, calm waiting-for-browser and connected states, and a separate `"Advanced: Use an API token"` disclosure card collapsed by default.
  - Phone Settings (`apps/internal/ui/phone/preferences/settings.go`) and Settings > Integrations (`apps/internal/ui/screens/settings_ext.go`) expose Connected Accounts and live status summaries.

## Alternatives considered

- **Keep Cloudflare API tokens only in the phone's local keychain and rely on manual token paste**: preserves the original single-device trust boundary described in [the Cloudflare console](2026-12-26-cloudflare-console.md), avoiding daemon proxy logic. Rejected because generating and pasting scoped API tokens on a phone proved unusable in practice, and browser OAuth requires exchanging and refreshing tokens securely without exposing secrets on the phone or duplicating credentials per device.
- **Run OAuth token exchange directly on the phone client**: avoids new daemon RPCs and lets the phone talk straight to provider APIs. Rejected because the phone would store raw access and refresh tokens locally, the paired computer's agents and git/issue integrations could not use the connection, and client-side token refresh would diverge across paired devices.
- **Show API token paste inline alongside the Connect button**: requires one fewer tap for users who prefer manual tokens. Rejected because presenting a raw token box on the default phone screen reintroduces jargon and visual clutter for the common case; keeping it collapsed inside an Advanced card preserves fallback access without overwhelming phone users.

## Consequences

- **Benefits**:
  - Phone users sign in to Cloudflare, GitHub, Google, and Linear with one tap in the system browser and return automatically via `kaji://oauth/callback`.
  - Raw OAuth and fallback API tokens stay encrypted inside the daemon's internal secret store and are never returned to clients.
  - Both the Cloudflare console UI and daemon-side GitHub/Linear integrations share the same securely stored credentials.
- **Costs and trade-offs**:
  - Cloudflare console API traffic routes through the paired daemon (`provider_auth.proxy`), so an active daemon connection is required when using daemon-backed Cloudflare sign-in.
  - Providers without a built-in OAuth app client ID require a configured OAuth client ID in daemon config (`ProviderOAuth.*ClientID`) or in the provider setup prompt before browser OAuth starts; the collapsed Advanced API token fallback remains available whenever browser OAuth is unavailable.
  - Existing devices with a locally saved keychain Cloudflare token continue to work until signed out, and switching to daemon OAuth replaces local token storage cleanly.

## Verification

- `packages/protocol`: `go test -count=1 ./...` covers `ValidateProviderAuthRedirectURI` allowlist/rejection cases and provider ID validation.
- `packages/daemon/system/providerauth`: `go test -count=1 ./system/providerauth` covers PKCE `S256` start/complete, single-use `state` verification, refresh-token rotation, Cloudflare proxy forwarding and path-traversal/header-override rejection, fallback token verification, and disconnect cleanup.
- `packages/daemon/server`: `TestDaemonProviderOAuthFlowAndProxy` verifies end-to-end WebSocket RPC (`provider_auth.list`, `start`, `complete`, `proxy`, `save_token`, `disconnect`, and `provider_auth.changed` push events) plus permission classification and `TestSavingSettingsKeepsWhatClientsDoNotSee`.
- `packages/client`: full client SDK test suite passes with the new `ProviderAuth*` methods and `OnProviderAuthChanged` handler.
- `apps/internal/locales` & `apps/internal/ui/providerauth`: `nsgotest` interaction tests verify default collapsed Advanced fallback, browser connect -> waiting -> connected -> disconnect lifecycle, expanded fallback token submission, provider list routing, and 390x844 @2x phone layout bounds and visual screenshots. Cross-architecture builds verify `apps/internal/state` (`linux/riscv64`) and `apps/internal/ui/*` (`js/wasm`).
