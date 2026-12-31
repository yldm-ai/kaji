//go:build !js

package files

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/png"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	// Formats a project's raster icon may come in, for image.Decode.
	_ "image/gif"
	_ "image/jpeg"

	_ "github.com/sergeymakinen/go-ico"
	"go.yaml.in/yaml/v3"
	_ "golang.org/x/image/bmp"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
	"golang.org/x/net/html"

	"github.com/yldm-ai/kaji/packages/daemon/internal/realpath"
	"github.com/yldm-ai/kaji/packages/daemon/store"
	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// iconMaxDepth is how deep under the project's folder an icon is looked for: deep enough for a monorepo's apps/<app>/public/favicon.svg.
	iconMaxDepth = 4
	// iconMaxBytes skips files too big to be an icon.
	iconMaxBytes = 1 << 20
	// iconMaxPixels skips pictures that would fill the memory when they are opened, which a small file can hold.
	iconMaxPixels = 32 << 20
	// IconSide is the longest side, in pixels, of the PNG a raster icon is scaled to: sharp on 3x phone cards and Retina desktop tiles, and small on the wire.
	IconSide = 128
)

// iconPinned are the icons a project names for itself, JetBrains' project icon convention, which win over any file found by name; .idea is often Git-ignored, so the walk would not see them.
var iconPinned = []string{".idea/icon.svg", ".idea/icon.png"}

// iconTiers ranks the file names a project's icon goes by, best first: square app icons, favicons and repo avatars drawn for small sizes, then plain raster favicons, then logos and brand marks, and last an ICO favicon, often a project's only icon (Next.js's app/favicon.ico).
var iconTiers = map[string]int{
	"icon.svg": 0, "favicon.svg": 0,
	"avatar.svg": 0, "repo-avatar.svg": 0,
	"appicon.svg": 0, "app-icon.svg": 0,
	"apple-icon.svg": 0, "apple-touch-icon.svg": 0,

	"apple-touch-icon.png": 1, "apple-touch-icon-precomposed.png": 1,
	"apple-icon.png": 1, "apple-icon.webp": 1, "apple-icon.jpg": 1, "apple-icon.jpeg": 1,
	"icon.png": 1, "icon.webp": 1, "icon.jpg": 1, "icon.jpeg": 1,
	"appicon.png": 1, "appicon.webp": 1, "app-icon.png": 1, "app-icon.webp": 1, "app-icon.jpg": 1, "app-icon.jpeg": 1,
	"avatar.png": 1, "avatar.webp": 1, "avatar.jpg": 1, "avatar.jpeg": 1,
	"repo-avatar.png": 1, "repo-avatar.webp": 1, "repo-avatar.jpg": 1, "repo-avatar.jpeg": 1,
	"icon-512.png": 1, "icon-256.png": 1, "icon-192.png": 1, "icon-128.png": 1,
	"android-chrome-512x512.png": 1, "android-chrome-192x192.png": 1,

	"favicon.png": 2, "favicon.webp": 2, "favicon.jpg": 2, "favicon.jpeg": 2,
	"favicon-192x192.png": 2, "favicon-96x96.png": 2, "favicon-48x48.png": 2, "favicon-32x32.png": 2,

	"logo.svg": 3, "logo.png": 3, "logo.webp": 3, "logo.jpg": 3, "logo.jpeg": 3,
	"logomark.svg": 3, "logomark.png": 3, "logo-mark.svg": 3, "logo-mark.png": 3,
	"mark.svg": 3, "mark.png": 3, "brand.svg": 3, "brand.png": 3,

	"favicon.ico": 4, "icon.ico": 4,
}

// iconSkippedDirWords mark folders whose images are not the project's own: test data, fixtures, and sample or template projects (examples, html-sample, project-templates).
var iconSkippedDirWords = []string{"testdata", "fixture", "sample", "example", "template"}

func iconSkippedDir(name string) bool {
	name = strings.ToLower(name)
	if strings.HasPrefix(name, ".") {
		return true
	}
	for _, w := range iconSkippedDirWords {
		if strings.Contains(name, w) {
			return true
		}
	}
	return false
}

// FindIcon looks for the icon of the project in root: one it names in .idea, else the best-ranked icon file name (iconTiers) no deeper than iconMaxDepth, the shallower one on a tie, or an icon declared in nsgo.yaml, a web manifest or index.html. It skips Git-ignored paths, build output, dependency trees and hidden folders. The path is slash-separated and relative to root; ok is false when the project has none.
func FindIcon(ctx context.Context, root string) (rel string, ok bool, err error) {
	candidates, err := findIcons(ctx, root)
	if err != nil || len(candidates) == 0 {
		return "", false, err
	}
	return candidates[0], true, nil
}

