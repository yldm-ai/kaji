//go:build !js

package providerauth

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func phoneEnv() core.Environment {
	return core.Environment{
		OS:        core.OSIOS,
		OSVersion: core.OSVersion{Major: 26, Minor: 0},
		Idiom:     core.IdiomPhone,
		SafeArea:  core.Edges{Top: 47, Bottom: 34},
		Locale:    "en",
	}
}

func phoneTheme(cx *core.Scope, dark bool) {
	t := core.DefaultTheme()
	t.Light.Background = core.RGB(0xF2F2F7)
	t.Light.Surface = core.RGB(0xFFFFFF)
	t.Light.Text = core.RGB(0x18181B)
	t.Light.TextMuted = core.RGB(0x63636A)
	t.Light.Border = core.RGBA(0x18181B, 0.12)
	t.Light.Accent = core.RGB(0x2563EB)
	t.Light.AccentText = core.RGB(0xFFFFFF)
	t.Light.Success = core.RGB(0x16A34A)
	t.Light.Danger = core.RGB(0xDC2626)

	t.Dark.Background = core.RGB(0x141417)
	t.Dark.Surface = core.RGB(0x202024)
	t.Dark.Text = core.RGB(0xF4F4F5)
	t.Dark.TextMuted = core.RGB(0xA1A1AA)
	t.Dark.Border = core.RGBA(0xF4F4F5, 0.13)
	t.Dark.Accent = core.RGB(0x3B82F6)
	t.Dark.AccentText = core.RGB(0xFFFFFF)
	t.Dark.Success = core.RGB(0x22C55E)
	t.Dark.Danger = core.RGB(0xEF4444)

	cx.SetTheme(t)
	if dark {
		cx.SetSubtreeAppearance(core.AppearanceDark)
	} else {
		cx.SetSubtreeAppearance(core.AppearanceLight)
	}
	cx.SetLocale("en")
}

// TestPhoneOAuthConnectAndCollapsedFallback verifies:
// 1. Cloudflare starts with OAuth browser connect primary and Advanced token paste collapsed.
// 2. Tapping Connect triggers the browser OAuth callback flow and transitions to waiting -> connected.
// 3. Expanding Advanced reveals the token paste fallback and submits it cleanly.
func TestPhoneOAuthConnectAndCollapsedFallback(t *testing.T) {
	var (
		statusSig  *core.Signal[protocol.ProviderAuthStatus]
		pendingSig *core.Signal[bool]
		connected  int
		savedToken string
	)

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		phoneTheme(cx, false)
		statusSig = core.NewSignal(cx, protocol.ProviderAuthStatus{
			Provider:     protocol.ProviderAuthCloudflare,
			Name:         "Cloudflare",
			OAuthReady:   true,
			TokenHelpURL: "https://dash.cloudflare.com/profile/api-tokens",
		})
		pendingSig = core.NewSignal(cx, false)
		return ConnectView(cx, ConnectProps{
			Provider:   protocol.ProviderAuthCloudflare,
			Status:     statusSig.Get,
			Pending:    pendingSig.Get,
			ShowHeader: true,
			OnBack:     func() {},
			OnConnect: func(string) {
				connected++
				pendingSig.Set(true)
			},
			OnCancel: func() {
				pendingSig.Set(false)
			},
			OnSaveToken: func(tok string) {
				savedToken = tok
				statusSig.Set(protocol.ProviderAuthStatus{
					Provider:   protocol.ProviderAuthCloudflare,
					Name:       "Cloudflare",
					Connected:  true,
					Method:     protocol.ProviderAuthMethodToken,
					Account:    "owner@example.com",
					OAuthReady: true,
				})
			},
			OnDisconnect: func() {
				statusSig.Set(protocol.ProviderAuthStatus{
					Provider:   protocol.ProviderAuthCloudflare,
					Name:       "Cloudflare",
					OAuthReady: true,
				})
			},
			TestID: "cloudflare-sign-in",
		})
	}, nsgotest.Environment(phoneEnv()), nsgotest.Size(390, 844))

	// Primary OAuth connect button is visible; Advanced token paste is collapsed by default.
	app.WaitFor("id:cloudflare-sign-in-connect", 2*time.Second)
	if app.Exists("id:cloudflare-sign-in-token-input") {
		t.Fatal("token paste input should be collapsed by default")
	}

	// Tap Connect -> enters waiting-for-browser state.
	app.Press("id:cloudflare-sign-in-connect")
	app.WaitFor("id:cloudflare-sign-in-waiting", 2*time.Second)
	if connected != 1 {
		t.Fatalf("OnConnect calls = %d, want 1", connected)
	}

	// Simulate OAuth callback completion from kaji://oauth/callback.
	app.Post(func() {
		pendingSig.Set(false)
		statusSig.Set(protocol.ProviderAuthStatus{
			Provider:   protocol.ProviderAuthCloudflare,
			Name:       "Cloudflare",
			Connected:  true,
			Method:     protocol.ProviderAuthMethodOAuth,
			Account:    "owner@example.com",
			OAuthReady: true,
			HasRefresh: true,
		})
	})
	app.WaitFor("id:cloudflare-sign-in-connected", 2*time.Second)
	if app.Exists("id:cloudflare-sign-in-advanced-card") {
		t.Fatal("advanced fallback card should be hidden while connected")
	}

	// Disconnect -> returns to OAuth sign-in with Advanced still collapsed.
	app.Press("id:cloudflare-sign-in-disconnect")
	app.WaitFor("id:cloudflare-sign-in-connect", 2*time.Second)
	if app.Exists("id:cloudflare-sign-in-token-input") {
		t.Fatal("advanced token input should remain collapsed after disconnect")
	}

	// Expand Advanced fallback and save a token.
	app.Press("id:cloudflare-sign-in-advanced-toggle")
	app.WaitFor("id:cloudflare-sign-in-token-input", 2*time.Second)
	app.Type("id:cloudflare-sign-in-token-input", "cf-manual-token-12345")
	app.Press("id:cloudflare-sign-in-token-save")
	app.WaitFor("id:cloudflare-sign-in-connected", 2*time.Second)
	if savedToken != "cf-manual-token-12345" {
		t.Fatalf("savedToken = %q, want %q", savedToken, "cf-manual-token-12345")
	}
}

