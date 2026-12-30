# Agent Note: Browser OAuth login for Cloudflare, GitHub, Google, and Linear with native Cloudflare service page and agent actions

Status: implemented

## Problem

In Kaji's phone settings, signing in to Cloudflare required generating an API token in a separate browser dashboard, selecting permission scopes by hand, and pasting the raw secret into a mobile text field. That flow is abstract and error-prone on a phone, and leaves no unified way to connect other external services (GitHub, Google, Linear) from mobile settings.

After connecting Cloudflare, embedding `nsgo-cloudflare`'s generic multi-pane dashboard list did not fit Kaji's native phone UI or explain how Kaji and its agents actually use the connection. Users need a native Kaji Connected Service page showing plain-language live status for their Cloudflare account, domains (zones), Workers, R2 buckets, and D1 databases alongside concrete actions agents can run, while keeping credentials sealed on the paired computer.

This supersedes the sign-in, token-storage, and embedded `nsgo-cloudflare` console decisions in [the Cloudflare console](2026-12-26-cloudflare-console.md) and connects alongside [GitHub project import](2026-12-26-daemon-imports-projects-from-github.md).

## Decision

External provider sign-in, except for GitHub, which [signs in with a device code](../bug-fix/2026-12-30-github-accounts-sign-in-with-a-device-code.md), uses OAuth 2.0 with PKCE (`S256`) driven by the daemon (`packages/daemon/system/providerauth`) over a dedicated RPC family (`provider_auth.*` in `packages/protocol/provider_oauth.go`), with raw API token paste kept only as a collapsed Advanced fallback, and Cloudflare uses a native Kaji Connected Service page plus daemon-backed agent MCP tools instead of the embedded `nsgo-cloudflare` dashboard.

- **Tap Connect -> system browser -> deep-link callback -> daemon-sealed token**:
  - `provider_auth.start` validates `redirect_uri` against an explicit allowlist (`kaji://oauth/callback`, `paseo://oauth/callback`, or loopback `http://127.0.0.1|localhost|::1:<port>/(oauth/)?callback`), generates a single-use cryptographic `state` (10-minute TTL, constant-time verified) and PKCE verifier (`S256`), and returns the authorization URL.
  - The app opens the URL in the system browser (`Scope.OpenURL`). When the provider redirects to `kaji://oauth/callback?...`, `approot` intercepts the callback before `Cloudflare.Leave(...)` so the active sign-in page stays open and hands `provider`, `state`, and `code` to `provider_auth.complete`.
  - The daemon exchanges the authorization code for tokens, verifies the signed-in account identity, encrypts and stores the credential bundle in its internal secret store (`d.secrets.GetInternal` / `SetInternal` / `DeleteInternal`), masks every token in daemon logs/output via `d.secrets.Mask`, and broadcasts `provider_auth.changed` with sanitized status metadata only (never raw tokens).
- **Native Cloudflare service overview & daemon-backed agent MCP tools**:
  - `provider_auth.cloudflare_overview.request` fetches the connected account(s) and concurrently loads Domains & DNS (zones), Workers scripts, R2 buckets, and D1 databases on the daemon using the sealed credential (with automatic OAuth refresh and per-section resilient error notices when a scope is missing).
  - `packages/daemon/agents/mcp/tools_cloudflare.go` exposes four workspace-group MCP tools to agents without ever revealing credentials: `cloudflare_status` (read), `cloudflare_dns_records` (read), `cloudflare_purge_cache` (write), and `cloudflare_d1_query` (write), each classified in `toolPermissions` so read-only sessions and restricted principals stay bounded. The two that write need `daemon.manage`, as `provider_auth.proxy.request` does for the same account: a guest with `workspace.write` must not run SQL on the databases of the owner, and nothing takes a purge or a statement back. A purge without URLs is refused unless `everything` is set.
  - `provider_auth.proxy` remains available on the daemon for validated relative Cloudflare API calls with strict path/header rejection and an 8 MiB response cap.
- **Embedded `nsgo-cloudflare` dashboard removed**:
  - Removed `github.com/nsgo-dev/nsgo-cloudflare` from `apps/go.mod` / `apps/go.sum`, deleted the `!js` split (`cloudflare_js.go`) and device keychain token storage, and replaced `console.View` / `console.SignIn` in `apps/internal/ui/screens/cloudflare.go` with Kaji's native `providerauth.ConnectView` (disconnected) and `providerauth.CloudflareServiceView` (connected).
  - Because all Cloudflare API calls run on the daemon, the native Cloudflare page works uniformly across phone, desktop, and web builds.
  - `CloudflareServiceView` presents floating Liquid Glass Back and Refresh controls, opaque rounded cards (no glass-on-glass), an Account card with multi-account switcher and Reconnect/Disconnect actions, a "What agents can do" card plus tappable resource rows (Domains & DNS, Workers, R2 Storage, D1 Databases) that close the modal and prefill a reviewable prompt draft via `AppState.OpenPromptLink`.
