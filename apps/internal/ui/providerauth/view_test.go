//go:build !js

package providerauth

import (
	"os"
	"path/filepath"
	"slices"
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

// TestHeadersKeepClearOfTheWindowsButtons draws both headers in a window on an iPad, whose own buttons lie over the start of what the app draws.
func TestHeadersKeepClearOfTheWindowsButtons(t *testing.T) {
	env := phoneEnv()
	env.Idiom = core.IdiomTablet
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		phoneTheme(cx, false)
		return core.View{Children: []core.Node{
			glassHeader(cx, func() string { return "Accounts" }, func() {}, "accounts"),
			cloudflareGlassHeader(cx, func() {}, func() {}, func() bool { return false }, "cloudflare-service"),
		}}
	}, nsgotest.Environment(env), nsgotest.Size(834, 600))
	starts := func() (at []core.Points) {
		app.Settle()
		for _, back := range slices.Concat(app.Query("id:accounts-back"), app.Query("id:cloudflare-service-back")) {
			at = append(at, back.WindowFrame().Origin.X)
		}
		return at
	}
	full := starts()
	env.TitleBar = core.Edges{Left: 66}
	app.SetEnvironment(env)
	in := starts()
	if len(full) != 2 || len(in) != 2 || in[0] != full[0]+66 || in[1] != full[1]+66 {
		t.Errorf("the headers start at %v in a window and at %v in full screen", in, full)
	}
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

// TestARefusedTokenStaysInItsField saves a token that the service does not take, and presses Return without a connection.
func TestARefusedTokenStaysInItsField(t *testing.T) {
	var offline *core.Signal[bool]
	saved := 0
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		phoneTheme(cx, false)
		offline = core.NewSignal(cx, true)
		return ConnectView(cx, ConnectProps{Provider: protocol.ProviderAuthCloudflare, Offline: offline.Get, OnConnect: func(string) {}, OnSaveToken: func(string) { saved++ }, TestID: "sign-in"})
	}, nsgotest.Environment(phoneEnv()), nsgotest.Size(390, 1200))
	const field, token = "id:sign-in-token-input", "cf-token"
	app.Press("id:sign-in-advanced-toggle")
	app.WaitFor(field, 2*time.Second)
	app.Type(field, token)
	app.Submit(field)
	if got := app.Find(field).Text; saved != 0 || got != token {
		t.Errorf("without a connection the token was saved %d times and the field reads %q", saved, got)
	}
	app.Post(func() { offline.Set(false) })
	app.Settle()
	app.Submit(field)
	app.Settle()
	if got := app.Find(field).Text; saved != 1 || got != token {
		t.Errorf("the token was saved %d times and the field reads %q before the service has taken it", saved, got)
	}
}

var gitHubCode = &protocol.GitHubDeviceCode{UserCode: "KAJI-1234", VerificationURL: "https://github.com/login/device"}

