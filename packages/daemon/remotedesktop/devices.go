package remotedesktop

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"slices"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// Devices are the phones, tablets and emulators attached to the machine. Each is shown and operated as a display of its own, without the OS grants the machine's screen needs.
type Devices interface {
	// Displays lists the attached devices, with IDs from protocol.FirstDeviceDisplayID on that stay with a device.
	Displays() []protocol.RemoteDisplay
	// Screen is the screen of a listed device, nil once it is gone.
	Screen(id int) DeviceScreen
}

// DeviceScreen is one device's screen. Calls may come from several goroutines.
type DeviceScreen interface {
	Capture() (*image.RGBA, error)
	// Input applies one input; X and Y are fractions of the screen as it is turned now.
	Input(in protocol.RemoteDesktopInput) error
	// Press presses one of the device's buttons, such as protocol.RemoteDeviceVolumeUp.
	Press(button string) error
}

// deviceShotBytes is the largest PNG of a device that is sent. A message holds 16 MB, of which base64 takes a third.
const deviceShotBytes = 10 << 20

// attached returns the device display id and its screen while the remote desktop is on.
func (s *Service) attached(id int) (protocol.RemoteDisplay, DeviceScreen, error) {
	if !s.opts.Enabled() {
		return protocol.RemoteDisplay{}, nil, ErrDisabled
	}
	d, err := s.admit(id)
	if err != nil {
		return d, nil, err
	}
	if !d.IsDevice() {
		return d, nil, errors.New("only a phone, a tablet or a simulator has these buttons")
	}
	if screen := s.device(d); screen != nil {
		return d, screen, nil
	}
	return d, nil, errDeviceGone
}

// PressDevice presses a button of the device display id.
func (s *Service) PressDevice(id int, button string) error {
	d, screen, err := s.attached(id)
	if err != nil {
		return err
	}
	if !slices.Contains(d.Buttons, button) {
		return fmt.Errorf("%s has no button %q; it has %s", d.Name, button, strings.Join(d.Buttons, ", "))
	}
	return screen.Press(button)
}

// DeviceShot takes a picture of the device display id in its full size.
func (s *Service) DeviceShot(id int) (protocol.RemoteDeviceShot, error) {
	_, screen, err := s.attached(id)
	if err != nil {
		return protocol.RemoteDeviceShot{}, err
	}
	pic, err := screen.Capture()
	if err != nil {
		return protocol.RemoteDeviceShot{}, err
	}
	return encodeShot(pic, deviceShotBytes)
}

func encodeShot(pic image.Image, limit int) (protocol.RemoteDeviceShot, error) {
	var out bytes.Buffer
	if err := png.Encode(&out, pic); err != nil {
		return protocol.RemoteDeviceShot{}, err
	}
	if out.Len() <= limit {
		return protocol.RemoteDeviceShot{MIMEType: "image/png", Data: out.Bytes()}, nil
	}
	out.Reset()
	if err := jpeg.Encode(&out, pic, &jpeg.Options{Quality: 92}); err != nil {
		return protocol.RemoteDeviceShot{}, err
	}
	return protocol.RemoteDeviceShot{MIMEType: "image/jpeg", Data: out.Bytes()}, nil
}

// displays lists the machine's own displays, when it can show them, and then its devices.
func (s *Service) displays() []protocol.RemoteDisplay {
	var out []protocol.RemoteDisplay
	if ok, _ := s.opts.Backend.Supported(); ok {
		out = s.opts.Backend.Displays()
	}
	if s.opts.Devices != nil {
		out = append(out, s.opts.Devices.Displays()...)
	}
	return out
}

// admit picks display id, 0 for the primary, and says why it cannot be looked at now, or nil.
func (s *Service) admit(id int) (protocol.RemoteDisplay, error) {
	d, ok := pickDisplay(s.displays(), id)
	if ok && d.IsDevice() {
		return d, nil
	}
	if ok, reason := s.opts.Backend.Supported(); !ok && id < protocol.FirstDeviceDisplayID {
		return d, errUnsupported(reason)
	}
	if !ok {
		if id >= protocol.FirstDeviceDisplayID {
			return d, errDeviceGone
		}
		return d, fmt.Errorf("display %d is not connected", id)
	}
	if screen, _ := s.opts.Backend.Permissions(); screen == protocol.RemoteDesktopPermDenied {
		return d, ErrNoScreenGrant
	}
	return d, nil
}

// capture returns the screen of d and d itself, whose size follows the turning of a device.
func (s *Service) capture(d protocol.RemoteDisplay) (*image.RGBA, protocol.RemoteDisplay, error) {
	if !d.IsDevice() {
		img, err := s.opts.Backend.Capture(d)
		return img, d, err
	}
	screen := s.device(d)
	if screen == nil {
		return nil, d, errDeviceGone
	}
	img, err := screen.Capture()
	if err != nil {
		return nil, d, err
	}
	d.Width, d.Height = img.Bounds().Dx(), img.Bounds().Dy()
	return img, d, nil
}

func (s *Service) device(d protocol.RemoteDisplay) DeviceScreen {
	if s.opts.Devices == nil {
		return nil
	}
	return s.opts.Devices.Screen(d.ID)
}

// mergeScrolls adds up the scrolls that wait behind in, since a device takes longer for one than a wheel for its next step. next is the input that ended the run, if any.
func mergeScrolls(in protocol.RemoteDesktopInput, inputs <-chan protocol.RemoteDesktopInput) (merged protocol.RemoteDesktopInput, next *protocol.RemoteDesktopInput) {
	for in.Kind == protocol.RemoteInputScroll {
		select {
		case more := <-inputs:
			if more.Kind != protocol.RemoteInputScroll {
				return in, &more
			}
			in.DX, in.DY = in.DX+more.DX, in.DY+more.DY
		default:
			return in, nil
		}
	}
	return in, nil
}
