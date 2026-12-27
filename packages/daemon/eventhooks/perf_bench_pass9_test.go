//go:build !js

package eventhooks

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func BenchmarkPass9FollowerPoll_Idle(b *testing.B) {
	dir := b.TempDir()
	path := filepath.Join(dir, "events.jsonl")
	cursor := path + ".cursor"
	now := time.Now().UTC()
	body, _ := json.Marshal(protocol.HookEvent{ID: "ev-0", Type: protocol.HookSessionFinished, Time: now, ServerID: "srv-1", Sequence: 1})
	line, _ := json.Marshal(receivedLine{Body: string(body)})
	if err := os.WriteFile(path, append(line, '\n'), 0o600); err != nil {
		b.Fatal(err)
	}
	f, err := OpenFollower(path, cursor)
	if err != nil {
		b.Fatal(err)
	}
	defer f.Close()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := f.Poll(now, func(FollowedEvent) error { return nil }); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkPass9FollowerReadOn_50Events(b *testing.B) {
	dir := b.TempDir()
	path := filepath.Join(dir, "events.jsonl")
	now := time.Now().UTC()
	var buf []byte
	for i := 0; i < 50; i++ {
		body, _ := json.Marshal(protocol.HookEvent{
			ID:       fmt.Sprintf("ev-%d", i),
			Type:     protocol.HookSessionFinished,
			Time:     now,
			ServerID: "srv-1",
			Sequence: int64(i + 1),
			Summary:  "Session finished turn cleanly",
		})
		line, _ := json.Marshal(receivedLine{Body: string(body)})
		buf = append(buf, line...)
		buf = append(buf, '\n')
	}
	if err := os.WriteFile(path, buf, 0o600); err != nil {
		b.Fatal(err)
	}
	fh, err := os.Open(path)
	if err != nil {
		b.Fatal(err)
	}
	defer fh.Close()
	f := &Follower{file: fh}

	b.SetBytes(int64(len(buf)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		f.offset = 0
		lines, err := f.readOn()
		if err != nil || len(lines) != 50 {
			b.Fatalf("readOn: err=%v len=%d", err, len(lines))
		}
	}
}
