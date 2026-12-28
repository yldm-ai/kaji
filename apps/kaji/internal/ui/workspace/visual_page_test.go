//go:build !js

package workspace

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const storedVisual = `<!doctype html><html><head><meta http-equiv="Content-Security-Policy" content="default-src &#39;none&#39;"><style>:root{--kaji-accent:red}</style></head><body><a href="https://example.com">x</a></body></html>`

func TestAVisualOnItsOwnHasItsColours(t *testing.T) {
	th := theme.CampusTheme("")
	page := standaloneVisual(storedVisual, th.Light, th.Dark)
	policy, colours, own := strings.Index(page, protocol.VisualCSPStart), strings.Index(page, visualVars(th.Light)), strings.Index(page, "--kaji-accent:red")
	if policy < 0 || colours < policy || own < colours {
		t.Errorf("the policy, the colours and the page's own styles are at %d, %d and %d", policy, colours, own)
	}
	if !strings.HasPrefix(page, "<!doctype html>") || !strings.Contains(page, "@media(prefers-color-scheme:dark){:root{"+visualVars(th.Dark)) {
		t.Errorf("page = %s", page)
	}
	if got := standaloneVisual("<p>x</p>", th.Light, th.Dark); !strings.Contains(got, visualVars(th.Light)) || !strings.HasSuffix(got, "<p>x</p>") {
		t.Errorf("a page without a policy = %s", got)
	}
}

// The daemon has no theme, so it knows the colours of a shared page by themselves.
func TestASharedPageHasKajisOwnColours(t *testing.T) {
	th := theme.DesktopTheme("")
	if got := visualVars(th.Light); got != protocol.VisualLightColors {
		t.Errorf("light = %s, want %s", protocol.VisualLightColors, got)
	}
	if got := visualVars(th.Dark); got != protocol.VisualDarkColors {
		t.Errorf("dark = %s, want %s", protocol.VisualDarkColors, got)
	}
}

// A visual may carry text from anywhere. In the browser it stays in a frame that can go nowhere, also when its own policy is gone.
func TestAVisualInTheBrowserKeepsItsLimits(t *testing.T) {
	th := theme.CampusTheme("")
	doc := browserVisual(`"><script>alert(1)</script>`, `"></iframe><script>location='http://127.0.0.1'</script>`, th.Light, th.Dark)
	if strings.Count(doc, "<script") != 0 || strings.Count(doc, "<iframe") != 1 || strings.Count(doc, "</iframe>") != 1 {
		t.Errorf("the page or its title left the frame: %s", doc)
	}
	if !strings.Contains(doc, `<iframe sandbox="allow-scripts" `) || !strings.Contains(doc, "default-src &#39;none&#39;") || strings.Index(doc, "Content-Security-Policy") > strings.Index(doc, "<iframe") {
		t.Errorf("the frame has no limits: %s", doc)
	}
}

func TestVisualsForTheBrowserDoNotPileUp(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "visuals")
	first, err := writeBrowserVisual(dir, "../../Sales / week", "one")
	if err != nil {
		t.Fatal(err)
	}
	if again, err := writeBrowserVisual(dir, "../../Sales / week", "one"); err != nil || again != first || filepath.Dir(first) != dir {
		t.Fatalf("the same page is at %s and %s, %v", first, again, err)
	}
	old := time.Now().Add(-25 * time.Hour)
	if err := os.Chtimes(first, old, old); err != nil {
		t.Fatal(err)
	}
	second, err := writeBrowserVisual(dir, "Sales", "two")
	if err != nil {
		t.Fatal(err)
	}
	if left, _ := os.ReadDir(dir); len(left) != 1 || filepath.Join(dir, left[0].Name()) != second {
		t.Errorf("left %v", left)
	}
}
