//go:build !js

package hostbrowser

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

// PathEnv names the browser to run when it is not in a usual place.
const PathEnv = "KAJI_BROWSER_PATH"

// Find returns the Chrome or Chromium that is installed on this host. Kaji downloads none.
func Find() (string, error) {
	if path := os.Getenv(PathEnv); path != "" {
		found, err := exec.LookPath(path)
		if err != nil {
			return "", errors.New(PathEnv + " names " + path + ", which cannot be run")
		}
		return found, nil
	}
	if runtime.GOOS == "windows" {
		return "", errors.New("The browser of this host is not there for Windows yet. " + PathEnv + " in the daemon's environment names one to try.")
	}
	snap := false
	for _, name := range places(runtime.GOOS) {
		found, err := exec.LookPath(name)
		if err != nil {
			continue
		}
		if ofSnap(found) {
			snap = true
			continue
		}
		return found, nil
	}
	return "", errors.New(notFound(runtime.GOOS, snap))
}

// places are the usual names and paths. A daemon that runs as a service often has a short PATH, so the folders are named too.
func places(goos string) []string {
	if goos == "darwin" {
		var out []string
		for _, dir := range []string{"/Applications", filepath.Join(os.Getenv("HOME"), "Applications")} {
			out = append(out, filepath.Join(dir, "Google Chrome.app/Contents/MacOS/Google Chrome"), filepath.Join(dir, "Chromium.app/Contents/MacOS/Chromium"))
		}
		return out
	}
	return []string{
		"google-chrome-stable", "google-chrome", "chromium", "chromium-browser",
		"/usr/bin/google-chrome-stable", "/opt/google/chrome/chrome", "/usr/bin/chromium", "/usr/bin/chromium-browser", "/usr/lib/chromium/chromium",
	}
}

// ofSnap reports whether path is Ubuntu's snap of Chromium, which may not write to a hidden folder such as Kaji's home.
func ofSnap(path string) bool {
	if real, err := filepath.EvalSymlinks(path); err == nil && filepath.Base(real) == "snap" {
		return true
	}
	if filepath.Base(path) != "chromium-browser" {
		return false
	}
	// Ubuntu's chromium-browser is a script that calls the snap.
	_, err := os.Stat("/snap/bin/chromium")
	return err == nil
}

func notFound(goos string, snap bool) string {
	const again = " Then try again. " + PathEnv + " in the daemon's environment names one in another place."
	switch {
	case goos == "darwin":
		return "This host has no browser of its own: install Google Chrome in Applications." + again
	case snap:
		return "This host has Chromium as a snap, which cannot use Kaji's folder: install the package of Google Chrome from google.com/chrome instead." + again
	}
	return "This host has no browser of its own: install Chromium (on Debian, sudo apt install chromium) or the package of Google Chrome from google.com/chrome (on Ubuntu, where chromium is a snap)." + again
}
