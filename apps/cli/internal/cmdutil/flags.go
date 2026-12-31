//go:build !js

package cmdutil

import (
	"fmt"
	"slices"
	"strings"

	"github.com/spf13/cobra"
)

var (
	FlagHost    string
	FlagHome    string
	FlagChannel string
	FlagToken   string
	FlagJSONOut bool
)

// SessionFlag adds --session to cmd.
func SessionFlag(cmd *cobra.Command, id *string, usage string) {
	cmd.Flags().StringVar(id, "session", "", usage)
}

// CheckChoice refuses a value that is none of choices. The daemon keeps or filters by an unknown one without a word.
func CheckChoice[T ~string](what string, value T, choices []T) error {
	if slices.Contains(choices, value) {
		return nil
	}
	names := make([]string, len(choices))
	for i, c := range choices {
		names[i] = string(c)
	}
	return fmt.Errorf("%s must be one of %s, not %q", what, strings.Join(names, ", "), value)
}