// TestGitHubShowsItsCode has the code of a sign-in on the page before the browser opens, also while an account is connected.
func TestGitHubShowsItsCode(t *testing.T) {
	var status *core.Signal[protocol.ProviderAuthStatus]
	opened, canceled := "", 0
	signedOut := protocol.ProviderAuthStatus{Provider: protocol.ProviderAuthGitHub, Name: "GitHub", OAuthReady: true}
	waiting := signedOut
	waiting.Pending, waiting.Device = true, gitHubCode
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		phoneTheme(cx, false)
		status = core.NewSignal(cx, signedOut)
		return ConnectView(cx, ConnectProps{
			Provider: protocol.ProviderAuthGitHub, Status: status.Get, TestID: "github",
			OnConnect:   func(string) { status.Set(waiting) },
			OnCancel:    func() { canceled++ },
			OnSaveToken: func(string) {},
			OnOpenLink:  func(url string) { opened = url },
		})
	}, nsgotest.Environment(phoneEnv()), nsgotest.Size(390, 844))
	app.WaitFor("id:github-connect", 2*time.Second)
	if app.Exists("id:github-token-input") {
		t.Fatal("the token field is not behind Advanced")
	}
	app.Press("id:github-connect")
	app.WaitFor("id:github-device-code", 2*time.Second)
	if app.Exists("id:github-waiting") || app.Exists("id:github-connect") || opened != "" {
		t.Fatalf("the code does not stand alone, opened %q", opened)
	}
	app.Press("id:github-device-open")
	app.Settle()
	if opened != gitHubCode.VerificationURL {
		t.Fatalf("opened %q", opened)
	}
	app.Press("id:github-cancel")
	app.Settle()
	if canceled != 1 {
		t.Fatalf("canceled %d times", canceled)
	}
	connected := signedOut
	connected.Connected, connected.Account = true, "@mona"
	app.Post(func() { status.Set(connected) })
	app.WaitFor("id:github-connected", 2*time.Second)
	connected.Pending, connected.Device = true, gitHubCode
	app.Post(func() { status.Set(connected) })
	app.WaitFor("id:github-device-code", 2*time.Second)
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

	for _, dark := range []bool{false, true} {
		name := "phone-09-github-code"
		if dark {
			name += "-dark"
		}
		t.Run(name, func(t *testing.T) {
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				phoneTheme(cx, dark)
				return ConnectView(cx, ConnectProps{
					Provider: protocol.ProviderAuthGitHub, ShowHeader: true, OnBack: func() {},
					OnConnect: func(string) {}, OnCancel: func() {}, OnSaveToken: func(string) {},
					Status: func() protocol.ProviderAuthStatus {
						return protocol.ProviderAuthStatus{Provider: protocol.ProviderAuthGitHub, Name: "GitHub", OAuthReady: true, Pending: true, Device: gitHubCode}
					},
					TestID: "github-sign-in",
				})
			}, nsgotest.Environment(phoneEnv()), nsgotest.Size(390, 844))
			capture(t, app, name, dark)
		})
	}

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

	sampleOverview := func() *protocol.CloudflareOverview {
		return &protocol.CloudflareOverview{
			Connected:           true,
			Method:              protocol.ProviderAuthMethodOAuth,
			AccountLabel:        "alex@example.com",
			SelectedAccountID:   "acct-prod",
			SelectedAccountName: "Alex Production",
			Accounts: []protocol.CloudflareAccountSummary{
				{ID: "acct-prod", Name: "Alex Production"},
				{ID: "acct-lab", Name: "Personal Lab"},
			},
			Zones: []protocol.CloudflareZoneSummary{
				{ID: "z-1", Name: "kaji.app", Status: "active", Plan: "Pro"},
				{ID: "z-2", Name: "docs.kaji.app", Status: "active", Plan: "Free"},
			},
			Workers: []protocol.CloudflareWorkerSummary{
				{Name: "edge-api", ModifiedOn: "2026-12-29T18:30:00Z"},
				{Name: "auth-gateway", ModifiedOn: "2026-12-27T09:15:00Z"},
			},
			R2Buckets: []protocol.CloudflareR2BucketSummary{
				{Name: "release-artifacts", Location: "WNAM", CreationDate: "2026-08-14T12:00:00Z"},
				{Name: "user-media", Location: "WEUR", CreationDate: "2026-11-02T15:00:00Z"},
			},
			D1Databases: []protocol.CloudflareD1DatabaseSummary{
				{ID: "d1-1", Name: "app-production", NumTables: 12, FileSizeBytes: 3481600},
				{ID: "d1-2", Name: "analytics-events", NumTables: 4, FileSizeBytes: 491520},
			},
		}
	}

	t.Run("cloudflare-service-light", func(t *testing.T) {
		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			phoneTheme(cx, false)
			ov := sampleOverview()
			return CloudflareServiceView(cx, CloudflareServiceProps{
				ShowHeader: true,
				OnBack:     func() {},
				OnRefresh:  func() {},
				Status: func() protocol.ProviderAuthStatus {
					return protocol.ProviderAuthStatus{
						Provider:   protocol.ProviderAuthCloudflare,
						Name:       "Cloudflare",
						Connected:  true,
						Method:     protocol.ProviderAuthMethodOAuth,
						Account:    "alex@example.com",
						OAuthReady: true,
					}
				},
				Overview:        func() *protocol.CloudflareOverview { return ov },
				OnSelectAccount: func(string) {},
				OnAskAgent:      func(string) {},
				OnReconnect:     func() {},
				OnDisconnect:    func() {},
				TestID:          "cloudflare-service",
			})
		}, nsgotest.Environment(phoneEnv()), nsgotest.Size(390, 844))
		capture(t, app, "phone-06-cloudflare-service-light", false)

		// Capture scrolled resources view showing Domains & DNS, Workers, R2 Storage, and D1 Databases.
		app.ScrollIntoView("id:cloudflare-service-d1")
		app.Settle()
		capture(t, app, "phone-07-cloudflare-service-resources", false)
	})

	t.Run("cloudflare-service-dark", func(t *testing.T) {
		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			phoneTheme(cx, true)
			ov := sampleOverview()
			return CloudflareServiceView(cx, CloudflareServiceProps{
				ShowHeader: true,
				OnBack:     func() {},
				OnRefresh:  func() {},
				Status: func() protocol.ProviderAuthStatus {
					return protocol.ProviderAuthStatus{
						Provider:   protocol.ProviderAuthCloudflare,
						Name:       "Cloudflare",
						Connected:  true,
						Method:     protocol.ProviderAuthMethodOAuth,
						Account:    "alex@example.com",
						OAuthReady: true,
					}
				},
				Overview:        func() *protocol.CloudflareOverview { return ov },
				OnSelectAccount: func(string) {},
				OnAskAgent:      func(string) {},
				OnReconnect:     func() {},
				OnDisconnect:    func() {},
				TestID:          "cloudflare-service",
			})
		}, nsgotest.Environment(phoneEnv()), nsgotest.Size(390, 844))
		capture(t, app, "phone-08-cloudflare-service-dark", true)
	})
}

