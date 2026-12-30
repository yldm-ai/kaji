//go:build !js && !ios && !android

package devrelease

import (
	"crypto/sha1"
	"encoding/binary"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/blacktop/go-macho"
	"github.com/blacktop/go-macho/pkg/codesign/types"
	"github.com/smallstep/pkcs7"
)

// buildMac builds a small Mac program that prints text.
func buildMac(t *testing.T, arch, text string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "kaji-cli")
	for name, content := range map[string]string{"go.mod": "module example.test/signed\n", "main.go": "package main\n\nfunc main() { println(\"" + text + "\") }\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.CommandContext(t.Context(), "go", "build", "-trimpath", "-buildvcs=false", "-ldflags", "-s -w", "-o", path, ".")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOWORK=off", "GOFLAGS=", "CGO_ENABLED=0", "GOOS=darwin", "GOARCH="+arch)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	return path
}

// signature reads the signature of a Mac program, and returns its requirement after it checked the certificate's signature.
func signature(t *testing.T, path string) (requirement, codeHash string) {
	t.Helper()
	file, err := macho.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	sig := file.CodeSignature()
	if sig == nil || len(sig.CodeDirectories) != 1 || len(sig.Requirements) != 1 {
		t.Fatalf("signature %+v", sig)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	directory, err := codeDirectory(raw[sig.Offset:][:sig.Size])
	if err != nil {
		t.Fatal(err)
	}
	message, err := pkcs7.Parse(sig.CMSSignature)
	if err != nil {
		t.Fatal(err)
	}
	message.Content = directory
	if err := message.Verify(); err != nil {
		t.Errorf("the certificate's signature: %v", err)
	}
	if flags := sig.CodeDirectories[0].Header.Flags; flags&types.ADHOC != 0 {
		t.Errorf("the signature is still ad hoc: %v", flags)
	}
	return sig.Requirements[0].Detail, sig.CodeDirectories[0].CDHash
}

func TestMacBuildsKeepOneIdentity(t *testing.T) {
	keyFile := filepath.Join(t.TempDir(), "home", MacKeyFile)
	for _, arch := range []string{"arm64", "amd64"} {
		t.Run(arch, func(t *testing.T) {
			var requirements, hashes []string
			for _, text := range []string{"one", "two"} {
				// Each build opens the key again, as another process does.
				signer, err := openMacSigner(keyFile)
				if err != nil {
					t.Fatal(err)
				}
				path := buildMac(t, arch, text)
				// The second time it replaces its own signature.
				for range 2 {
					if err := signer.sign(path); err != nil {
						t.Fatal(err)
					}
				}
				if info, err := os.Stat(path); err != nil || info.Mode().Perm()&0o100 == 0 {
					t.Errorf("mode %v, %v", info.Mode(), err)
				}
				requirement, hash := signature(t, path)
				certificate := sha1.Sum(signer.cert.Raw)
				// The library shows the hash as it is.
				if want := `identifier "` + macIdentifier + `" and certificate leaf = ` + string(certificate[:]); requirement != want {
					t.Errorf("requirement %q, want %q", requirement, want)
				}
				requirements, hashes = append(requirements, requirement), append(hashes, hash)
				checkWithCodesign(t, path, arch, text, fmt.Sprintf(`identifier "%s" and certificate leaf = H"%x"`, macIdentifier, certificate))
			}
			if requirements[0] != requirements[1] || hashes[0] == hashes[1] {
				t.Errorf("requirements %q of the builds %q", requirements, hashes)
			}
		})
	}
	if info, err := os.Stat(keyFile); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("the key: %v, %v", info, err)
	}
}

// checkWithCodesign has a Mac itself say that the program is signed, fulfills the requirement that all builds share, and runs.
func checkWithCodesign(t *testing.T, path, arch, text, requirement string) {
	t.Helper()
	if runtime.GOOS != "darwin" {
		return
	}
	if out, err := exec.Command("/usr/bin/codesign", "--verify", "--strict", "--verbose=4", "-R="+requirement, path).CombinedOutput(); err != nil {
		t.Errorf("codesign --verify: %v: %s", err, out)
	}
	if out, err := exec.Command("/usr/bin/codesign", "-d", "-r-", path).CombinedOutput(); err != nil || !strings.Contains(string(out), "designated => "+requirement) {
		t.Errorf("codesign shows the requirement %v: %s", err, out)
	}
	if arch != runtime.GOARCH {
		return
	}
	if out, err := exec.Command(path).CombinedOutput(); err != nil || strings.TrimSpace(string(out)) != text {
		t.Errorf("the signed program: %v: %s", err, out)
	}
}

func TestAnotherKeyIsAnotherIdentity(t *testing.T) {
	path := buildMac(t, "arm64", "one")
	var requirements []string
	for range 2 {
		signer, err := openMacSigner(filepath.Join(t.TempDir(), MacKeyFile))
		if err != nil {
			t.Fatal(err)
		}
		if err := signer.sign(path); err != nil {
			t.Fatal(err)
		}
		requirement, _ := signature(t, path)
		requirements = append(requirements, requirement)
	}
	if requirements[0] == requirements[1] {
		t.Errorf("both keys give %q", requirements[0])
	}
}

func TestMacKeyIsMadeOnce(t *testing.T) {
	path := filepath.Join(t.TempDir(), MacKeyFile)
	var wg sync.WaitGroup
	serials := make([]string, 8)
	for i := range serials {
		wg.Go(func() {
			signer, err := openMacSigner(path)
			if err != nil {
				t.Error(err)
				return
			}
			serials[i] = signer.cert.SerialNumber.String()
		})
	}
	wg.Wait()
	for _, serial := range serials {
		if serial != serials[0] {
			t.Fatalf("several keys: %q", serials)
		}
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(path), "*")); len(left) != 1 {
		t.Errorf("files %q", left)
	}

	// A broken key is not replaced: that would make every Mac ask again.
	if err := os.WriteFile(path, []byte("broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := openMacSigner(path); err == nil || !strings.Contains(err.Error(), path) {
		t.Errorf("a broken key: %v", err)
	}
	if data, _ := os.ReadFile(path); string(data) != "broken" {
		t.Errorf("the broken key was replaced by %q", data)
	}
}

func TestSignatureWithoutCodeDirectory(t *testing.T) {
	area := binary.BigEndian.AppendUint32(nil, uint32(types.MAGIC_EMBEDDED_SIGNATURE))
	for _, area := range [][]byte{nil, area, append(area, 0, 0, 0, 12, 0, 0, 0, 0), append(area, 0, 0, 0, 20, 0, 0, 0, 1, 0, 0, 0, 0, 0xff, 0xff, 0xff, 0xff)} {
		if _, err := codeDirectory(area); err == nil {
			t.Errorf("no error for %x", area)
		}
	}
}
