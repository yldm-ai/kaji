//go:build android || !(darwin || linux || windows || js)

package move

func noReplace(string, string) (known bool, err error) { return false, nil }
