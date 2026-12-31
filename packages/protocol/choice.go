package protocol

import (
	"fmt"
	"slices"
	"strings"
)

// CheckChoice refuses a value that is none of choices, and names them. What tells the reader which value it is, such as a flag or a field.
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
