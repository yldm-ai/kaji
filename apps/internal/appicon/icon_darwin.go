//go:build darwin && !ios

package appicon

import _ "embed"

var (
	//go:embed ice.png
	pngIce []byte
	//go:embed mint.png
	pngMint []byte
	//go:embed sunset.png
	pngSunset []byte
	//go:embed iris.png
	pngIris []byte
	//go:embed midnight.png
	pngMidnight []byte
)

const Supported = true

func PNG(value string) []byte {
	switch Name(value) {
	case "mint":
		return pngMint
	case "sunset":
		return pngSunset
	case "iris":
		return pngIris
	case "midnight":
		return pngMidnight
	default:
		return pngIce
	}
}
