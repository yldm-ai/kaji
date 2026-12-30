//go:build !js

package git

import (
	"context"
	"strings"
)

// ignoredEntries lists what git ignores in the working tree at root, a folder with everything in it as one entry that ends in a slash.
func ignoredEntries(ctx context.Context, root string) (map[string]bool, error) {
	out, err := runGit(ctx, root, "ls-files", "-z", "--others", "--ignored", "--exclude-standard", "--directory")
	if err != nil {
		return nil, err
	}
	entries := map[string]bool{}
	for _, p := range nulPaths(out) {
		entries[p] = true
	}
	return entries, nil
}

// keepIgnored returns the options that make git clean leave the entries of ignored alone which git no longer ignores: bringing back an older .gitignore drops the rules added since, and the files only they covered are not among the changes that are thrown away.
func keepIgnored(ctx context.Context, root string, ignored map[string]bool) ([]string, error) {
	if len(ignored) == 0 {
		return nil, nil
	}
	out, err := runGit(ctx, root, "ls-files", "-z", "--others", "--exclude-standard")
	if err != nil {
		return nil, err
	}
	var options []string
	kept := map[string]bool{}
	for _, p := range nulPaths(out) {
		for end := 0; end < len(p); {
			if slash := strings.IndexByte(p[end:], '/'); slash >= 0 {
				end += slash + 1
			} else {
				end = len(p)
			}
			if entry := p[:end]; ignored[entry] {
				if !kept[entry] {
					kept[entry] = true
					options = append(options, "-e", "/"+ignorePattern.Replace(entry))
				}
				break
			}
		}
	}
	return options, nil
}
