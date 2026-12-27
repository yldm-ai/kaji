package protocol

import "testing"

func TestIsKajiApp(t *testing.T) {
	for id, want := range map[string]bool{
		"dev.yldm.kaji": true, "dev.yldm.kaji.studio": true, "dev.yldm.kaji.studio.practice": true, "Dev.YLDM.Kaji": true,
		"ai.yldm.kaji": true, StudioAppID: true, "ai.yldm.kaji.studio.practice": true, "AI.yldm.Kaji.Studio": true,
		"dev.yldm.kajitsu": false, "ai.yldm.kajitsu": false, "ai.yldm": false, "ai.yldm.other": false, "com.example.ai.yldm.kaji": false, "com.example": false, "": false,
	} {
		if IsKajiApp(id) != want {
			t.Errorf("IsKajiApp(%q) != %v", id, want)
		}
	}
}
