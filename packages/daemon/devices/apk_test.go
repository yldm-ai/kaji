//go:build !js

package devices

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
	"unicode/utf16"
)

// buildTestAXML constructs a minimal valid Android Binary XML manifest for testing.
func buildTestAXML(t *testing.T, utf8Pool bool, includeResMap bool, hasDebuggable bool, debuggable bool) []byte {
	t.Helper()
	poolStrings := []string{
		"debuggable",
		androidXMLNamespace,
		"application",
	}

	// String pool chunk.
	var strData bytes.Buffer
	offsets := make([]uint32, len(poolStrings))
	for i, s := range poolStrings {
		offsets[i] = uint32(strData.Len())
		if utf8Pool {
			strData.WriteByte(byte(len(s)))
			strData.WriteByte(byte(len(s)))
			strData.WriteString(s)
			strData.WriteByte(0)
		} else {
			units := utf16.Encode([]rune(s))
			_ = binary.Write(&strData, binary.LittleEndian, uint16(len(units)))
			for _, u := range units {
				_ = binary.Write(&strData, binary.LittleEndian, u)
			}
			_ = binary.Write(&strData, binary.LittleEndian, uint16(0))
		}
	}
	for strData.Len()%4 != 0 {
		strData.WriteByte(0)
	}
	var sp bytes.Buffer
	stringsStart := uint32(28 + len(poolStrings)*4)
	spSize := stringsStart + uint32(strData.Len())
	flags := uint32(0)
	if utf8Pool {
		flags = stringPoolUTF8Flag
	}
	_ = binary.Write(&sp, binary.LittleEndian, uint16(resStringPoolType))
	_ = binary.Write(&sp, binary.LittleEndian, uint16(28))
	_ = binary.Write(&sp, binary.LittleEndian, spSize)
	_ = binary.Write(&sp, binary.LittleEndian, uint32(len(poolStrings)))
	_ = binary.Write(&sp, binary.LittleEndian, uint32(0)) // styleCount
	_ = binary.Write(&sp, binary.LittleEndian, flags)
	_ = binary.Write(&sp, binary.LittleEndian, stringsStart)
	_ = binary.Write(&sp, binary.LittleEndian, uint32(0)) // stylesStart
	for _, off := range offsets {
		_ = binary.Write(&sp, binary.LittleEndian, off)
	}
	sp.Write(strData.Bytes())

	// Optional resource map chunk.
	var rm bytes.Buffer
	if includeResMap {
		_ = binary.Write(&rm, binary.LittleEndian, uint16(resXMLResourceMap))
		_ = binary.Write(&rm, binary.LittleEndian, uint16(8))
		_ = binary.Write(&rm, binary.LittleEndian, uint32(12))
		_ = binary.Write(&rm, binary.LittleEndian, uint32(attrResIDDebuggable))
	}

	// Start element chunk for <application>.
	var elem bytes.Buffer
	attrCount := uint16(0)
	if hasDebuggable {
		attrCount = 1
	}
	elemSize := uint32(16 + 20 + int(attrCount)*20)
	_ = binary.Write(&elem, binary.LittleEndian, uint16(resXMLStartElement))
	_ = binary.Write(&elem, binary.LittleEndian, uint16(16))
	_ = binary.Write(&elem, binary.LittleEndian, elemSize)
	_ = binary.Write(&elem, binary.LittleEndian, uint32(1))          // lineNumber
	_ = binary.Write(&elem, binary.LittleEndian, uint32(0xffffffff)) // comment
	_ = binary.Write(&elem, binary.LittleEndian, uint32(0xffffffff)) // ns
	_ = binary.Write(&elem, binary.LittleEndian, uint32(2))          // name = "application"
	_ = binary.Write(&elem, binary.LittleEndian, uint16(20))         // attributeStart
	_ = binary.Write(&elem, binary.LittleEndian, uint16(20))         // attributeSize
	_ = binary.Write(&elem, binary.LittleEndian, attrCount)
	_ = binary.Write(&elem, binary.LittleEndian, uint16(0)) // idIndex
	_ = binary.Write(&elem, binary.LittleEndian, uint16(0)) // classIndex
	_ = binary.Write(&elem, binary.LittleEndian, uint16(0)) // styleIndex
	if hasDebuggable {
		val := uint32(0)
		if debuggable {
			val = 0xffffffff
		}
		_ = binary.Write(&elem, binary.LittleEndian, uint32(1))          // ns = androidXMLNamespace
		_ = binary.Write(&elem, binary.LittleEndian, uint32(0))          // name = "debuggable"
		_ = binary.Write(&elem, binary.LittleEndian, uint32(0xffffffff)) // rawValue
		_ = binary.Write(&elem, binary.LittleEndian, uint16(8))          // typedValue.size
		elem.WriteByte(0)                                                // res0
		elem.WriteByte(typedValueIntBoolean)                             // dataType
		_ = binary.Write(&elem, binary.LittleEndian, val)                // data
	}

	var doc bytes.Buffer
	total := uint32(8 + sp.Len() + rm.Len() + elem.Len())
	_ = binary.Write(&doc, binary.LittleEndian, uint16(resXMLType))
	_ = binary.Write(&doc, binary.LittleEndian, uint16(8))
	_ = binary.Write(&doc, binary.LittleEndian, total)
	doc.Write(sp.Bytes())
	doc.Write(rm.Bytes())
	doc.Write(elem.Bytes())
	return doc.Bytes()
}

func writeTestAPK(t *testing.T, manifest []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "app.apk")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	if manifest != nil {
		w, err := zw.Create("AndroidManifest.xml")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(manifest); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestAPKDebuggable(t *testing.T) {
	cases := []struct {
		name          string
		utf8          bool
		resMap        bool
		hasDebuggable bool
		debuggable    bool
		want          bool
	}{
		{"utf16 resource map debuggable true", false, true, true, true, true},
		{"utf8 resource map debuggable true", true, true, true, true, true},
		{"namespace fallback debuggable true", true, false, true, true, true},
		{"debuggable false", true, true, true, false, false},
		{"debuggable omitted", false, true, false, false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			apk := writeTestAPK(t, buildTestAXML(t, tc.utf8, tc.resMap, tc.hasDebuggable, tc.debuggable))
			got, err := apkDebuggable(apk)
			if err != nil {
				t.Fatalf("apkDebuggable: %v", err)
			}
			if got != tc.want {
				t.Fatalf("apkDebuggable = %v, want %v", got, tc.want)
			}
		})
	}

	t.Run("missing manifest", func(t *testing.T) {
		apk := writeTestAPK(t, nil)
		if _, err := apkDebuggable(apk); err == nil {
			t.Fatal("expected error for APK without AndroidManifest.xml")
		}
	})
	t.Run("plain text manifest rejected", func(t *testing.T) {
		apk := writeTestAPK(t, []byte("<manifest/>"))
		if _, err := apkDebuggable(apk); err == nil {
			t.Fatal("expected error for non-AXML manifest")
		}
	})
}
