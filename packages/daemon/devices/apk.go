//go:build !js

package devices

import (
	"archive/zip"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"unicode/utf16"
)

const (
	maxManifestBytes = 4 << 20

	resStringPoolType    = 0x0001
	resXMLType           = 0x0003
	resXMLStartElement   = 0x0102
	resXMLResourceMap    = 0x0180
	attrResIDDebuggable  = 0x0101000f
	androidXMLNamespace  = "http://schemas.android.com/apk/res/android"
	typedValueIntDec     = 0x10
	typedValueIntBoolean = 0x12
	stringPoolUTF8Flag   = 1 << 8
)

// apkDebuggable reports whether the APK's AndroidManifest.xml sets android:debuggable="true" on <application>.
func apkDebuggable(path string) (bool, error) {
	zr, err := zip.OpenReader(path)
	if err != nil {
		return false, fmt.Errorf("open apk: %w", err)
	}
	defer zr.Close()
	for _, f := range zr.File {
		if f.Name != "AndroidManifest.xml" {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return false, fmt.Errorf("open AndroidManifest.xml: %w", err)
		}
		defer rc.Close()
		data, err := io.ReadAll(io.LimitReader(rc, maxManifestBytes+1))
		if err != nil {
			return false, fmt.Errorf("read AndroidManifest.xml: %w", err)
		}
		if len(data) > maxManifestBytes {
			return false, errors.New("AndroidManifest.xml is too large")
		}
		return manifestDebuggable(data)
	}
	return false, errors.New("AndroidManifest.xml not found in APK")
}

// manifestDebuggable parses a compiled Android Binary XML (AXML) manifest and returns true when <application android:debuggable="true"> is present.
func manifestDebuggable(data []byte) (bool, error) {
	if len(data) < 8 {
		return false, errors.New("AndroidManifest.xml is truncated")
	}
	if binary.LittleEndian.Uint16(data[0:2]) != resXMLType {
		return false, errors.New("AndroidManifest.xml is not binary AXML")
	}
	headerSize := int(binary.LittleEndian.Uint16(data[2:4]))
	totalSize := int(binary.LittleEndian.Uint32(data[4:8]))
	if headerSize < 8 || headerSize > len(data) || totalSize < headerSize || totalSize > len(data) {
		return false, errors.New("AndroidManifest.xml has an invalid header")
	}

	var stringsPool []string
	var resMap []uint32

	for off := headerSize; off+8 <= totalSize; {
		chunkType := binary.LittleEndian.Uint16(data[off : off+2])
		chunkHeader := int(binary.LittleEndian.Uint16(data[off+2 : off+4]))
		chunkSize := int(binary.LittleEndian.Uint32(data[off+4 : off+8]))
		if chunkHeader < 8 || chunkSize < chunkHeader || off+chunkSize > totalSize {
			return false, errors.New("AndroidManifest.xml has a corrupt chunk")
		}
		chunk := data[off : off+chunkSize]
		switch chunkType {
		case resStringPoolType:
			var err error
			stringsPool, err = parseAXMLStringPool(chunk, chunkHeader)
			if err != nil {
				return false, err
			}
		case resXMLResourceMap:
			body := chunk[chunkHeader:]
			n := len(body) / 4
			resMap = make([]uint32, n)
			for i := range n {
				resMap[i] = binary.LittleEndian.Uint32(body[i*4:])
			}
		case resXMLStartElement:
			if found, debuggable, err := parseStartElementDebuggable(chunk, chunkHeader, stringsPool, resMap); err != nil {
				return false, err
			} else if found {
				return debuggable, nil
			}
		}
		off += chunkSize
	}
	return false, nil
}

