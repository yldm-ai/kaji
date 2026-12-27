package protocol

import "strings"

// StudioAppID is the ID of Kaji Studio, a product of its own beside Kaji.
const StudioAppID = "ai.yldm.kaji.studio"

// IsKajiApp reports whether id names Kaji or an app of its family, such as Kaji Studio or a development copy. Kaji for macOS and Linux keeps the ID it was first released with, dev.yldm.kaji, because installed copies refuse the updates of another ID and macOS ties the permissions it gave to it; newer products are under ai.yldm.kaji.
func IsKajiApp(id string) bool {
	id = strings.ToLower(id)
	for _, own := range []string{"dev.yldm.kaji", "ai.yldm.kaji"} {
		if id == own || strings.HasPrefix(id, own+".") {
			return true
		}
	}
	return false
}
