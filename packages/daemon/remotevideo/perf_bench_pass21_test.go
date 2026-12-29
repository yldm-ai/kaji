//go:build !js && !ios && !android

package remotevideo

import (
	"fmt"
	"strings"
	"testing"
)

func BenchmarkRemoteVideo_ReadResults(b *testing.B) {
	var sb strings.Builder
	for i := range 100 {
		if i%5 == 0 {
			fmt.Fprintf(&sb, `{"session":%d,"reason":"encoder exited with status 1"}`+"\n", i+1)
		} else {
			fmt.Fprintf(&sb, `{"session":%d}`+"\n", i+1)
		}
	}
	payload := sb.String()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		w := &worker{results: make(map[uint32]chan string, 100)}
		for i := range 100 {
			w.results[uint32(i+1)] = make(chan string, 1)
		}
		w.readResults(strings.NewReader(payload))
	}
}
