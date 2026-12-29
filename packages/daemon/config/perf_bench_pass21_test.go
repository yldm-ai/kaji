//go:build !js

package config

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/relay"
)

func BenchmarkConfig_WriteReadPID(b *testing.B) {
	home := b.TempDir()
	m := &Manager{homeDir: home}
	rec := PIDRecord{
		PID:        42424,
		ListenAddr: "127.0.0.1:41932",
		StartedAt:  time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC),
	}
	if err := m.WritePID(rec); err != nil {
		b.Fatal(err)
	}
	b.Run("ReadPID", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			got, err := m.ReadPID()
			if err != nil || got.PID != rec.PID {
				b.Fatalf("ReadPID = %+v, %v", got, err)
			}
		}
	})
}

func BenchmarkConfig_ParseKeypair(b *testing.B) {
	kp, err := relay.GenerateKeyPair()
	if err != nil {
		b.Fatal(err)
	}
	raw := []byte("{\n  \"publicKey\": \"" + relay.EncodeKeyBase64(kp.PublicKey) + "\",\n  \"secretKey\": \"" + relay.EncodeKeyBase64(kp.SecretKey) + "\"\n}")
	b.ReportAllocs()
	for b.Loop() {
		got, err := parseKeypair(raw)
		if err != nil || got.PublicKey != kp.PublicKey {
			b.Fatalf("parseKeypair failed: %v", err)
		}
	}
}