func findIcons(ctx context.Context, root string) ([]string, error) {
	var out []string
	seen := map[string]bool{}
	add := func(rel string) {
		rel = path.Clean(strings.TrimPrefix(rel, "/"))
		if rel == "" || rel == "." || strings.HasPrefix(rel, "../") || seen[rel] {
			return
		}
		seen[rel] = true
		out = append(out, rel)
	}
	for _, p := range iconPinned {
		if info, err := os.Stat(filepath.Join(root, filepath.FromSlash(p))); err == nil && info.Mode().IsRegular() && info.Size() <= iconMaxBytes {
			add(p)
		}
	}
	type found struct {
		rel         string
		tier, depth int
	}
	var all []found
	_, err := walkWorkspace(ctx, root, func(rel string, d os.DirEntry) error {
		depth := strings.Count(rel, "/") + 1
		if d.IsDir() {
			if depth >= iconMaxDepth || iconSkippedDir(d.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		tier, named := iconTiers[strings.ToLower(d.Name())]
		if !named || !d.Type().IsRegular() {
			return nil
		}
		if info, err := d.Info(); err != nil || info.Size() > iconMaxBytes {
			return nil
		}
		all = append(all, found{rel: rel, tier: tier, depth: depth})
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(all, func(i, j int) bool {
		a, b := all[i], all[j]
		if a.tier != b.tier {
			return a.tier < b.tier
		}
		if a.depth != b.depth {
			return a.depth < b.depth
		}
		return a.rel < b.rel
	})
	for _, f := range all {
		add(f.rel)
	}
	for _, rel := range findDeclaredIcons(root) {
		add(rel)
	}
	return out, nil
}

// findDeclaredIcons checks common project config, web manifest, and HTML entry points for custom-named local icon files inside root.
func findDeclaredIcons(root string) []string {
	var out []string
	resolve := func(baseDir, ref string) (string, bool) {
		ref = strings.TrimSpace(ref)
		if ref == "" {
			return "", false
		}
		if i := strings.IndexAny(ref, "?#"); i >= 0 {
			ref = ref[:i]
		}
		low := strings.ToLower(ref)
		if strings.HasPrefix(low, "http://") || strings.HasPrefix(low, "https://") || strings.HasPrefix(low, "data:") || strings.HasPrefix(ref, "//") {
			return "", false
		}
		ext := strings.ToLower(path.Ext(ref))
		switch ext {
		case ".svg", ".png", ".webp", ".jpg", ".jpeg", ".gif", ".bmp", ".ico":
		default:
			return "", false
		}
		tryDirs := []string{baseDir}
		if strings.HasPrefix(ref, "/") {
			ref = strings.TrimPrefix(ref, "/")
			tryDirs = []string{"public", "static", baseDir, "."}
		}
		for _, dir := range tryDirs {
			rel := path.Clean(path.Join(dir, ref))
			if rel == "." || strings.HasPrefix(rel, "../") || rel == ".." {
				continue
			}
			if iconPathSkipped(rel) {
				continue
			}
			if info, err := os.Stat(filepath.Join(root, filepath.FromSlash(rel))); err == nil && info.Mode().IsRegular() && info.Size() <= iconMaxBytes {
				return rel, true
			}
		}
		return "", false
	}

	// nsgo.yaml icon declaration
	if data, err := readSmallFile(filepath.Join(root, "nsgo.yaml"), 64<<10); err == nil {
		var cfg struct {
			Icon struct {
				PNG   string `yaml:"png"`
				Linux string `yaml:"linux"`
			} `yaml:"icon"`
		}
		if yaml.Unmarshal(data, &cfg) == nil {
			for _, ref := range []string{cfg.Icon.PNG, cfg.Icon.Linux} {
				if rel, ok := resolve(".", ref); ok {
					out = append(out, rel)
				}
			}
		}
	}

	// Web app manifests (manifest.json / site.webmanifest)
	manifestPaths := []string{
		"manifest.json", "site.webmanifest",
		"public/manifest.json", "public/site.webmanifest",
		"static/manifest.json", "static/site.webmanifest",
		"web/manifest.json", "web/site.webmanifest",
		"app/manifest.json", "app/site.webmanifest",
	}
	for _, mp := range manifestPaths {
		data, err := readSmallFile(filepath.Join(root, filepath.FromSlash(mp)), 64<<10)
		if err != nil {
			continue
		}
		var manifest struct {
			Icons []struct {
				Src   string `json:"src"`
				Sizes string `json:"sizes"`
			} `json:"icons"`
		}
		if json.Unmarshal(data, &manifest) != nil || len(manifest.Icons) == 0 {
			continue
		}
		sort.SliceStable(manifest.Icons, func(i, j int) bool {
			return manifestIconRank(manifest.Icons[i].Src, manifest.Icons[i].Sizes) > manifestIconRank(manifest.Icons[j].Src, manifest.Icons[j].Sizes)
		})
		dir := path.Dir(mp)
		for _, ic := range manifest.Icons {
			if rel, ok := resolve(dir, ic.Src); ok {
				out = append(out, rel)
			}
		}
	}

	// HTML entry points (<link rel="icon" ...>)
	htmlPaths := []string{
		"index.html", "public/index.html", "static/index.html",
		"web/index.html", "app/index.html", "src/index.html",
	}
	for _, hp := range htmlPaths {
		data, err := readSmallFile(filepath.Join(root, filepath.FromSlash(hp)), 128<<10)
		if err != nil {
			continue
		}
		dir := path.Dir(hp)
		for _, href := range parseHTMLLinkIcons(data) {
			if rel, ok := resolve(dir, href); ok {
				out = append(out, rel)
			}
		}
	}
	return out
}

func iconPathSkipped(rel string) bool {
	dir := path.Dir(rel)
	if dir == "." {
		return false
	}
	for _, seg := range strings.Split(dir, "/") {
		if iconSkippedDir(seg) {
			return true
		}
	}
	return false
}

func readSmallFile(full string, maxBytes int64) ([]byte, error) {
	info, err := os.Stat(full)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxBytes {
		return nil, os.ErrNotExist
	}
	return os.ReadFile(full)
}

func manifestIconRank(src, sizes string) int {
	if strings.EqualFold(path.Ext(src), ".svg") {
		return 100000
	}
	best := 0
	for _, tok := range strings.Fields(strings.ToLower(sizes)) {
		if tok == "any" {
			return 100000
		}
		wStr, _, ok := strings.Cut(tok, "x")
		if !ok {
			continue
		}
		if w, err := strconv.Atoi(wStr); err == nil && w > best {
			best = w
		}
	}
	return best
}

func parseHTMLLinkIcons(data []byte) []string {
	z := html.NewTokenizer(bytes.NewReader(data))
	type linkIcon struct {
		href string
		rank int
	}
	var found []linkIcon
	for {
		tt := z.Next()
		if tt == html.ErrorToken {
			break
		}
		if tt != html.StartTagToken && tt != html.SelfClosingTagToken {
			continue
		}
		name, hasAttr := z.TagName()
		if !hasAttr || !bytes.EqualFold(name, []byte("link")) {
			continue
		}
		var rel, href string
		for hasAttr {
			var k, v []byte
			k, v, hasAttr = z.TagAttr()
			switch {
			case bytes.EqualFold(k, []byte("rel")):
				rel = strings.ToLower(string(v))
			case bytes.EqualFold(k, []byte("href")):
				href = strings.TrimSpace(string(v))
			}
		}
		if href == "" || rel == "" {
			continue
		}
		tokens := strings.Fields(rel)
		rank := 0
		for _, tok := range tokens {
			switch tok {
			case "icon":
				rank = max(rank, 3)
			case "apple-touch-icon", "apple-touch-icon-precomposed":
				rank = max(rank, 2)
			}
		}
		if rank == 0 {
			continue
		}
		if strings.EqualFold(path.Ext(href), ".svg") {
			rank += 10
		}
		found = append(found, linkIcon{href: href, rank: rank})
	}
	sort.SliceStable(found, func(i, j int) bool { return found[i].rank > found[j].rank })
	out := make([]string, len(found))
	for i, f := range found {
		out[i] = f.href
	}
	return out
}

// ProjectIcon finds the icon of the project in root (FindIcon) and reads it the way the app draws it: an SVG as it is, any other image (an ICO's largest icon) scaled to fit IconSide pixels and encoded as PNG. A project without an icon, or whose icon does not decode, answers an empty response.
func ProjectIcon(ctx context.Context, root string, place realpath.Place) (protocol.ProjectIconResponse, error) {
	candidates, err := findIcons(ctx, root)
	if err != nil || len(candidates) == 0 {
		return protocol.ProjectIconResponse{}, err
	}
	for _, rel := range candidates {
		full := filepath.Join(root, filepath.FromSlash(rel))
		if store.OwnFile(full) {
			return protocol.ProjectIconResponse{}, store.ErrOwnFile
		}
		file, err := place(full)
		if err != nil {
			return protocol.ProjectIconResponse{}, err
		}
		data, readErr := file.ReadFile()
		file.Close()
		if readErr != nil {
			return protocol.ProjectIconResponse{}, readErr
		}
		if strings.EqualFold(path.Ext(rel), ".svg") {
			return protocol.ProjectIconResponse{Path: rel, MimeType: protocol.ProjectIconSVG, Data: data}, nil
		}
		if cfg, _, err := image.DecodeConfig(bytes.NewReader(data)); err != nil || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > iconMaxPixels/cfg.Height {
			continue
		}
		img, _, err := image.Decode(bytes.NewReader(data))
		if err != nil {
			continue
		}
		var out bytes.Buffer
		if err := png.Encode(&out, fitIcon(img)); err != nil {
			return protocol.ProjectIconResponse{}, err
		}
		return protocol.ProjectIconResponse{Path: rel, MimeType: protocol.ProjectIconPNG, Data: out.Bytes()}, nil
	}
	return protocol.ProjectIconResponse{}, nil
}

// fitIcon scales img down, keeping its aspect, so its longest side is at most IconSide pixels; a smaller image keeps its size.
func fitIcon(img image.Image) image.Image {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= IconSide && h <= IconSide {
		return img
	}
	if w >= h {
		w, h = IconSide, max(1, h*IconSide/w)
	} else {
		w, h = max(1, w*IconSide/h), IconSide
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.CatmullRom.Scale(dst, dst.Bounds(), img, b, draw.Src, nil)
	return dst
}
