package studio

import (
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func BenchmarkPass8BuildAudioSheet(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		img := buildAudioSheet()
		if img.Bounds().Empty() {
			b.Fatal("empty")
		}
	}
}

func BenchmarkPass8BuildMarketingSheet(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		img := buildMarketingSheet()
		if img.Bounds().Empty() {
			b.Fatal("empty")
		}
	}
}

func BenchmarkPass8CompanyFilm_SoftwareLobby(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		img := companyFilm(protocol.StudioKindSoftware, "lobby")
		if img.Bounds().Empty() {
			b.Fatal("empty")
		}
	}
}

func BenchmarkPass8CompanyFilm_ContentPlay(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		img := companyFilm(protocol.StudioKindContent, "play")
		if img.Bounds().Empty() {
			b.Fatal("empty")
		}
	}
}

func BenchmarkPass8CompanyMarketing_Agency(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		displayTexCache.Clear()
		tex := workstationDisplay(protocol.StudioKindAgency, "marketing", nil)
		if tex == nil || tex.Image == nil {
			b.Fatal("nil texture")
		}
	}
}
