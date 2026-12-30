//go:build !js && (ios || android || (!darwin && !linux))

package trash

// Supported reports whether Move works on this system.
const Supported = false

func toTrash(string) (Item, error) { return Item{}, ErrUnsupported }