- **Unified across Cloudflare, GitHub, Google, and Linear**:
  - `provider_auth.list` reports live status across all four providers, integrating with existing GitHub import (`d.imports.github`) and Google Workspace (`googlework`) accounts when already signed in, and feeding `d.git.GitHubToken` and `d.git.LinearToken` on the daemon.
  - Pending OAuth flows report to the daemon update gate (`update_gate.go`) so auto-restarts wait while a browser sign-in is in flight.
  - Phone Settings (`apps/internal/ui/phone/preferences/settings.go`) and Settings > Integrations (`apps/internal/ui/screens/settings_integrations.go`) expose Connected Accounts and live status summaries in `en`, `zh-Hans`, and `ja`.

## Alternatives considered

- **Keep the embedded `nsgo-cloudflare` dashboard behind the daemon proxy**: provides full CRUD forms for Cloudflare settings inside Kaji without writing custom screens. Rejected because the generic dashboard list feels foreign in Kaji's Liquid Glass phone UI, does not surface what agents can do with the connection, carries `cloudflare-go` and `nsgo-cloudflare` build weight, and forces `!js` platform splits.
- **Keep Cloudflare API tokens only in the phone's local keychain and rely on manual token paste**: preserves the original single-device trust boundary described in [the Cloudflare console](2026-12-26-cloudflare-console.md). Rejected because generating and pasting scoped API tokens on a phone proved unusable in practice, and agents on the paired computer could not use the connection.
- **Run OAuth token exchange directly on the phone client**: avoids new daemon RPCs. Rejected because raw access and refresh tokens would live on client devices instead of the daemon's encrypted secret store, and agents would remain disconnected from the signed-in account.
- **Show API token paste inline alongside the Connect button**: requires one fewer tap for manual tokens. Rejected because showing a raw token input on the default mobile screen reintroduces jargon and visual clutter for the primary flow; keeping it collapsed under an Advanced card preserves fallback access cleanly.

## Consequences

- **Benefits**:
  - Phone users sign in to Cloudflare, Google, and Linear with one tap in the system browser and return automatically via `kaji://oauth/callback`.
  - After connecting Cloudflare, users see a native Kaji Connected Service page with live account, domains, Workers, R2, and D1 status plus one-tap plain-language agent actions.
  - Agents can directly inspect Cloudflare status/DNS, purge cache, and query D1 databases through daemon MCP tools without ever seeing raw credentials.
  - Removing `nsgo-cloudflare` drops its dependency from `apps/go.mod`, simplifies `CloudflareState`, removes `!js` platform gaps, and eliminates embedded unsaved-form traps.
- **Costs and trade-offs**:
  - Full Cloudflare resource editing forms from `nsgo-cloudflare` are no longer embedded; routine inspection and operational actions run through Kaji's native page and agents, while specialized Cloudflare account settings remain in Cloudflare's own dashboard.
  - Cloudflare overview and agent actions require an active daemon connection since credentials stay sealed on the daemon.
  - Providers without a built-in OAuth app client ID require a configured OAuth client ID in daemon config (`ProviderOAuth.*ClientID`) or in the setup prompt before browser OAuth starts; the collapsed Advanced API token fallback remains available whenever browser OAuth is unavailable.

## Verification

- `packages/protocol`: `go test -count=1 ./...` covers `ValidateProviderAuthRedirectURI` allowlist/rejection cases and provider ID validation.
- `packages/daemon/system/providerauth`: `go test -count=1 ./system/providerauth` covers PKCE `S256` start/complete, single-use `state` verification, refresh-token rotation, Cloudflare proxy validation, `CloudflareOverview` (accounts, zones, Workers, R2, D1, partial section errors), `CloudflareListDNSRecords`, `CloudflarePurgeCache`, `CloudflareQueryD1`, fallback token verification, and disconnect cleanup.
- `packages/daemon/agents/mcp`: `TestCloudflareTools` and `TestEveryToolHasPrincipalPermission` verify all four `cloudflare_*` MCP tools and read-only/principal permission boundaries.
- `packages/daemon/server`: `TestDaemonProviderOAuthFlowAndProxy` and `TestEveryRequestIsClassified` verify end-to-end WebSocket RPC (`provider_auth.list`, `start`, `complete`, `proxy`, `cloudflare_overview`, `save_token`, `disconnect`, and `provider_auth.changed` push events).
- `packages/client`: full client SDK test suite passes with `ProviderAuth*` and `CloudflareOverview` methods.
- `apps/internal/locales` & `apps/internal/ui/providerauth`: `nsgotest` tests verify default collapsed Advanced fallback, OAuth lifecycle, native `CloudflareServiceView` (account switcher, refresh, Zones/Workers/R2/D1 cards, section errors, one-tap agent prompts, disconnect), and 390x844 @2x phone screenshots in light and dark modes. Cross-architecture builds verify `apps/internal/state` (`linux/riscv64`) and `apps/internal/ui/*` (`js/wasm`).
