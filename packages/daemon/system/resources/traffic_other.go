//go:build !darwin && !js

package resources

import (
	"context"
	"os"
	"runtime"
	"strings"

	"github.com/shirou/gopsutil/v4/net"
)

// wholeDisk leaves out partitions and the devices stacked on a disk (LVM, encryption, loop), whose traffic the disk below counts already. Windows lists its fixed drives only.
func wholeDisk(name string) bool {
	return runtime.GOOS == "windows" || hasDevice("/sys/block/", name)
}

func networkCounts(ctx context.Context) (map[string]trafficCount, error) {
	nics, err := net.IOCountersWithContext(ctx, true)
	if err != nil {
		return nil, err
	}
	counts := make(map[string]trafficCount, len(nics))
	for _, n := range nics {
		counts[n.Name] = trafficCount{n.BytesRecv, n.BytesSent}
	}
	return preferred(counts, func(name string) bool { return name == "lo" || strings.HasPrefix(name, "Loopback") }, func(name string) bool {
		if runtime.GOOS == "windows" {
			// The names of the switches that Hyper-V and WSL put before the real interface.
			return !strings.HasPrefix(name, "vEthernet") && !strings.HasPrefix(name, "Loopback")
		}
		return hasDevice("/sys/class/net/", name)
	}), nil
}

// hasDevice reports whether sysfs knows hardware behind a device. It writes the slash of names such as "cciss/c0d0" as "!".
func hasDevice(dir, name string) bool {
	_, err := os.Stat(dir + strings.ReplaceAll(name, "/", "!") + "/device")
	return err == nil
}