// TestPhoneAccountsListSelection verifies that tapping Cloudflare, GitHub, Google, or Linear
// in Connected Accounts routes to that provider.
func TestPhoneAccountsListSelection(t *testing.T) {
	selected := ""
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		phoneTheme(cx, false)
		return AccountsListView(cx, AccountsListProps{
			ShowHeader: true,
			OnBack:     func() {},
			OnSelect:   func(p string) { selected = p },
			Providers: func() []protocol.ProviderAuthStatus {
				return []protocol.ProviderAuthStatus{
					{Provider: protocol.ProviderAuthCloudflare, Name: "Cloudflare", OAuthReady: true},
					{Provider: protocol.ProviderAuthGitHub, Name: "GitHub", Connected: true, Account: "@alexdev", Method: protocol.ProviderAuthMethodOAuth, OAuthReady: true},
					{Provider: protocol.ProviderAuthGoogle, Name: "Google", Connected: true, Account: "alex@gmail.com", Method: protocol.ProviderAuthMethodOAuth, OAuthReady: true},
					{Provider: protocol.ProviderAuthLinear, Name: "Linear", OAuthReady: true},
				}
			},
		})
	}, nsgotest.Environment(phoneEnv()), nsgotest.Size(390, 844))

	app.WaitFor("id:provider-row-cloudflare", 2*time.Second)
	app.WaitFor("id:provider-row-github", 2*time.Second)
	app.WaitFor("id:provider-row-google", 2*time.Second)
	app.WaitFor("id:provider-row-linear", 2*time.Second)
	app.Press("id:provider-row-google")
	app.Settle()
	if selected != protocol.ProviderAuthGoogle {
		t.Fatalf("selected = %q, want %q", selected, protocol.ProviderAuthGoogle)
	}
}

