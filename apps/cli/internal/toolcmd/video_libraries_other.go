//go:build !js && !((darwin && !ios) || (linux && !android) || windows)

package toolcmd

import "errors"

// openWithLibraries reports that the app, whose libraries read video, does not exist for this platform.
func openWithLibraries(string) (*footage, error) {
	return nil, errors.New("this computer has nothing to read a video with: install ffmpeg")
}
