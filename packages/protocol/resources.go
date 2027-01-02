package protocol

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"strconv"
	"strings"
	"time"

	jsonv2 "github.com/go-json-experiment/json"
	"github.com/go-json-experiment/json/jsontext"
)

// Host status and resource pressure: a read-only per-machine status queried when hosts are listed (Cindy device-link machineStatus.ts), the memory and CPU each session, terminal and script process tree uses (Orca resource manager), and the host pressure notice pushed when memory, disk or CPU runs short (T3 Code resourceTelemetry).
const (
	MsgMachineStatusReq      = "machine.status.request"
	MsgMachineStatusResp     = "machine.status.response"
	MsgResourcesSnapshotReq  = "resources.snapshot.request"
	MsgResourcesSnapshotResp = "resources.snapshot.response"
	MsgResourcesEndReq       = "resources.end.request"
	MsgResourcesEndResp      = "resources.end.response"
	MsgHostPressureEvent     = "host.pressure"
)

// MachineStatus reports facts about the daemon's machine; the client or session decides how to use them. A nil field is unknown on this platform or could not be read; it is never faked.
type MachineStatus struct {
	Cores int `json:"cores"`
	// CPUBusyPercent is the share of all cores busy since the host's previous reading, a window of a quarter second to about a minute.
	CPUBusyPercent *float64 `json:"cpuBusyPercent"`
	// CPUStolenPercent is the part of CPUBusyPercent that a virtual machine wanted and did not get, because its host gave the time to others or a cloud machine has used up its CPU credits.
	CPUStolenPercent *float64 `json:"cpuStolenPercent,omitempty"`
	// CPUSystemPercent is the part of CPUBusyPercent that the system itself used, not the programs.
	CPUSystemPercent *float64 `json:"cpuSystemPercent,omitempty"`
	// Load1 is the one-minute load average; nil on Windows.
	Load1 *float64 `json:"load1"`
	// Load5 and Load15 are the load averages of five and fifteen minutes, known where Load1 is.
	Load5  *float64 `json:"load5,omitempty"`
	Load15 *float64 `json:"load15,omitempty"`
	// MemoryTotal and MemoryAvailable are bytes; available includes reclaimable cache.
	MemoryTotal     *uint64 `json:"memoryTotal"`
	MemoryAvailable *uint64 `json:"memoryAvailable"`
	// SwapUsed is the memory moved to the disk, in bytes.
	SwapUsed *uint64      `json:"swapUsed,omitempty"`
	Disks    []DiskStatus `json:"disks,omitempty"`
	// DiskTraffic is what all disks read and write, and NetworkTraffic what the network interfaces receive and send. Both are nil until there is an earlier reading to compare with.
	DiskTraffic    *Traffic `json:"diskTraffic,omitempty"`
	NetworkTraffic *Traffic `json:"networkTraffic,omitempty"`
	OnBattery      *bool    `json:"onBattery"`
	// IdleSeconds is the time since the last keyboard or mouse input, which tells whether someone is using the machine.
	IdleSeconds     *int64    `json:"idleSeconds"`
	RunningSessions int       `json:"runningSessions"`
	CollectedAt     time.Time `json:"collectedAt"`
}

// Traffic is how many bytes per second come in (read, received) and go out (written, sent).
type Traffic struct {
	In  float64 `json:"in"`
	Out float64 `json:"out"`
}

// Disk roles: the volume holding the user's home directory and any other volume holding workspaces.
const (
	DiskRoleHome       = "home"
	DiskRoleWorkspaces = "workspaces"
)

// DiskStatus is the free (available to the daemon's user) and total bytes of one volume.
type DiskStatus struct {
	Role  string `json:"role"`
	Path  string `json:"path"`
	Free  uint64 `json:"free"`
	Total uint64 `json:"total"`
}

// LowestDiskFree returns the disk with the least free space, if any was read.
func (m MachineStatus) LowestDiskFree() (DiskStatus, bool) {
	var out DiskStatus
	found := false
	for _, d := range m.Disks {
		if d.Total == 0 {
			continue
		}
		if !found || d.Free < out.Free {
			out, found = d, true
		}
	}
	return out, found
}

type machineStatusScalars struct {
	cpuBusy   float64
	cpuStolen float64
	cpuSystem float64
	load1     float64
	load5     float64
	load15    float64
	memTotal  uint64
	memAvail  uint64
	swapUsed  uint64
	onBattery bool
	idle      int64
	disks     Traffic
	network   Traffic
}

type machineStatusDecoder struct {
	out     MachineStatus
	scalars *machineStatusScalars
}

func (d *machineStatusDecoder) ensureScalars() *machineStatusScalars {
	if d.scalars == nil {
		d.scalars = &machineStatusScalars{}
	}
	return d.scalars
}

