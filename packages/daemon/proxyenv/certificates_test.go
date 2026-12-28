//go:build !js

package proxyenv

import (
	"context"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTrust(t *testing.T) {
	site := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer site.Close()
	// The tests of a package share one transport, which has made no request that this test depends on.
	transport := http.DefaultTransport.(*http.Transport)
	was := transport.TLSClientConfig.Clone()
	t.Cleanup(func() {
		_, _ = Trust("", "")
		transport.CloseIdleConnections()
		transport.TLSClientConfig, ownTrusted = was, nil
	})

	dir := t.TempDir()
	system := filepath.Join(dir, "system.pem")
	if err := os.WriteFile(system, []byte("the certificates of the system"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SSL_CERT_FILE", system)
	t.Setenv("GIT_SSL_CAINFO", "before")
	for _, name := range []string{"NODE_EXTRA_CA_CERTS", "CURL_CA_BUNDLE", "REQUESTS_CA_BUNDLE"} {
		t.Setenv(name, "")
		_ = os.Unsetenv(name)
	}
	file, bundle := filepath.Join(dir, "company.pem"), filepath.Join(dir, "trusted.pem")
	certificate := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: site.Certificate().Raw})
	key := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: []byte("a key")})

	for name, content := range map[string]string{"nothing": "", "a key": string(key), "a broken one": "-----BEGIN CERTIFICATE-----\nYWJj\n-----END CERTIFICATE-----\n"} {
		if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if changed, err := Trust(file, bundle); err == nil || changed {
			t.Errorf("a file with %s is taken", name)
		}
	}
	if _, err := ReadCertificates("company.pem"); err == nil {
		t.Error("a file without its whole path is taken")
	}
	if os.Getenv("NODE_EXTRA_CA_CERTS") != "" || TrustPending() {
		t.Fatal("a file that is not taken leaves something behind")
	}

	if err := os.WriteFile(file, append(key, certificate...), 0o600); err != nil {
		t.Fatal(err)
	}
	if changed, err := Trust(file, bundle); err != nil || !changed {
		t.Fatalf("changed %v: %v", changed, err)
	}
	if changed, err := Trust(file, bundle); err != nil || changed {
		t.Fatalf("the same file again: changed %v: %v", changed, err)
	}
	if got := os.Getenv("NODE_EXTRA_CA_CERTS"); got != file {
		t.Errorf("NODE_EXTRA_CA_CERTS = %q", got)
	}
	for _, name := range []string{"SSL_CERT_FILE", "CURL_CA_BUNDLE", "REQUESTS_CA_BUNDLE", "GIT_SSL_CAINFO"} {
		if got := os.Getenv(name); got != bundle {
			t.Errorf("%s = %q", name, got)
		}
	}
	if got, _ := os.ReadFile(bundle); string(got) != "the certificates of the system\n"+string(certificate) {
		t.Errorf("programs trust %q", got)
	}

	// The same path with other certificates in it is a change as well.
	if err := os.WriteFile(file, append(certificate, certificate...), 0o600); err != nil {
		t.Fatal(err)
	}
	if changed, err := Trust(file, bundle); err != nil || !changed {
		t.Fatalf("other certificates in the file: changed %v: %v", changed, err)
	}

	if _, err := http.Get(site.URL); err == nil || !strings.Contains(err.Error(), "certificate") {
		t.Fatalf("this process trusts them before it is told to: %v", err)
	}
	// The test of a proxy follows them at once. Here the site is its own proxy and refuses, after its certificate was accepted.
	proxy, _ := url.Parse(site.URL)
	if _, _, err := Test(context.Background(), proxy, "http://example.com"); err != nil {
		t.Fatalf("through a proxy with the certificate: %v", err)
	}
	if !TrustPending() {
		t.Fatal("nothing pending")
	}
	if err := UseTrusted(); err != nil || TrustPending() {
		t.Fatalf("pending %v: %v", TrustPending(), err)
	}
	resp, err := http.Get(site.URL)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()

	if changed, err := Trust("", bundle); err != nil || !changed || !TrustPending() {
		t.Fatalf("without a file: changed %v, pending %v: %v", changed, TrustPending(), err)
	}
	if _, set := os.LookupEnv("NODE_EXTRA_CA_CERTS"); set || os.Getenv("SSL_CERT_FILE") != system || os.Getenv("GIT_SSL_CAINFO") != "before" {
		t.Error("the environment from before is not back")
	}
}
