package remotedesktop

import "testing"

// A session must not operate the windows of Kaji, where it could answer its own requests for permission.
func TestSessionsStayOutOfKaji(t *testing.T) {
	for id, want := range map[string]bool{
		"dev.yldm.kaji": true, "dev.yldm.kaji.studio.practice": true, "ai.yldm.kaji": true, "ai.yldm.kaji.studio": true, "AI.yldm.Kaji.studio.practice": true,
		"com.apple.Passwords": true, "dev.yldm.kajitsu": false, "ai.yldm.other": false, "org.example.editor": false, "": false,
	} {
		if (App{BundleID: id}).private() != want {
			t.Errorf("private(%q) != %v", id, want)
		}
	}
}
