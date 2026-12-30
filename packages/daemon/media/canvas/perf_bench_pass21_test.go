//go:build !js

package canvas

import (
	"sync"
	"testing"
)

type memCanvasStore struct {
	mu   sync.Mutex
	data map[string][]byte
}

func (m *memCanvasStore) SaveCanvas(sessionID string, data []byte) error {
	m.mu.Lock()
	m.data[sessionID] = append([]byte(nil), data...)
	m.mu.Unlock()
	return nil
}

func (m *memCanvasStore) LoadCanvas(sessionID string) ([]byte, error) {
	m.mu.Lock()
	b := m.data[sessionID]
	m.mu.Unlock()
	return b, nil
}

func BenchmarkBoardsSaveLoad(b *testing.B) {
	board := buildPopulatedBoard(b, 32, 3, 15)
	for range 120 {
		board.Step(Tick)
	}
	st := &memCanvasStore{data: map[string][]byte{}}
	boards := NewBoards(st)
	h := &hosted{Board: board, painters: map[string]*Worker{}}
	if err := boards.save("s1", h); err != nil {
		b.Fatal(err)
	}

	b.Run("Save", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if err := boards.save("s1", h); err != nil {
				b.Fatal(err)
			}
		}
	})

	b.Run("Load", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			delete(boards.open, "s1")
			got, err := boards.get("s1")
			if err != nil || got == nil {
				b.Fatalf("get failed: %v", err)
			}
		}
	})
}
