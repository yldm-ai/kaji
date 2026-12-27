//go:build !darwin || ios

package studioapp

import (
	"context"

	"github.com/nsgo-dev/nsgo/updater/updatekey"
)

func Download(context.Context, string, updatekey.PublicKey, func(loaded, total int64)) (string, error) {
	return "", ErrNone
}

func Clean(string) {}