// TestRenderPhoneScreenshots verifies phone layout geometry and captures 390x844 @2x
// Liquid Glass phone screenshots (via app.Screenshot under nsgo test -target, and via
// LayoutTree PNG export when KAJI_PHONE_SHOT_DIR is set).
func TestRenderPhoneScreenshots(t *testing.T) {
	shotDir := os.Getenv("KAJI_PHONE_SHOT_DIR")

	capture := func(t *testing.T, app *nsgotest.App, name string, dark bool) {
		t.Helper()
		app.Settle()
		app.Screenshot("providerauth/" + name)
		tree := app.LayoutTree()
		if tree == nil {
			t.Fatal("LayoutTree returned nil")
		}
		// Verify no visible node overflows the 390pt phone width.
		var checkBounds func(n *nsgotest.LayoutNode)
		checkBounds = func(n *nsgotest.LayoutNode) {
			if n == nil || n.Hidden {
				return
			}
			if n.Frame.Size.Width < 0 || n.Frame.Size.Height < 0 {
				t.Fatalf("negative bounds on %v: %+v", n.View.Kind, n.Frame)
			}
			if n.Frame.Origin.X+n.Frame.Size.Width > 392 {
				t.Fatalf("node overflows 390pt phone width (right=%.1f, text=%q)", n.Frame.Origin.X+n.Frame.Size.Width, n.View.Text)
			}
			for _, ch := range n.Children {
				checkBounds(ch)
			}
		}
		checkBounds(tree)

		outPath := ""
		if shotDir != "" {
			outPath = filepath.Join(shotDir, name+".png")
		}
		img, err := renderLayoutTreePNG(app, 390, 844, 2, dark, outPath)
		if err != nil {
			t.Fatalf("renderLayoutTreePNG(%s): %v", name, err)
		}
		if img.Bounds().Dx() != 780 || img.Bounds().Dy() != 1688 {
			t.Fatalf("unexpected screenshot dimensions: %v", img.Bounds())
		}
	}

	t.Run("connected-accounts-list", func(t *testing.T) {
		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			phoneTheme(cx, false)
			return AccountsListView(cx, AccountsListProps{
				ShowHeader: true,
				OnBack:     func() {},
				Providers: func() []protocol.ProviderAuthStatus {
					return []protocol.ProviderAuthStatus{
						{Provider: protocol.ProviderAuthCloudflare, Name: "Cloudflare", OAuthReady: true},
						{Provider: protocol.ProviderAuthGitHub, Name: "GitHub", Connected: true, Account: "@alexdev", Method: protocol.ProviderAuthMethodOAuth, OAuthReady: true},
						{Provider: protocol.ProviderAuthGoogle, Name: "Google", Connected: true, Account: "alex@gmail.com", Method: protocol.ProviderAuthMethodOAuth, OAuthReady: true},
						{Provider: protocol.ProviderAuthLinear, Name: "Linear", OAuthReady: true},
					}
				},
			})
		}, nsgotest.Environment(phoneEnv()), nsgotest.Size(390, 844))
		capture(t, app, "phone-01-connected-accounts", false)
	})

	t.Run("cloudflare-oauth-collapsed-and-expanded", func(t *testing.T) {
		var pendingSig *core.Signal[bool]
		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			phoneTheme(cx, false)
			pendingSig = core.NewSignal(cx, false)
			return ConnectView(cx, ConnectProps{
				Provider:    protocol.ProviderAuthCloudflare,
				ShowHeader:  true,
				OnBack:      func() {},
				OnConnect:   func(string) { pendingSig.Set(true) },
				OnCancel:    func() { pendingSig.Set(false) },
				OnSaveToken: func(string) {},
				Pending:     pendingSig.Get,
				Status: func() protocol.ProviderAuthStatus {
					return protocol.ProviderAuthStatus{
						Provider:     protocol.ProviderAuthCloudflare,
						Name:         "Cloudflare",
						OAuthReady:   true,
						TokenHelpURL: "https://dash.cloudflare.com/profile/api-tokens",
					}
				},
				TestID: "cloudflare-sign-in",
			})
		}, nsgotest.Environment(phoneEnv()), nsgotest.Size(390, 844))
		capture(t, app, "phone-02-cloudflare-oauth", false)

		// Expand Advanced fallback for comparison screenshot.
		app.Press("id:cloudflare-sign-in-advanced-toggle")
		app.WaitFor("id:cloudflare-sign-in-token-input", 2*time.Second)
		capture(t, app, "phone-03-cloudflare-advanced-expanded", false)

		// Collapse Advanced and tap Connect to capture waiting-for-browser state.
		app.Press("id:cloudflare-sign-in-advanced-toggle")
		app.Press("id:cloudflare-sign-in-connect")
		app.WaitFor("id:cloudflare-sign-in-waiting", 2*time.Second)
		capture(t, app, "phone-05-cloudflare-waiting", false)
	})

	t.Run("github-connected-dark", func(t *testing.T) {
		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			phoneTheme(cx, true)
			return ConnectView(cx, ConnectProps{
				Provider:     protocol.ProviderAuthGitHub,
				ShowHeader:   true,
				OnBack:       func() {},
				OnConnect:    func(string) {},
				OnDisconnect: func() {},
				Status: func() protocol.ProviderAuthStatus {
					return protocol.ProviderAuthStatus{
						Provider:   protocol.ProviderAuthGitHub,
						Name:       "GitHub",
						Connected:  true,
						Method:     protocol.ProviderAuthMethodOAuth,
						Account:    "@alexdev",
						OAuthReady: true,
					}
				},
				TestID: "github-sign-in",
			})
		}, nsgotest.Environment(phoneEnv()), nsgotest.Size(390, 844))
		capture(t, app, "phone-04-github-connected-dark", true)
	})
}
