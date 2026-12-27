// Package studioapp gets Kaji Studio, an app of its own for macOS, where it is not installed.
package studioapp

import (
	"errors"

	"github.com/yldm-ai/kaji/packages/protocol"
)

const (
	// URL opens an installed Kaji Studio. It carries no workspace or credentials.
	URL = "kaji-studio://open"
	// Page is where every file of Kaji Studio can be had by hand.
	Page = "https://github.com/yldm-ai/kaji/releases/tag/studio-feed"
	// Feed is the signed list of releases that Kaji Studio updates itself from.
	Feed = "https://github.com/yldm-ai/kaji/releases/download/studio-feed/nsgo-update.yaml"

	appID = protocol.StudioAppID
)

// ErrNone says that Kaji Studio has no release for this computer.
var ErrNone = errors.New("no Kaji Studio for this computer")