func matchMachineStatusField(rawKey jsontext.Value, keyBuf []byte) (uint8, error) {
	switch string(rawKey) {
	case `"cores"`:
		return 1, nil
	case `"cpuBusyPercent"`:
		return 2, nil
	case `"cpuStolenPercent"`:
		return 3, nil
	case `"load1"`:
		return 4, nil
	case `"memoryTotal"`:
		return 5, nil
	case `"memoryAvailable"`:
		return 6, nil
	case `"onBattery"`:
		return 7, nil
	case `"idleSeconds"`:
		return 8, nil
	case `"runningSessions"`:
		return 9, nil
	case `"collectedAt"`:
		return 10, nil
	case `"disks"`:
		return 11, nil
	case `"cpuSystemPercent"`:
		return 12, nil
	case `"load5"`:
		return 13, nil
	case `"load15"`:
		return 14, nil
	case `"swapUsed"`:
		return 15, nil
	case `"diskTraffic"`:
		return 16, nil
	case `"networkTraffic"`:
		return 17, nil
	}
	if bytes.IndexByte(rawKey, '\\') < 0 {
		return 0, nil
	}
	kb, err := jsontext.AppendUnquote(keyBuf[:0], rawKey)
	if err != nil {
		return 0, err
	}
	switch string(kb) {
	case "cores":
		return 1, nil
	case "cpuBusyPercent":
		return 2, nil
	case "cpuStolenPercent":
		return 3, nil
	case "load1":
		return 4, nil
	case "memoryTotal":
		return 5, nil
	case "memoryAvailable":
		return 6, nil
	case "onBattery":
		return 7, nil
	case "idleSeconds":
		return 8, nil
	case "runningSessions":
		return 9, nil
	case "collectedAt":
		return 10, nil
	case "disks":
		return 11, nil
	case "cpuSystemPercent":
		return 12, nil
	case "load5":
		return 13, nil
	case "load15":
		return 14, nil
	case "swapUsed":
		return 15, nil
	case "diskTraffic":
		return 16, nil
	case "networkTraffic":
		return 17, nil
	}
	return 0, nil
}

func decodeJSONInt(dec *jsontext.Decoder) (int, bool, error) {
	if dec.PeekKind() != '0' {
		return 0, false, dec.SkipValue()
	}
	val, err := dec.ReadValue()
	if err != nil {
		return 0, false, err
	}
	if bytes.IndexAny(val, ".eE") < 0 {
		n, perr := strconv.Atoi(string(val))
		return n, perr == nil, nil
	}
	var n int
	return n, jsonv2.Unmarshal(val, &n, protoJSONUnmarshalOpts) == nil, nil
}

func decodeJSONFloat64(dec *jsontext.Decoder) (float64, bool, error) {
	if dec.PeekKind() != '0' {
		return 0, false, dec.SkipValue()
	}
	tok, err := dec.ReadToken()
	if err != nil {
		return 0, false, err
	}
	f, ferr := tok.Float()
	if ferr != nil || math.IsInf(f, 0) || math.IsNaN(f) {
		return 0, false, nil
	}
	return f, true, nil
}

func decodeJSONUint64(dec *jsontext.Decoder) (uint64, bool, error) {
	if dec.PeekKind() != '0' {
		return 0, false, dec.SkipValue()
	}
	val, err := dec.ReadValue()
	if err != nil {
		return 0, false, err
	}
	if bytes.IndexAny(val, ".eE") < 0 {
		n, perr := strconv.ParseUint(string(val), 10, 64)
		return n, perr == nil, nil
	}
	var n uint64
	return n, jsonv2.Unmarshal(val, &n, protoJSONUnmarshalOpts) == nil, nil
}

func decodeJSONInt64(dec *jsontext.Decoder) (int64, bool, error) {
	if dec.PeekKind() != '0' {
		return 0, false, dec.SkipValue()
	}
	val, err := dec.ReadValue()
	if err != nil {
		return 0, false, err
	}
	if bytes.IndexAny(val, ".eE") < 0 {
		n, perr := strconv.ParseInt(string(val), 10, 64)
		return n, perr == nil, nil
	}
	var n int64
	return n, jsonv2.Unmarshal(val, &n, protoJSONUnmarshalOpts) == nil, nil
}

func decodeJSONTraffic(dec *jsontext.Decoder) (Traffic, bool, error) {
	if dec.PeekKind() != '{' {
		return Traffic{}, false, dec.SkipValue()
	}
	val, err := dec.ReadValue()
	if err != nil {
		return Traffic{}, false, err
	}
	var t Traffic
	ok := jsonv2.Unmarshal(val, &t, protoJSONUnmarshalOpts) == nil
	return t, ok, nil
}

