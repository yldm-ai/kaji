//go:build ios || android

package resources

import "context"

// WorkingIn finds nothing on a phone, where apps do not see the processes of others.
func WorkingIn(context.Context, string, []Owner) (string, error) { return "", nil }
