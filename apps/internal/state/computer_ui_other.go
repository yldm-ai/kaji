//go:build !js

package state

const canServePages = true

func insideApp() bool { return false }

func postToApp(string) {}
