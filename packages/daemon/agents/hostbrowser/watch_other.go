//go:build !unix && !js

package hostbrowser

// watch has nothing to run here. The browser ends with its pipe, and Tidy removes its folder.
func watch(int, string) (func(), error) { return func() {}, nil }