func parseAXMLStringPool(chunk []byte, headerSize int) ([]string, error) {
	if len(chunk) < 28 || headerSize < 28 {
		return nil, errors.New("AXML string pool header is truncated")
	}
	stringCount := int(binary.LittleEndian.Uint32(chunk[8:12]))
	flags := binary.LittleEndian.Uint32(chunk[16:20])
	stringsStart := int(binary.LittleEndian.Uint32(chunk[20:24]))
	if stringCount < 0 || headerSize+stringCount*4 > len(chunk) || stringsStart > len(chunk) {
		return nil, errors.New("AXML string pool offsets are out of bounds")
	}
	utf8Encoded := flags&stringPoolUTF8Flag != 0
	out := make([]string, stringCount)
	for i := range stringCount {
		rel := int(binary.LittleEndian.Uint32(chunk[headerSize+i*4:]))
		pos := stringsStart + rel
		if pos < stringsStart || pos >= len(chunk) {
			return nil, errors.New("AXML string entry is out of bounds")
		}
		if utf8Encoded {
			_, n1, ok := readAXMLUTF8Len(chunk[pos:])
			if !ok {
				return nil, errors.New("AXML UTF-8 string length is invalid")
			}
			pos += n1
			byteLen, n2, ok := readAXMLUTF8Len(chunk[pos:])
			if !ok || pos+n2+byteLen > len(chunk) {
				return nil, errors.New("AXML UTF-8 string data is truncated")
			}
			out[i] = string(chunk[pos+n2 : pos+n2+byteLen])
		} else {
			charLen, n, ok := readAXMLUTF16Len(chunk[pos:])
			if !ok || pos+n+charLen*2 > len(chunk) {
				return nil, errors.New("AXML UTF-16 string data is truncated")
			}
			units := make([]uint16, charLen)
			base := pos + n
			for j := range charLen {
				units[j] = binary.LittleEndian.Uint16(chunk[base+j*2:])
			}
			out[i] = string(utf16.Decode(units))
		}
	}
	return out, nil
}

func readAXMLUTF8Len(b []byte) (length, consumed int, ok bool) {
	if len(b) < 1 {
		return 0, 0, false
	}
	if b[0]&0x80 == 0 {
		return int(b[0]), 1, true
	}
	if len(b) < 2 {
		return 0, 0, false
	}
	return int(b[0]&0x7f)<<8 | int(b[1]), 2, true
}

func readAXMLUTF16Len(b []byte) (length, consumed int, ok bool) {
	if len(b) < 2 {
		return 0, 0, false
	}
	v := uint32(binary.LittleEndian.Uint16(b))
	if v&0x8000 == 0 {
		return int(v), 2, true
	}
	if len(b) < 4 {
		return 0, 0, false
	}
	lo := uint32(binary.LittleEndian.Uint16(b[2:4]))
	return int(((v & 0x7fff) << 16) | lo), 4, true
}

func parseStartElementDebuggable(chunk []byte, headerSize int, pool []string, resMap []uint32) (found, debuggable bool, err error) {
	ext := chunk[headerSize:]
	if len(ext) < 20 {
		return false, false, errors.New("AXML start element is truncated")
	}
	nameIdx := int(int32(binary.LittleEndian.Uint32(ext[4:8])))
	if nameIdx < 0 || nameIdx >= len(pool) || pool[nameIdx] != "application" {
		return false, false, nil
	}
	attrStart := int(binary.LittleEndian.Uint16(ext[8:10]))
	attrSize := int(binary.LittleEndian.Uint16(ext[10:12]))
	attrCount := int(binary.LittleEndian.Uint16(ext[12:14]))
	if attrSize < 20 || attrStart+attrCount*attrSize > len(ext) {
		return false, false, errors.New("AXML attribute table is truncated")
	}
	for i := range attrCount {
		attr := ext[attrStart+i*attrSize : attrStart+(i+1)*attrSize]
		nsIdx := int(int32(binary.LittleEndian.Uint32(attr[0:4])))
		attrNameIdx := int(int32(binary.LittleEndian.Uint32(attr[4:8])))
		isDebuggableAttr := false
		if attrNameIdx >= 0 && attrNameIdx < len(resMap) && resMap[attrNameIdx] == attrResIDDebuggable {
			isDebuggableAttr = true
		} else if attrNameIdx >= 0 && attrNameIdx < len(pool) && pool[attrNameIdx] == "debuggable" {
			if nsIdx >= 0 && nsIdx < len(pool) && pool[nsIdx] == androidXMLNamespace {
				isDebuggableAttr = true
			}
		}
		if !isDebuggableAttr {
			continue
		}
		dataType := attr[15]
		dataVal := binary.LittleEndian.Uint32(attr[16:20])
		if dataType == typedValueIntBoolean || dataType == typedValueIntDec {
			return true, dataVal != 0, nil
		}
		return true, false, nil
	}
	return true, false, nil
}