// TestCloudflareConnectedServiceView verifies account switching, refresh, Zones/Workers/R2/D1 rendering,
// per-section error notices, one-tap agent prompts, and disconnect on Kaji's native Cloudflare page.
func TestCloudflareConnectedServiceView(t *testing.T) {
	var (
		selectedAcct string
		askedPrompt  string
		refreshed    int
		disconnected int
	)

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		phoneTheme(cx, false)
		ovSig := core.NewSignalFunc(cx, &protocol.CloudflareOverview{
			Connected:           true,
			Method:              protocol.ProviderAuthMethodOAuth,
			AccountLabel:        "alex@example.com",
			SelectedAccountID:   "acct-1",
			SelectedAccountName: "Alex Production",
			Accounts: []protocol.CloudflareAccountSummary{
				{ID: "acct-1", Name: "Alex Production"},
				{ID: "acct-2", Name: "Staging Lab"},
			},
			Zones: []protocol.CloudflareZoneSummary{
				{ID: "z-1", Name: "example.com", Status: "active", Plan: "Pro"},
			},
			Workers: []protocol.CloudflareWorkerSummary{
				{Name: "edge-api", ModifiedOn: "2026-12-29T10:00:00Z"},
			},
			R2Buckets: []protocol.CloudflareR2BucketSummary{
				{Name: "uploads", Location: "WNAM"},
			},
			D1Databases: []protocol.CloudflareD1DatabaseSummary{
				{ID: "d1-1", Name: "app-db", NumTables: 7, FileSizeBytes: 524288},
			},
			SectionErrors: map[string]string{
				"r2": "Grant R2 read permission to list storage buckets.",
			},
		}, nil)
		return CloudflareServiceView(cx, CloudflareServiceProps{
			ShowHeader: true,
			OnBack:     func() {},
			OnRefresh:  func() { refreshed++ },
			Status: func() protocol.ProviderAuthStatus {
				return protocol.ProviderAuthStatus{
					Provider:  protocol.ProviderAuthCloudflare,
					Name:      "Cloudflare",
					Connected: true,
					Method:    protocol.ProviderAuthMethodOAuth,
					Account:   "alex@example.com",
				}
			},
			Overview: ovSig.Get,
			OnSelectAccount: func(id string) {
				selectedAcct = id
			},
			OnAskAgent: func(prompt string) {
				askedPrompt = prompt
			},
			OnReconnect:  func() {},
			OnDisconnect: func() { disconnected++ },
			TestID:       "cloudflare-service",
		})
	}, nsgotest.Environment(phoneEnv()), nsgotest.Size(390, 844))

	app.WaitFor("id:cloudflare-service-account-card", 2*time.Second)
	app.WaitFor("id:cloudflare-service-actions", 2*time.Second)
	app.WaitFor("id:cloudflare-service-zones", 2*time.Second)
	app.WaitFor("id:cloudflare-service-workers", 2*time.Second)
	app.WaitFor("id:cloudflare-service-r2-notice", 2*time.Second)
	app.WaitFor("id:cloudflare-service-d1", 2*time.Second)

	// Refresh button works
	app.Press("id:cloudflare-service-refresh")
	app.Settle()
	if refreshed != 1 {
		t.Fatalf("refreshed = %d, want 1", refreshed)
	}

	// Switching accounts invokes callback
	app.Press("id:cloudflare-service-account-acct-2")
	app.Settle()
	if selectedAcct != "acct-2" {
		t.Fatalf("selectedAcct = %q, want acct-2", selectedAcct)
	}

	// Tapping a domain row sends a plain-language prompt to an agent
	app.ScrollIntoView("id:cloudflare-service-zone-z-1")
	app.Press("id:cloudflare-service-zone-z-1")
	app.Settle()
	if askedPrompt == "" {
		t.Fatal("expected tapping a zone to produce an agent prompt")
	}

	// Tapping an agent action updates the prompt
	prev := askedPrompt
	app.ScrollIntoView("id:cloudflare-service-action-purge")
	app.Press("id:cloudflare-service-action-purge")
	app.Settle()
	if askedPrompt == "" || askedPrompt == prev {
		t.Fatalf("expected tapping purge action to send purge prompt, got %q", askedPrompt)
	}

	// Disconnect works
	app.ScrollIntoView("id:cloudflare-sign-out")
	app.Press("id:cloudflare-sign-out")
	app.Settle()
	if disconnected != 1 {
		t.Fatalf("disconnected = %d, want 1", disconnected)
	}
}

