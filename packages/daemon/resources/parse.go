package resources

import (
	"strconv"
	"strings"
	"time"
)

// parsePmsetOnBattery reads `pmset -g batt`: the first line names the power source.
func parsePmsetOnBattery(out string) (bool, bool) {
	switch {
	case strings.Contains(out, "'Battery Power'"):
		return true, true
	case strings.Contains(out, "'AC Power'"), strings.Contains(out, "'UPS Power'"):
		return false, true
	}
	return false, false
}

// parseIoregIdleSeconds reads HIDIdleTime (nanoseconds since the last keyboard or mouse input) from `ioreg -c IOHIDSystem`.
func parseIoregIdleSeconds(out string) (int64, bool) {
	// Anchor on "IdleTime\" = " rather than leading `"` so SIMD strings.Index skips
	// hundreds of unrelated quoted properties in ioreg output.
	const (
		lead   = `"HID`
		anchor = `IdleTime" = `
	)
	search := 0
	for search < len(out) {
		rel := strings.Index(out[search:], anchor)
		if rel < 0 {
			return 0, false
		}
		pos := search + rel
		if pos >= len(lead) && out[pos-len(lead):pos] == lead {
			s := out[pos+len(anchor):]
			start := 0
			for start < len(s) && (s[start] == ' ' || s[start] == '\t' || s[start] == '\r' || s[start] == '\n') {
				start++
			}
			end := start
			for end < len(s) && s[end] != ' ' && s[end] != '\t' && s[end] != '\r' && s[end] != '\n' {
				end++
			}
			if start == end {
				return 0, false
			}
			ns, err := strconv.ParseInt(s[start:end], 10, 64)
			if err != nil || ns < 0 {
				return 0, false
			}
			return ns / int64(time.Second), true
		}
		search = pos + 1
	}
	return 0, false
}

// powerSupply is one entry of Linux /sys/class/power_supply.
type powerSupply struct {
	Scope  string // "Device" for the battery of a mouse or headset
	Type   string // "Mains" | "Battery" | "USB" | ...
	Online string // "1" when a mains or USB supply is connected
	Status string // battery "Charging" | "Discharging" | "Full" | ...
}

// onBatteryFromSupplies reports whether the machine runs on battery: a battery is discharging, or batteries exist and no external supply is online. A machine without a battery is never on battery, whatever a wireless mouse or headset runs on.
func onBatteryFromSupplies(supplies []powerSupply) bool {
	hasBattery, external := false, false
	for _, s := range supplies {
		if s.Scope == "Device" {
			continue
		}
		switch s.Type {
		case "Battery":
			hasBattery = true
			if strings.EqualFold(s.Status, "Discharging") {
				return true
			}
		default:
			if strings.TrimSpace(s.Online) == "1" {
				external = true
			}
		}
	}
	return hasBattery && !external
}

// parseReclaimableARC reads what the ZFS cache holds above its minimum from arcstats, whose lines are "name type value".
func parseReclaimableARC(stats string) uint64 {
	var size, least uint64
	var gotSize, gotMin bool
	for line := range strings.Lines(stats) {
		switch {
		case !gotSize && strings.HasPrefix(line, "size") && len(line) > 4 && (line[4] == ' ' || line[4] == '\t'):
			if f := strings.Fields(line); len(f) == 3 {
				size, _ = strconv.ParseUint(f[2], 10, 64)
				gotSize = true
			}
		case !gotMin && strings.HasPrefix(line, "c_min") && len(line) > 5 && (line[5] == ' ' || line[5] == '\t'):
			if f := strings.Fields(line); len(f) == 3 {
				least, _ = strconv.ParseUint(f[2], 10, 64)
				gotMin = true
			}
		}
		if gotSize && gotMin {
			break
		}
	}
	return size - min(least, size)
}
