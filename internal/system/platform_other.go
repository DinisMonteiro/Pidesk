//go:build !linux && !windows

package system

import (
	"net"
	"runtime"
	"strings"
	"time"
)

func platformInfo() (osName, osVersion, cpuModel string) {
	return runtime.GOOS, "", ""
}

func collectUptime() float64 {
	return time.Since(startTime).Seconds()
}

func collectMemory() (totalMB, usedMB, freeMB float64) {
	var memStats runtime.MemStats
	runtime.ReadMemStats(&memStats)
	const bytesPerMB = 1024.0 * 1024.0
	totalMB = float64(memStats.Sys) / bytesPerMB
	usedMB = float64(memStats.HeapAlloc) / bytesPerMB
	freeMB = float64(memStats.Sys-memStats.HeapAlloc) / bytesPerMB
	if freeMB < 0 {
		freeMB = 0
	}
	return totalMB, usedMB, freeMB
}

func collectSwap() (totalMB, usedMB float64) {
	return 0, 0
}

func readCPUTimes() ([]cpuTimes, bool) {
	return nil, false
}

func collectDisk() DiskInfo {
	return DiskInfo{}
}

func collectNetwork() NetworkInfo {
	ifaces, _ := net.Interfaces()
	for i := range ifaces {
		it := &ifaces[i]
		if it.Flags&net.FlagUp == 0 || it.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, _ := it.Addrs()
		for _, a := range addrs {
			n, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			v4 := n.IP.To4()
			if v4 == nil {
				continue
			}
			prefix, _ := n.Mask.Size()
			mac := ""
			if len(it.HardwareAddr) > 0 {
				mac = strings.ToUpper(it.HardwareAddr.String())
			}
			return NetworkInfo{Interface: it.Name, Description: it.Name, IP: v4.String(), Prefix: prefix, MAC: mac, LinkUp: true}
		}
	}
	return NetworkInfo{}
}

func readNetworkTotals() (float64, float64, bool) {
	return 0, 0, false
}

func Processes() []Process {
	return nil
}
