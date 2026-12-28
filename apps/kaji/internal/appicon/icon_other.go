//go:build !darwin || ios

package appicon

const Supported = false

func PNG(string) []byte { return nil }
