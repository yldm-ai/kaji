package resources

import (
	"os"
	"path/filepath"
	"testing"
)

func fixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestParseIoregIdleSeconds(t *testing.T) {
	if got, ok := parseIoregIdleSeconds(fixture(t, "ioreg.txt")); !ok || got != 42 {
		t.Fatalf("idle = %d %v, want 42", got, ok)
	}
	if _, ok := parseIoregIdleSeconds("+-o IOHIDSystem"); ok {
		t.Fatal("output without HIDIdleTime must not produce a value")
	}
}

func TestParsePmsetOnBattery(t *testing.T) {
	cases := map[string][2]bool{
		"Now drawing from 'Battery Power'\n -InternalBattery-0 (id=1)\t80%; discharging": {true, true},
		"Now drawing from 'AC Power'\n": {false, true},
		"":                              {false, false},
	}
	for in, want := range cases {
		got, ok := parsePmsetOnBattery(in)
		if got != want[0] || ok != want[1] {
			t.Errorf("parsePmsetOnBattery(%q) = %v %v, want %v", in, got, ok, want)
		}
	}
}

func TestOnBatteryFromSupplies(t *testing.T) {
	cases := []struct {
		name     string
		supplies []powerSupply
		want     bool
	}{
		{"desktop without battery", []powerSupply{{Type: "Mains", Online: "0"}}, false},
		{"laptop on AC", []powerSupply{{Type: "Mains", Online: "1"}, {Type: "Battery", Status: "Charging"}}, false},
		{"laptop unplugged", []powerSupply{{Type: "Mains", Online: "0"}, {Type: "Battery", Status: "Not charging"}}, true},
		{"desktop with a wireless mouse", []powerSupply{{Type: "Battery", Status: "Discharging", Scope: "Device"}}, false},
		{"laptop on AC with a wireless mouse", []powerSupply{{Type: "Mains", Online: "1"}, {Type: "Battery", Status: "Full"}, {Type: "Battery", Status: "Discharging", Scope: "Device"}}, false},
		{"discharging battery", []powerSupply{{Type: "USB", Online: "1"}, {Type: "Battery", Status: "Discharging"}}, true},
	}
	for _, c := range cases {
		if got := onBatteryFromSupplies(c.supplies); got != c.want {
			t.Errorf("%s: on battery = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestParseReclaimableARC(t *testing.T) {
	for stats, want := range map[string]uint64{
		"13 1 0x01 123 33456 1 2\nname                            type data\nhits                            4    900\nc_min                           4    4000\nsize                            4    64000\n": 60000,
		"c_min 4 4000\nsize 4 1000\n": 0,
		"":                            0,
	} {
		if got := parseReclaimableARC(stats); got != want {
			t.Errorf("%q: %d, want %d", stats, got, want)
		}
	}
}
