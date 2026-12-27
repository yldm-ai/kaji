//go:build !js && !ios && !android

package main

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// The app works with the root package of nsgo-deployer and its panel. The SDKs of the platforms belong to the daemon, and one import of its project package would put them all into every phone and browser.
func TestNoPlatformSDK(t *testing.T) {
	for _, build := range []string{". darwin/arm64", ". windows/amd64", ". linux/amd64", ". js/wasm", "./studio darwin/arm64", "./studio js/wasm", "./mobile ios/arm64", "./mobile android/arm64", "./mobile js/wasm"} {
		app, target, _ := strings.Cut(build, " ")
		system, arch, _ := strings.Cut(target, "/")
		project := "desktop"
		if app != "." {
			project = strings.TrimPrefix(app, "./")
		}
		t.Run(project+"-"+system+"-"+arch, func(t *testing.T) {
			cmd := exec.Command("go", "list", "-deps", app)
			cmd.Env = append(os.Environ(), "GOOS="+system, "GOARCH="+arch, "CGO_ENABLED=1")
			var problem strings.Builder
			cmd.Stderr = &problem
			out, err := cmd.Output()
			if err != nil {
				t.Fatalf("%s: %v\n%s", build, err, &problem)
			}
			const root = "github.com/yldm-ai/kaji/apps/kaji/internal/ui/"
			other := []string{"mobile", "phone"}
			switch app {
			case ".":
				other = append(other, "shell", "office", "studio", "city", "beach")
			case "./mobile":
				other = []string{"shell", "desktop"}
			}
			var console, world bool
			for pkg := range strings.FieldsSeq(string(out)) {
				for _, sdk := range []string{"k8s.io/", "github.com/moby/", "github.com/superfly/"} {
					if strings.HasPrefix(pkg, sdk) {
						t.Errorf("%s depends on %s", build, pkg)
					}
				}
				if app == "." && (pkg == "github.com/yldm-ai/kaji-assets/runtime/studio" || pkg == "github.com/yldm-ai/kaji-assets/runtime/city") {
					t.Errorf("Desktop bundles %s", pkg)
				}
				console = console || pkg == root+"desktop"
				world = world || pkg == root+"shell"
				for _, name := range other {
					if pkg == root+name || strings.HasPrefix(pkg, root+name+"/") {
						t.Errorf("%s depends on %s", build, pkg)
					}
				}
			}
			if console != (app != "./mobile") || world != (app == "./studio") {
				t.Errorf("%s: console=%t world=%t", build, console, world)
			}
		})
	}
}
