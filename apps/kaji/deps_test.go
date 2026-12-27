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
	for _, build := range []string{". darwin/arm64", ". windows/amd64", ". linux/amd64", ". js/wasm", "./mobile ios/arm64", "./mobile android/arm64", "./mobile js/wasm"} {
		app, target, _ := strings.Cut(build, " ")
		system, arch, _ := strings.Cut(target, "/")
		project := "desktop"
		if app == "./mobile" {
			project = "mobile"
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
			for pkg := range strings.FieldsSeq(string(out)) {
				for _, sdk := range []string{"k8s.io/", "github.com/moby/", "github.com/superfly/"} {
					if strings.HasPrefix(pkg, sdk) {
						t.Errorf("%s depends on %s", build, pkg)
					}
				}
				// The phone's shell and the desktop's are never in one app.
				root := "github.com/yldm-ai/kaji/apps/kaji/internal/ui/"
				other := []string{"mobile", "phone"}
				if app == "./mobile" {
					other = []string{"shell", "desktop"}
				}
				for _, name := range other {
					if pkg == root+name || strings.HasPrefix(pkg, root+name+"/") {
						t.Errorf("%s depends on %s", build, pkg)
					}
				}
			}
		})
	}
}
