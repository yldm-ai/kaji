package protocol

// Session visuals: self-contained HTML pages a session publishes with the render_visual tool. The daemon stores each one in its workspace and appends a TimelineVisual item, and clients read the page through file.read so remote, web and mobile clients show it too.

// VisualsDir is the workspace-relative directory that holds published visuals.
const VisualsDir = ".kaji/visuals"

// Height bounds of a visual card in points.
const (
	VisualMinHeight     = 120
	VisualMaxHeight     = 640
	VisualDefaultHeight = 320
)

// VisualCSP confines a visual to its own markup: inline styles and scripts, scripts from two public CDNs, https and data: images, styles and fonts, sound and video from the page itself, and no network requests, forms or base URL of its own. The policy travels in the page as a meta tag, so every client that shows the page, web and mobile ones among them, holds it to the policy. It stays a CSP rather than the web view's own allowlist (core.WebView.Subresources) because it differs by kind of resource, images from any https host but scripts from the two CDNs only and no fetch, where that allowlist names hosts and schemes for every kind alike.
const VisualCSP = "default-src 'none'; img-src data: https:; style-src 'unsafe-inline' https:; font-src data: https:; media-src data:; script-src 'unsafe-inline' https://cdn.jsdelivr.net https://unpkg.com; connect-src 'none'; form-action 'none'; base-uri 'none'"

// VisualPath is the workspace-relative path of a published visual's page.
func VisualPath(visualID string) string {
	return VisualsDir + "/" + visualID + ".html"
}

// ClampVisualHeight bounds a requested visual height to the card's range, using the default for an unset height.
func ClampVisualHeight(h int) int {
	if h <= 0 {
		return VisualDefaultHeight
	}
	return min(max(h, VisualMinHeight), VisualMaxHeight)
}