// TestCloudflareActionsAreInTheLanguageOfTheApp shows the actions as the host words them, in English, to a Japanese user.
func TestCloudflareActionsAreInTheLanguageOfTheApp(t *testing.T) {
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		phoneTheme(cx, false)
		cx.SetLocale("ja")
		return CloudflareServiceView(cx, CloudflareServiceProps{
			Status: func() protocol.ProviderAuthStatus {
				return protocol.ProviderAuthStatus{Provider: protocol.ProviderAuthCloudflare, Name: "Cloudflare", Connected: true}
			},
			Overview: func() *protocol.CloudflareOverview {
				return &protocol.CloudflareOverview{Connected: true, AgentActions: []protocol.CloudflareAgentAction{
					{ID: "dns", Title: "Check DNS records", Description: "Inspect DNS records, SSL routing, and custom domains.", Prompt: "Inspect"},
					{ID: "tunnels", Title: "List tunnels", Description: "New on this host.", Prompt: "List"},
				}}
			},
			OnAskAgent: func(string) {},
			TestID:     "cloudflare-service",
		})
	}, nsgotest.Environment(phoneEnv()), nsgotest.Size(390, 844))
	for id, want := range map[string]string{"dns": "DNS レコードを確認", "tunnels": "List tunnels"} {
		app.WaitFor("id:cloudflare-service-action-"+id, 2*time.Second)
		if got := app.Find("id:cloudflare-service-action-" + id).Props.Label; got != want {
			t.Errorf("the action %s is called %q, want %q", id, got, want)
		}
		if !app.Exists("text:" + want) {
			t.Errorf("the action %s does not show %q", id, want)
		}
	}
}
