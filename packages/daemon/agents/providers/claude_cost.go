//go:build !js

package providers

import (
	"bytes"
	"io"
	"os"
	"path/filepath"

	"github.com/tidwall/gjson"
)

// claudeCost turns what a Claude Code process tells it cost into where the session's cost counter stands. A process that resumes or forks a conversation counts on from the cost that the last process before it saved in the transcript, which soFar holds already.
type claudeCost struct {
	soFar float64 // where the session's counter stood when the process started
	saved float64 // what the process counts on from
	told  bool    // the process has told a cost, which showed whether it counts on
}

// newClaudeCost reads what the process of req counts on from. Call it before the process starts, as every process saves its own cost when it ends.
func newClaudeCost(req TurnRequest) claudeCost {
	c := claudeCost{soFar: req.CostSoFar}
	if req.Resume != nil {
		c.saved = claudeSavedCost(filepath.Join(claudeConfigDir(req.Launch), "projects"), req.Resume.ProviderSessionID)
	}
	return c
}

// total is where the session's counter stands once the process tells cost.
func (c *claudeCost) total(cost float64) float64 {
	if cost <= 0 {
		return cost
	}
	if !c.told {
		c.told = true
		// A process that tells less than was saved counted from zero.
		if cost < c.saved {
			c.saved = 0
		}
	}
	return c.soFar + cost - c.saved
}

// claudeSavedCost is the cost that the last process of a conversation saved in its transcript, or 0.
func claudeSavedCost(projects, id string) float64 {
	if id == "" || id != filepath.Base(id) {
		return 0
	}
	dirs, err := os.ReadDir(projects)
	if err != nil {
		return 0
	}
	for _, d := range dirs {
		f, err := os.Open(filepath.Join(projects, d.Name(), id+".jsonl"))
		if err != nil {
			continue
		}
		defer f.Close()
		st, err := f.Stat()
		if err != nil {
			return 0
		}
		return lastClaudeCostState(f, st.Size())
	}
	return 0
}

// claudeCostState starts the line that a process writes when it ends. Inside of a text its quotes would be escaped.
var claudeCostState = []byte(`{"type":"cost-state",`)

// lastClaudeCostState looks from the end, as a long conversation's transcript can have more than a gigabyte.
func lastClaudeCostState(r io.ReaderAt, size int64) float64 {
	const step = 256 << 10
	// Each part reaches into the one after it, so that a mark on their border is found.
	overlap := int64(len(claudeCostState) - 1)
	buf := make([]byte, step+overlap)
	for end := size; end > 0; end -= step {
		start := max(end-step, 0)
		n, err := r.ReadAt(buf[:min(end+overlap, size)-start], start)
		if err != nil && err != io.EOF {
			return 0
		}
		at := bytes.LastIndex(buf[:n], claudeCostState)
		if at < 0 {
			continue
		}
		line := make([]byte, 4<<10)
		n, _ = r.ReadAt(line, start+int64(at))
		return max(gjson.GetBytes(line[:n], "totalCostUSD").Float(), 0)
	}
	return 0
}
