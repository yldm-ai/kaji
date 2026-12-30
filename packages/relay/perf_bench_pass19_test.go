//go:build !js

package relay

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestPass19DecodePairingURLRejectsControlChars(t *testing.T) {
	kp, err := GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	offer := protocol.PairingOffer{
		Version:         1,
		ServerID:        "kaji-ctrltest",
		DirectURL:       "ws://127.0.0.1:6767/ws",
		DaemonPublicKey: EncodeKeyBase64(kp.PublicKey),
	}
	u, err := EncodePairingURL(offer)
	if err != nil {
		t.Fatal(err)
	}
	// Control characters inside the URL must be rejected by net/url.Parse.
	if _, err := DecodePairingURL(u[:24] + "\n" + u[24:]); err == nil {
		t.Fatal("expected control character in pairing URL to be rejected")
	}
}
