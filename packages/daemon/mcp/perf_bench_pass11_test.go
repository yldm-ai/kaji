//go:build !js

package mcp

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
)

func buildSampleDashboardHTML(rows int, withImg bool) string {
	var sb strings.Builder
	sb.WriteString(`<!DOCTYPE html><html lang="en"><head><meta charset="utf-8"><title>Dashboard</title><style>body{font-family:sans-serif}.row{display:flex}</style></head><body><div class="container"><h1>Metrics</h1>`)
	if withImg {
		sb.WriteString(`<img src="chart.png" alt="chart" width="400">`)
	}
	sb.WriteString(`<table><thead><tr><th>Service</th><th>P50</th><th>P99</th><th>Status</th></tr></thead><tbody>`)
	for i := range rows {
		fmt.Fprintf(&sb, `<tr class="row" data-id="%d"><td class="name">service-%d</td><td class="num">%d.2ms</td><td class="num">%d.8ms</td><td><span class="badge ok">healthy</span></td></tr>`, i, i, 10+i%50, 40+i%120)
	}
	sb.WriteString(`</tbody></table><svg viewBox="0 0 100 100">`)
	for i := range rows {
		fmt.Fprintf(&sb, `<rect x="%d" y="10" width="2" height="%d" fill="#4f46e5"/>`, i%100, 20+i%60)
	}
	sb.WriteString(`</svg></div></body></html>`)
	return sb.String()
}

func BenchmarkPass11BuildVisualPage_DashboardHTML(b *testing.B) {
	root := b.TempDir()
	src := buildSampleDashboardHTML(250, false)
	b.SetBytes(int64(len(src)))
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		page, err := buildVisualPage(src, root, root)
		if err != nil || len(page.HTML) <= len(src) {
			b.Fatalf("buildVisualPage failed: err=%v len=%d", err, len(page.HTML))
		}
	}
}

func BenchmarkPass11BuildVisualPage_WithLocalImage(b *testing.B) {
	root := b.TempDir()
	imgData := append(append([]byte(nil), pngHeader...), bytes.Repeat([]byte{0x42}, 32*1024)...)
	writeFile(&testing.T{}, root+"/chart.png", imgData)
	src := buildSampleDashboardHTML(100, true)
	b.SetBytes(int64(len(src) + len(imgData)))
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		page, err := buildVisualPage(src, root, root)
		if err != nil || page.Files != 1 {
			b.Fatalf("buildVisualPage failed: err=%v files=%d", err, page.Files)
		}
	}
}
