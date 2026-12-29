package state

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
)

// BrowserCertificate is the certificate of a server that this device does not trust.
type BrowserCertificate struct {
	Host string
	// Fingerprint is the SHA-256 of the certificate as browsers write it.
	Fingerprint string
	der         []byte
}

// refusedCertificate is the certificate that kept a page from loading, nil when that had another reason.
func refusedCertificate(err error) *BrowserCertificate {
	var e *core.WebError
	if !errors.As(err, &e) || len(e.Certificate) == 0 {
		return nil
	}
	u, parseErr := url.Parse(e.URL)
	if parseErr != nil || u.Hostname() == "" {
		return nil
	}
	sum := sha256.Sum256(e.Certificate)
	return &BrowserCertificate{Host: u.Hostname(), Fingerprint: strings.ReplaceAll(fmt.Sprintf("% X", sum[:]), " ", ":"), der: e.Certificate}
}

// TrustCertificate loads the page that failed once more and takes the certificate the user saw from its host. The web engine takes it in every tab of the profile until Kaji quits, and nothing of it is saved.
func (b *BrowserState) TrustCertificate(id string) {
	t, ok := b.Tab(id)
	ref := b.refs[id]
	if !ok || t.Certificate == nil || ref == nil {
		return
	}
	ref.TrustCertificate(t.Certificate.Host, t.Certificate.der)
	b.Navigate(id, t.URL)
}
