//go:build !js

package proxyenv

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync"
)

// maxCertificateFile bounds a file of certificates. All those of an operating system take a quarter of a megabyte.
const maxCertificateFile = 4 << 20

// systemBundles are the files in which systems keep the certificates they trust. Windows has none.
var systemBundles = []string{
	"/etc/ssl/certs/ca-certificates.crt",
	"/etc/pki/ca-trust/extracted/pem/tls-ca-bundle.pem",
	"/etc/pki/tls/certs/ca-bundle.crt",
	"/etc/ssl/ca-bundle.pem",
	"/etc/pki/tls/cacert.pem",
	"/etc/ssl/cert.pem",
}

var (
	trustMu sync.Mutex
	trusts  overlay
	// trusted are the certificates that programs started now trust besides those of the system, and ownTrusted those of this process.
	trusted, ownTrusted []byte
)

// ReadCertificates returns the certificates in the PEM file and nothing else that is in it, such as a key.
func ReadCertificates(file string) ([]byte, error) {
	if !filepath.IsAbs(file) {
		return nil, errors.New("name the file with the certificates by its whole path")
	}
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if info, err := f.Stat(); err != nil {
		return nil, err
	} else if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a file", file)
	}
	rest, err := io.ReadAll(io.LimitReader(f, maxCertificateFile+1))
	if err != nil {
		return nil, err
	}
	if len(rest) > maxCertificateFile {
		return nil, fmt.Errorf("%s is too large for a file of certificates", file)
	}
	var out bytes.Buffer
	for {
		var block *pem.Block
		if block, rest = pem.Decode(rest); block == nil {
			break
		}
		if block.Type != "CERTIFICATE" {
			continue
		}
		if _, err := x509.ParseCertificate(block.Bytes); err != nil {
			return nil, fmt.Errorf("a certificate in %s cannot be read: %w", file, err)
		}
		if err := pem.Encode(&out, &pem.Block{Type: block.Type, Bytes: block.Bytes}); err != nil {
			return nil, err
		}
	}
	if out.Len() == 0 {
		return nil, fmt.Errorf("%s holds no certificate in PEM form", file)
	}
	return out.Bytes(), nil
}

// KeepCertificates writes the certificates in file to kept, and nothing else that is in it.
func KeepCertificates(file, kept string) error {
	own, err := ReadCertificates(file)
	if err != nil {
		return err
	}
	return writeFile(kept, own)
}

// Trust makes programs started from now on trust the certificates in file besides those of the system; an empty file brings back the environment the process started with. Many programs take a file only instead of the certificates of the system, so the system's go with them into bundle, which Trust writes. It reports whether anything changed.
func Trust(file, bundle string) (bool, error) {
	trustMu.Lock()
	defer trustMu.Unlock()
	if file == "" {
		trusted = nil
		return trusts.set(nil), nil
	}
	own, err := ReadCertificates(file)
	if err != nil {
		return false, err
	}
	// This process looks at SSL_CERT_FILE once, when it first needs the certificates of the system. With a file there, macOS and Windows are no longer asked, so it has to happen before the variable is set.
	if _, err := x509.SystemCertPool(); err != nil {
		return false, err
	}
	env := map[string]string{"NODE_EXTRA_CA_CERTS": file}
	if system := systemCertificates(bundle); system != nil {
		if err := writeFile(bundle, append(append(system, '\n'), own...)); err != nil {
			return false, err
		}
		for _, name := range []string{"SSL_CERT_FILE", "CURL_CA_BUNDLE", "REQUESTS_CA_BUNDLE", "GIT_SSL_CAINFO"} {
			env[name] = bundle
		}
	} else {
		// Codex adds the certificates of this one to those it has.
		env["CODEX_CA_CERTIFICATE"] = file
	}
	changed := trusts.set(env) || !bytes.Equal(own, trusted)
	trusted = own
	return changed, nil
}

// systemCertificates are the certificates programs trust without the setting, nil when the system has no file with them. A file named by the environment the process started with comes first, unless it is bundle, left by the process that started this one.
func systemCertificates(bundle string) []byte {
	files := systemBundles
	if named := trusts.before("SSL_CERT_FILE"); named != "" && named != bundle {
		files = append([]string{named}, files...)
	}
	for _, file := range files {
		if b, err := os.ReadFile(file); err == nil && len(b) > 0 {
			return b
		}
	}
	return nil
}

// writeFile replaces the file at once: a program may be reading it.
func writeFile(path string, content []byte) error {
	if was, err := os.ReadFile(path); err == nil && bytes.Equal(was, content) {
		return nil
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	_, err = f.Write(content)
	err = errors.Join(err, f.Close())
	if err == nil {
		err = os.Rename(f.Name(), path)
	}
	if err != nil {
		_ = os.Remove(f.Name())
	}
	return err
}

// UseTrusted lets this process trust what Trust was last given. It must run before the first request: a transport in use cannot be given other certificates.
func UseTrusted() error {
	trustMu.Lock()
	defer trustMu.Unlock()
	if bytes.Equal(trusted, ownTrusted) {
		return nil
	}
	t, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		return errors.New("the certificates cannot be added to the ones in use")
	}
	config := t.TLSClientConfig.Clone()
	if config == nil {
		config = &tls.Config{}
	}
	var err error
	if config.RootCAs, err = trustedPool(); err != nil {
		return err
	}
	t.TLSClientConfig, ownTrusted = config, trusted
	return nil
}

// TrustPending reports whether this process trusts other certificates than the programs it starts.
func TrustPending() bool {
	trustMu.Lock()
	defer trustMu.Unlock()
	return !bytes.Equal(trusted, ownTrusted)
}

// trustedPool holds the system's certificates and the trusted ones, nil for just the system's.
func trustedPool() (*x509.CertPool, error) {
	if len(trusted) == 0 {
		return nil, nil
	}
	pool, err := x509.SystemCertPool()
	if err != nil {
		return nil, err
	}
	pool.AppendCertsFromPEM(trusted)
	return pool, nil
}
