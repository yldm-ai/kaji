//go:build !js && !ios && !android

package devrelease

import (
	"bytes"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/binary"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"math/big"
	"os"
	"path/filepath"
	"time"

	"github.com/blacktop/go-macho"
	"github.com/blacktop/go-macho/pkg/codesign"
	"github.com/blacktop/go-macho/pkg/codesign/types"
	"github.com/smallstep/pkcs7"
)

// MacKeyFile is the file in the Kaji home with the key and the certificate that sign the Mac builds of this computer. It never leaves the computer. Without it the next build makes a new one, and every Mac asks once more for the permissions of kaji-cli.
const MacKeyFile = "mac-signing.pem"

// macIdentifier names kaji-cli in the signature of a local build. Official releases have another one, so that the two do not replace each other in what macOS remembers.
const macIdentifier = "dev.yldm.kaji.kaji-cli.local"

// macSigner signs Mac programs with a certificate of this computer's own.
type macSigner struct {
	key  crypto.Signer
	cert *x509.Certificate
}

// openMacSigner reads the key at path, and makes one on first use.
func openMacSigner(path string) (macSigner, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		if err = createMacKey(path); err == nil {
			data, err = os.ReadFile(path)
		}
	}
	if err != nil {
		return macSigner{}, fmt.Errorf("the key that signs Mac builds: %w", err)
	}
	s, err := parseMacSigner(data)
	if err != nil {
		// A new key would make every Mac ask again, so nobody replaces it unasked.
		return macSigner{}, fmt.Errorf("the key that signs Mac builds, %s, cannot be used; put back a copy of it, or remove it to make a new one: %w", path, err)
	}
	return s, nil
}

func parseMacSigner(data []byte) (macSigner, error) {
	var s macSigner
	for block, rest := pem.Decode(data); block != nil; block, rest = pem.Decode(rest) {
		switch block.Type {
		case "PRIVATE KEY":
			key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
			if err != nil {
				return s, err
			}
			s.key, _ = key.(crypto.Signer)
		case "CERTIFICATE":
			cert, err := x509.ParseCertificate(block.Bytes)
			if err != nil {
				return s, err
			}
			s.cert = cert
		}
	}
	if s.key == nil || s.cert == nil {
		return s, errors.New("it needs a private key and a certificate")
	}
	if public, ok := s.cert.PublicKey.(interface{ Equal(crypto.PublicKey) bool }); !ok || !public.Equal(s.key.Public()) {
		return s, errors.New("its certificate belongs to another key")
	}
	return s, nil
}

// createMacKey writes a new key to path, unless another process was first.
func createMacKey(path string) error {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	if err != nil {
		return err
	}
	now := time.Now()
	template := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: "Kaji local build"},
		NotBefore:             now.Add(-24 * time.Hour),
		NotAfter:              now.AddDate(20, 0, 0),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageCodeSigning},
		BasicConstraintsValid: true,
	}
	cert, err := x509.CreateCertificate(rand.Reader, template, template, key.Public(), key)
	if err != nil {
		return err
	}
	private, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return err
	}
	data := append(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: private}), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert})...)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	// The file gets its name only once it is complete. Unlike a rename, a link never replaces a key that is there.
	pending := fmt.Sprintf("%s.%x", path, serial)
	defer os.Remove(pending)
	if err := writeFileAtomic(pending, data); err != nil {
		return err
	}
	if err := os.Link(pending, path); err != nil && !errors.Is(err, fs.ErrExist) {
		// Some file systems have no links.
		return os.Rename(pending, path)
	}
	return nil
}

// sign replaces the signature of the Mac program at path, on any system. macOS remembers the permissions of a program by its designated requirement. Without a certificate that is the hash of the build, so every build is another program. Here it is the identifier and the certificate: all builds that this computer signs are one program, and nobody without the key can pass for it.
func (s macSigner) sign(path string) error {
	if err := s.signFile(path); err != nil {
		return fmt.Errorf("sign %s: %w", path, err)
	}
	return nil
}

func (s macSigner) signFile(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	file, err := macho.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	// This lays the file out and hashes its pages. For a certificate that is not Apple's, the library's requirement has only the identifier, which anybody can use, so finish puts in another one.
	if err := file.CodeSign(&codesign.Config{ID: macIdentifier, CertChain: []*x509.Certificate{s.cert}}); err != nil {
		return err
	}
	var out bytes.Buffer
	if err := file.SaveBuffer(&out); err != nil {
		return err
	}
	command, data := file.CodeSignature(), out.Bytes()
	if uint64(command.Offset)+uint64(command.Size) > uint64(len(data)) {
		return errors.New("the signature lies outside of the file")
	}
	if err := s.finish(data[command.Offset:][:command.Size]); err != nil {
		return err
	}
	// A new file, because macOS remembers the signature of one that already ran.
	if err := writeFileAtomic(path, data); err != nil {
		return err
	}
	return os.Chmod(path, info.Mode().Perm())
}

