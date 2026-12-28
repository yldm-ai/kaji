package cmdutil

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// RequireHandOrder says so when the daemon keeps no order by hand.
func RequireHandOrder(cl *client.Client) error {
	if !cl.ServerInfo().Features.HandOrder {
		return errors.New("this host's daemon keeps no order by hand; update Kaji there")
	}
	return nil
}

// ToPlace is ids with id at place, which is first, last or a number from 1 on.
func ToPlace(ids []string, id, place string) ([]string, error) {
	at := 0
	switch strings.ToLower(place) {
	case "first":
	case "last":
		at = len(ids) - 1
	default:
		n, err := strconv.Atoi(place)
		if err != nil || n < 1 || n > len(ids) {
			return nil, fmt.Errorf("place %q: use first, last or a number from 1 to %d", place, len(ids))
		}
		at = n - 1
	}
	if slices.Index(ids, id) < 0 {
		return nil, fmt.Errorf("%q is not in the list", id)
	}
	if next, ok := protocol.MoveInOrder(ids, id, ids[at]); ok {
		return next, nil
	}
	return ids, nil
}
