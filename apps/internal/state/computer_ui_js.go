//go:build js

package state

import "syscall/js"

// canServePages is whether the app can listen on a port of the device.
const canServePages = false

// insideApp reports whether this page is shown by the phone's app in place of its own interface (PageScript).
func insideApp() bool { return js.Global().Get("kajiApp").Truthy() }

func postToApp(message string) {
	if app := js.Global().Get("nsgo"); insideApp() && app.Truthy() {
		app.Call("postMessage", message)
	}
}
