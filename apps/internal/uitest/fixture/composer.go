//go:build !js

package fixture

import (
	"regexp"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/nsgotest"
)

// WaitForConfig waits until the composer's session configuration matches the regular expression want: agent, model, thinking effort and mode, apart by " · ". The chip shows only what it has room for and always names all of them to assistive technology, which is what this reads. It returns the text.
func WaitForConfig(app *nsgotest.App, want string, within time.Duration) string {
	re := regexp.MustCompile(want)
	var text string
	app.WaitUntil(within, func() bool {
		if !app.Exists("id:composer-config") {
			return false
		}
		_, text, _ = strings.Cut(app.Find("id:composer-config").Props.Label, ", ")
		return re.MatchString(text)
	})
	return text
}
