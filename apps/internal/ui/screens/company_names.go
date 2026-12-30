package screens

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/internal/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// StudioKindTitle names a company type for Settings and onboarding.
func StudioKindTitle(kind string) func(*core.Scope) string {
	switch kind {
	case protocol.StudioKindSoftware:
		return locales.StudioKindSoftwareTitle
	case protocol.StudioKindAgency:
		return locales.StudioKindAgencyTitle
	case protocol.StudioKindContent:
		return locales.StudioKindContentTitle
	}
	return locales.StudioKindGameTitle
}

// StudioKindBlurb describes in one line what a company type makes.
func StudioKindBlurb(kind string) func(*core.Scope) string {
	switch kind {
	case protocol.StudioKindSoftware:
		return locales.StudioKindSoftwareBlurb
	case protocol.StudioKindAgency:
		return locales.StudioKindAgencyBlurb
	case protocol.StudioKindContent:
		return locales.StudioKindContentBlurb
	}
	return locales.StudioKindGameBlurb
}

// aimHints labels the office's first-person crosshair and object view in the app's language.