func (d *machineStatusDecoder) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	if dec.PeekKind() == 'n' {
		_, err := dec.ReadToken()
		return err
	}
	tok, err := dec.ReadToken()
	if err != nil {
		return err
	}
	if tok.Kind() != '{' {
		return errors.New("machine status must be a JSON object")
	}
	var keyBuf [32]byte
	for dec.PeekKind() != '}' {
		rawKey, err := dec.ReadValue()
		if err != nil {
			return err
		}
		field, err := matchMachineStatusField(rawKey, keyBuf[:0])
		if err != nil {
			return err
		}
		switch field {
		case 1:
			d.out.Cores = 0
			if v, ok, err := decodeJSONInt(dec); err != nil {
				return err
			} else if ok {
				d.out.Cores = v
			}
		case 2:
			d.out.CPUBusyPercent = nil
			if v, ok, err := decodeJSONFloat64(dec); err != nil {
				return err
			} else if ok {
				s := d.ensureScalars()
				s.cpuBusy = v
				d.out.CPUBusyPercent = &s.cpuBusy
			}
		case 3:
			d.out.CPUStolenPercent = nil
			if v, ok, err := decodeJSONFloat64(dec); err != nil {
				return err
			} else if ok {
				s := d.ensureScalars()
				s.cpuStolen = v
				d.out.CPUStolenPercent = &s.cpuStolen
			}
		case 4:
			d.out.Load1 = nil
			if v, ok, err := decodeJSONFloat64(dec); err != nil {
				return err
			} else if ok {
				s := d.ensureScalars()
				s.load1 = v
				d.out.Load1 = &s.load1
			}
		case 5:
			d.out.MemoryTotal = nil
			if v, ok, err := decodeJSONUint64(dec); err != nil {
				return err
			} else if ok {
				s := d.ensureScalars()
				s.memTotal = v
				d.out.MemoryTotal = &s.memTotal
			}
		case 6:
			d.out.MemoryAvailable = nil
			if v, ok, err := decodeJSONUint64(dec); err != nil {
				return err
			} else if ok {
				s := d.ensureScalars()
				s.memAvail = v
				d.out.MemoryAvailable = &s.memAvail
			}
		case 7:
			d.out.OnBattery = nil
			if k := dec.PeekKind(); k == 't' || k == 'f' {
				vTok, err := dec.ReadToken()
				if err != nil {
					return err
				}
				s := d.ensureScalars()
				s.onBattery = vTok.Bool()
				d.out.OnBattery = &s.onBattery
			} else if err := dec.SkipValue(); err != nil {
				return err
			}
		case 8:
			d.out.IdleSeconds = nil
			if v, ok, err := decodeJSONInt64(dec); err != nil {
				return err
			} else if ok {
				s := d.ensureScalars()
				s.idle = v
				d.out.IdleSeconds = &s.idle
			}
		case 9:
			d.out.RunningSessions = 0
			if v, ok, err := decodeJSONInt(dec); err != nil {
				return err
			} else if ok {
				d.out.RunningSessions = v
			}
		case 10:
			d.out.CollectedAt = time.Time{}
			if dec.PeekKind() == '"' {
				val, err := dec.ReadValue()
				if err != nil {
					return err
				}
				var t time.Time
				if jsonv2.Unmarshal(val, &t, protoJSONUnmarshalOpts) == nil {
					d.out.CollectedAt = t
				}
			} else if err := dec.SkipValue(); err != nil {
				return err
			}
		case 11:
			d.out.Disks = nil
			if dec.PeekKind() == '[' {
				if _, err := dec.ReadToken(); err != nil {
					return err
				}
				for dec.PeekKind() != ']' {
					val, err := dec.ReadValue()
					if err != nil {
						return err
					}
					var ds DiskStatus
					if jsonv2.Unmarshal(val, &ds, protoJSONUnmarshalOpts) == nil {
						d.out.Disks = append(d.out.Disks, ds)
					}
				}
				if _, err := dec.ReadToken(); err != nil {
					return err
				}
			} else if err := dec.SkipValue(); err != nil {
				return err
			}
		case 12:
			d.out.CPUSystemPercent = nil
			if v, ok, err := decodeJSONFloat64(dec); err != nil {
				return err
			} else if ok {
				s := d.ensureScalars()
				s.cpuSystem = v
				d.out.CPUSystemPercent = &s.cpuSystem
			}
		case 13:
			d.out.Load5 = nil
			if v, ok, err := decodeJSONFloat64(dec); err != nil {
				return err
			} else if ok {
				s := d.ensureScalars()
				s.load5 = v
				d.out.Load5 = &s.load5
			}
		case 14:
			d.out.Load15 = nil
			if v, ok, err := decodeJSONFloat64(dec); err != nil {
				return err
			} else if ok {
				s := d.ensureScalars()
				s.load15 = v
				d.out.Load15 = &s.load15
			}
		case 15:
			d.out.SwapUsed = nil
			if v, ok, err := decodeJSONUint64(dec); err != nil {
				return err
			} else if ok {
				s := d.ensureScalars()
				s.swapUsed = v
				d.out.SwapUsed = &s.swapUsed
			}
		case 16:
			d.out.DiskTraffic = nil
			if v, ok, err := decodeJSONTraffic(dec); err != nil {
				return err
			} else if ok {
				s := d.ensureScalars()
				s.disks = v
				d.out.DiskTraffic = &s.disks
			}
		case 17:
			d.out.NetworkTraffic = nil
			if v, ok, err := decodeJSONTraffic(dec); err != nil {
				return err
			} else if ok {
				s := d.ensureScalars()
				s.network = v
				d.out.NetworkTraffic = &s.network
			}
		default:
			if err := dec.SkipValue(); err != nil {
				return err
			}
		}
	}
	_, err = dec.ReadToken()
	return err
}

