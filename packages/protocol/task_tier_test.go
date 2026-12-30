package protocol

import (
	"math"
	"strings"
	"testing"
)

func TestTierNodes(t *testing.T) {
	p, _, err := readCloudPool(t, "enabled: true\n").Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, n := range p.TierNodes() {
		if !n.Tier.Suits(n.Cores) || TierOfCores(n.Cores) != n.Tier || math.Abs(n.SessionHourlyUSD*float64(n.Sessions)-n.HourlyUSD) > 1e-9 || n.HourlyUSD <= p.Types[n.InstanceType] {
			t.Errorf("%+v", n)
		}
		got = append(got, string(n.Tier)+" "+n.InstanceType)
	}
	want := "light Standard_B2als_v2, light e2-standard-2, light t3.medium, standard e2-standard-4, standard Standard_D4s_v5, standard m7i.xlarge, heavy e2-standard-8, heavy Standard_D8s_v5, heavy c7i.2xlarge"
	if s := strings.Join(got, ", "); s != want {
		t.Errorf("%s\nwant %s", s, want)
	}
}

func TestTiersOfThePool(t *testing.T) {
	p, _, err := readCloudPool(t, "accounts: [gcp]\nprefer: [gcp]\ndisk_gb: 120\ntypes: {e2-standard-4: 0.2, n2-standard-8: 0.5, n2-standard-2: 0.13}\ntiers: {light: [n2-standard-2]}\n").Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	a := p.Accounts[0]
	if l, h := p.TierTypes(a, TaskTierLight), p.TierTypes(a, TaskTierHeavy); strings.Join(l, " ") != "n2-standard-2" || strings.Join(h, " ") != "n2-standard-8" {
		t.Errorf("light %v, heavy %v", l, h)
	}
	if p.TierDiskGB(TaskTierHeavy) != 120 || p.TierDiskGB(TaskTierLight) != 120 {
		t.Error("disk_gb is not the disk of every node")
	}
	if p.PreferFor(TaskTierLight)[0] != "gcp" {
		t.Error("light work does not follow cloud_pool.prefer")
	}
	for _, bad := range []string{"tiers: {heavy: [n2-standard-16]}\n", "tiers: {standard: [e2-standard-4]}\n", "tiers: {huge: [e2-standard-4]}\n"} {
		if _, _, err := readCloudPool(t, bad).Resolve(nil); err == nil || !strings.Contains(err.Error(), "cloud_pool.tiers") {
			t.Errorf("%s: %v", bad, err)
		}
	}
}
