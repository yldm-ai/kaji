package state

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
)

func TestARefusedCertificateShowsItsHostAndFingerprint(t *testing.T) {
	_, b, id := newConsoleTestState(t)
	tab := func() *BrowserCertificate { got, _ := b.Tab(id); return got.Certificate }
	b.NoteFailure(id, &core.WebError{URL: "https://nas.local:8443/files", Message: "not trusted", Certificate: []byte("abc")})
	const abc = "BA:78:16:BF:8F:01:CF:EA:41:41:40:DE:5D:AE:22:23:B0:03:61:A3:96:17:7A:9C:B4:10:FF:61:F2:00:15:AD"
	if c := tab(); c == nil || c.Host != "nas.local" || c.Fingerprint != abc {
		t.Fatalf("the tab shows %+v", c)
	}
	b.NoteFailure(id, &core.WebError{URL: "https://nas.local:8443/files", Message: "Could not connect to the server."})
	if c := tab(); c != nil {
		t.Fatalf("a failure without a certificate shows %+v", c)
	}
}