// ParseMachineStatus decodes a machine.status response one field at a time, so a field of an unexpected type becomes nil instead of failing the whole status and fields a newer peer adds are ignored.
func ParseMachineStatus(raw json.RawMessage) (MachineStatus, error) {
	var dec machineStatusDecoder
	if err := jsonv2.Unmarshal(raw, &dec, protoJSONUnmarshalOpts); err != nil {
		return MachineStatus{}, err
	}
	return dec.out, nil
}

// IsUnsupportedRPCError reports whether err is a daemon's answer to a request type it does not know, which means the peer runs an older Kaji that needs an update.
func IsUnsupportedRPCError(err error) bool {
	return err != nil && strings.Contains(err.Error(), "unsupported RPC")
}

// Resource owner kinds: what started a process tree.
const (
	ResourceKindSession  = "session"
	ResourceKindTerminal = "terminal"
	ResourceKindScript   = "script"
)

// ResourceUsage is the memory and CPU of one process tree Kaji started for a session, terminal or script.
type ResourceUsage struct {
	Kind        string `json:"kind"`
	ID          string `json:"id"`
	Name        string `json:"name"`
	WorkspaceID string `json:"workspaceId,omitempty"`
	Cwd         string `json:"cwd,omitempty"`
	// PID is the root process of the tree; resources.end only stops the owner while it still has this root.
	PID       int `json:"pid"`
	Processes int `json:"processes"`
	// MemoryBytes is the resident memory of every process in the tree.
	MemoryBytes uint64 `json:"memoryBytes"`
	// CPUPercent is the CPU the tree used since the previous sample, in percent of one core.
	CPUPercent float64 `json:"cpuPercent"`
}

// ResourcesSnapshot is returned by resources.snapshot.
type ResourcesSnapshot struct {
	Machine     MachineStatus   `json:"machine"`
	Usage       []ResourceUsage `json:"usage"`
	Pressure    *HostPressure   `json:"pressure,omitempty"`
	CollectedAt time.Time       `json:"collectedAt"`
}

// Host pressure kinds, in the order a single notice prefers them when several apply.
const (
	PressureDisk   = "disk"
	PressureMemory = "memory"
	PressureCPU    = "cpu"
)

// Host pressure severities.
const (
	PressureWarning = "warning"
	PressureSevere  = "severe"
)

// HostPressure is the one problem the host pressure notice shows. Since starts the episode: a new episode or a different kind re-shows a dismissed notice.
type HostPressure struct {
	Kind        string     `json:"kind"`
	Severity    string     `json:"severity"`
	Since       time.Time  `json:"since"`
	SevereSince *time.Time `json:"severeSince,omitempty"`
	// Heaviest lists the process trees using the most of the scarce resource, heaviest first; empty for disk, which is not attributed.
	Heaviest []ResourceUsage `json:"heaviest,omitempty"`
}

// HostPressureEvent is pushed as host.pressure whenever a sample finds pressure, and once more with a nil Pressure when it clears.
type HostPressureEvent struct {
	Pressure *HostPressure `json:"pressure"`
}

// ResourcesEndRequest stops one resource owner through its own kill path (session stop, terminal kill, script stop). Kind, ID and WorkspaceID name the owner as the snapshot listed it, and PID must still be its root process.
type ResourcesEndRequest struct {
	Kind        string `json:"kind"`
	ID          string `json:"id"`
	WorkspaceID string `json:"workspaceId,omitempty"`
	PID         int    `json:"pid"`
}
