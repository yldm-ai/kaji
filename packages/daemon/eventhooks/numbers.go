//go:build !js

package eventhooks

import (
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"maps"
	"os"

	"github.com/google/uuid"
	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// numberBlock is how many events are sent between two writes of the numbers. After a crash the numbers go on this much further, so that none is used twice.
const numberBlock = 256

// numbers count the events of a stream over the restarts of the daemon.
type numbers struct {
	Stream   string `json:"stream"`
	Sequence int64  `json:"sequence"`
	// Hosts has the last number of each daemon that events were about, by server ID.
	Hosts map[string]int64 `json:"hosts"`
	// Exact says that the sender ended in order, so that these are the last numbers in use. Otherwise up to numberBlock more are.
	Exact bool `json:"exact"`

	// free is how many events may still be numbered before the next write.
	free int
	// used says that this run numbered an event.
	used bool
}

// load reads the numbers of the last run. Without readable ones a new stream begins.
func (n *numbers) load(file string, log *slog.Logger) {
	if file != "" {
		b, err := os.ReadFile(file)
		if err == nil {
			err = json.Unmarshal(b, n)
		}
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			log.Warn("event webhook: read the numbers of the events, so they start again", "error", err)
			*n = numbers{}
		}
	}
	if n.Hosts == nil {
		n.Hosts = map[string]int64{}
	}
	if n.Stream == "" {
		n.Stream, n.Sequence = uuid.NewString(), 0
		clear(n.Hosts)
		return
	}
	if !n.Exact {
		n.Sequence += numberBlock
		for host := range maps.Keys(n.Hosts) {
			n.Hosts[host] += numberBlock
		}
	}
}

// next numbers ev.
func (n *numbers) next(ev *protocol.HookEvent) {
	n.Sequence++
	n.Hosts[ev.ServerID]++
	ev.Stream, ev.Sequence, ev.HostSequence = n.Stream, n.Sequence, n.Hosts[ev.ServerID]
	n.free--
	n.used = true
}

// save writes the numbers when the last written ones no longer cover those in use, or at the end of the sender. It is called before an event that was numbered is sent.
func (n *numbers) save(file string, end bool) error {
	if file == "" || !n.used || !end && n.free > 0 {
		return nil
	}
	n.Exact = end
	b, err := json.Marshal(n)
	if err != nil {
		return err
	}
	if err := config.WriteFileAtomic(file, b, 0o600); err != nil {
		return err
	}
	n.free = numberBlock
	return nil
}