// hashOffsetAt is where a code directory says at which offset the hashes of the pages begin. Those of the special slots are before them, in reverse order.
const hashOffsetAt = 16

// finish replaces the signature in area, the room that the file has for it, by one with the requirement and the certificate of s.
func (s macSigner) finish(area []byte) error {
	directory, err := codeDirectory(area)
	if err != nil {
		return err
	}
	requirement := s.requirement()
	hash, err := requirement.Sha256Hash()
	if err != nil {
		return err
	}
	slot := int(binary.BigEndian.Uint32(directory[hashOffsetAt:])) - int(types.CSSLOT_REQUIREMENTS)*sha256.Size
	if slot < 0 || slot+sha256.Size > len(directory) {
		return errors.New("the code directory has no place for a requirement")
	}
	copy(directory[slot:], hash)

	message, err := pkcs7.NewSignedData(directory)
	if err != nil {
		return err
	}
	message.SetDigestAlgorithm(pkcs7.OIDDigestAlgorithmSHA256)
	if err := message.AddSigner(s.cert, s.key, pkcs7.SignerInfoConfig{}); err != nil {
		return err
	}
	message.Detach()
	signature, err := message.Finish()
	if err != nil {
		return err
	}

	whole := types.NewSuperBlob(types.MAGIC_EMBEDDED_SIGNATURE)
	whole.AddBlob(types.CSSLOT_CODEDIRECTORY, types.NewBlob(types.MAGIC_CODEDIRECTORY, directory[binary.Size(types.BlobHeader{}):]))
	whole.AddBlob(types.CSSLOT_REQUIREMENTS, requirement)
	whole.AddBlob(types.CSSLOT_CMS_SIGNATURE, types.NewBlob(types.MAGIC_BLOBWRAPPER, signature))
	whole.Length = uint32(binary.Size(whole.SbHeader) + binary.Size(whole.Index))
	for _, blob := range whole.Blobs {
		whole.Length += blob.Length
	}
	var out bytes.Buffer
	if err := whole.Write(&out, binary.BigEndian); err != nil {
		return err
	}
	if out.Len() > len(area) {
		return fmt.Errorf("the signature takes %d bytes and has room for %d", out.Len(), len(area))
	}
	clear(area[copy(area, out.Bytes()):])
	return nil
}

// codeDirectory returns a copy of the code directory in the signature area, with its header.
func codeDirectory(area []byte) ([]byte, error) {
	r := bytes.NewReader(area)
	var header types.SbHeader
	if err := binary.Read(r, binary.BigEndian, &header); err != nil {
		return nil, err
	}
	for range header.Count {
		var index types.BlobIndex
		if err := binary.Read(r, binary.BigEndian, &index); err != nil {
			return nil, err
		}
		if index.Type != types.CSSLOT_CODEDIRECTORY {
			continue
		}
		var blob types.BlobHeader
		if _, err := binary.Decode(area[min(int(index.Offset), len(area)):], binary.BigEndian, &blob); err != nil {
			return nil, err
		}
		if end := uint64(index.Offset) + uint64(blob.Length); blob.Length > hashOffsetAt+4 && end <= uint64(len(area)) {
			return bytes.Clone(area[index.Offset:end]), nil
		}
		break
	}
	return nil, errors.New("the signature has no code directory")
}

// The operations of a requirement, from requirement.h of Apple's Security framework.
const (
	requireIdentifier  = 2
	requireCertificate = 4
	requireBoth        = 6
)

// requirement is the set with the one designated requirement `identifier "…" and certificate leaf = H"…"`, as codesign writes it for such a certificate.
func (s macSigner) requirement() types.Blob {
	word := binary.BigEndian.AppendUint32
	text := func(b, data []byte) []byte {
		b = append(word(b, uint32(len(data))), data...)
		return append(b, make([]byte, -len(data)&3)...)
	}
	certificate := sha1.Sum(s.cert.Raw) // the hash that this operation is defined with
	expression := word(nil, 1)          // the kind of requirement: an expression
	expression = word(expression, requireBoth)
	expression = text(word(expression, requireIdentifier), []byte(macIdentifier))
	expression = word(expression, requireCertificate)
	expression = text(word(expression, 0), certificate[:]) // certificate 0 is the leaf
	const headers = 8 + 4 + 8                              // of the set, its count and its one entry
	set := word(nil, 1)
	set = word(set, uint32(types.DesignatedRequirementType))
	set = word(set, headers)
	set = word(set, uint32(types.MAGIC_REQUIREMENT))
	set = word(set, uint32(8+len(expression)))
	return types.NewBlob(types.MAGIC_REQUIREMENTS, append(set, expression...))
}
