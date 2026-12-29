//go:build linux

package system

import (
	"net"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// hostFilePath maps an absolute host path (e.g. /etc/os-release) to the host
// root mounted inside a container when PIDECK_HOST_ROOT is set.
func hostFilePath(p string) string {
	root := strings.TrimSpace(os.Getenv("PIDECK_HOST_ROOT"))
	if root == "" {
		return p
	}
	return filepath.Join(root, filepath.FromSlash(p))
}

func readHostFile(p string) ([]byte, error) {
	if data, err := os.ReadFile(hostFilePath(p)); err == nil {
		return data, nil
	}
	return os.ReadFile(p)
}

func platformInfo() (osName, osVersion, cpuModel string) {
	if data, err := readHostFile("/etc/os-release"); err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			if strings.HasPrefix(line, "PRETTY_NAME=") {
				osName = strings.Trim(strings.TrimPrefix(line, "PRETTY_NAME="), `"`)
			}
		}
	}
	if osName == "" {
		osName = "Linux"
	}
	if data, err := os.ReadFile("/proc/sys/kernel/osrelease"); err == nil {
		osVersion = "kernel " + strings.TrimSpace(string(data))
	}
	if data, err := os.ReadFile("/proc/cpuinfo"); err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			key := strings.ToLower(strings.TrimSpace(line))
			if strings.HasPrefix(key, "model name") || strings.HasPrefix(key, "hardware") {
				if idx := strings.Index(line, ":"); idx >= 0 {
					if v := strings.TrimSpace(line[idx+1:]); v != "" {
						cpuModel = v
						break
					}
				}
			}
		}
	}
	return osName, osVersion, cpuModel
}

func collectUptime() float64 {
	if data, err := os.ReadFile("/proc/uptime"); err == nil {
		if secs, ok := parseProcUptime(string(data)); ok {
			return secs
		}
	}
	return time.Since(startTime).Seconds()
}

func collectMemory() (totalMB, usedMB, freeMB float64) {
	data, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0, 0, 0
	}
	totalKB, availKB, ok := parseMeminfo(string(data))
	if !ok {
		return 0, 0, 0
	}
	const kbPerMB = 1024.0
	totalMB = totalKB / kbPerMB
	availMB := availKB / kbPerMB
	usedMB = totalMB - availMB
	if usedMB < 0 {
		usedMB = 0
	}
	return totalMB, usedMB, availMB
}

func collectSwap() (totalMB, usedMB float64) {
	data, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0, 0
	}
	totalKB, ok1 := parseMeminfoKey(string(data), "SwapTotal")
	freeKB, ok2 := parseMeminfoKey(string(data), "SwapFree")
	if !ok1 || !ok2 {
		return 0, 0
	}
	const kbPerMB = 1024.0
	totalMB = totalKB / kbPerMB
	usedMB = (totalKB - freeKB) / kbPerMB
	if usedMB < 0 {
		usedMB = 0
	}
	return totalMB, usedMB
}

func readCPUTimes() ([]cpuTimes, bool) {
	data, err := os.ReadFile("/proc/stat")
	if err != nil {
		return nil, false
	}
	var out []cpuTimes
	for _, line := range strings.Split(string(data), "\n") {
		if !strings.HasPrefix(line, "cpu") {
			if len(out) > 0 {
				break
			}
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 8 {
			continue
		}
		// Skip the aggregate "cpu" line; per-core lines are "cpu0", "cpu1", ...
		if fields[0] == "cpu" {
			continue
		}
		var vals [8]uint64
		for i := 0; i < 8; i++ {
			v, err := strconv.ParseUint(fields[i+1], 10, 64)
			if err == nil {
				vals[i] = v
			}
		}
		// user, nice, system, idle, iowait, irq, softirq, steal
		idle := vals[3] + vals[4]
		total := vals[0] + vals[1] + vals[2] + vals[3] + vals[4] + vals[5] + vals[6] + vals[7]
		out = append(out, cpuTimes{idle: idle, total: total})
	}
	if len(out) == 0 {
		return nil, false
	}
	return out, true
}

func collectDisk() DiskInfo {
	root := "/"
	if v := strings.TrimSpace(os.Getenv("PIDECK_HOST_ROOT")); v != "" {
		if fi, err := os.Stat(v); err == nil && fi.IsDir() {
			root = v
		}
	}
	var st syscall.Statfs_t
	if err := syscall.Statfs(root, &st); err != nil {
		return DiskInfo{Mount: "/"}
	}
	bsize := float64(st.Bsize)
	total := float64(st.Blocks) * bsize
	free := float64(st.Bavail) * bsize
	used := float64(st.Blocks-st.Bfree) * bsize
	const gb = 1024.0 * 1024.0 * 1024.0
	if used < 0 {
		used = 0
	}
	return DiskInfo{
		Mount:   "/",
		Label:   "Sistema (/)",
		TotalGB: total / gb,
		UsedGB:  used / gb,
		FreeGB:  free / gb,
	}
}

func readDefaultGateway() (iface, gateway string) {
	data, err := os.ReadFile("/proc/net/route")
	if err != nil {
		return "", ""
	}
	for _, line := range strings.Split(string(data), "\n")[1:] {
		fields := strings.Fields(line)
		if len(fields) < 3 || fields[1] != "00000000" {
			continue
		}
		gwHex := fields[2]
		if len(gwHex) != 8 {
			continue
		}
		v, err := strconv.ParseUint(gwHex, 16, 32)
		if err != nil {
			continue
		}
		// /proc/net/route stores the address in host byte order (little endian on ARM/x86).
		gw := net.IPv4(byte(v), byte(v>>8), byte(v>>16), byte(v>>24))
		return fields[0], gw.String()
	}
	return "", ""
}

func collectNetwork() NetworkInfo {
	ifaces, _ := net.Interfaces()
	gwIface, gateway := readDefaultGateway()

	var nameservers []string
	if data, err := readHostFile("/etc/resolv.conf"); err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			fields := strings.Fields(line)
			if len(fields) >= 2 && fields[0] == "nameserver" {
				nameservers = append(nameservers, fields[1])
			}
		}
	}

	pick := func(want string) (NetworkInfo, bool) {
		for i := range ifaces {
			it := &ifaces[i]
			if it.Flags&net.FlagUp == 0 || it.Flags&net.FlagLoopback != 0 {
				continue
			}
			if want != "" && it.Name != want {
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
				info := NetworkInfo{
					Interface:   it.Name,
					Description: it.Name,
					IP:          v4.String(),
					Prefix:      prefix,
					MAC:         mac,
					LinkUp:      true,
				}
				if it.Name == gwIface {
					info.Gateway = gateway
					info.DNS = nameservers
				}
				return info, true
			}
		}
		return NetworkInfo{}, false
	}

	if info, ok := pick(gwIface); ok {
		return info
	}
	if info, ok := pick(""); ok {
		info.DNS = nameservers
		return info
	}
	return NetworkInfo{}
}

func readNetworkTotals() (rx, tx float64, ok bool) {
	data, err := os.ReadFile("/proc/net/dev")
	if err != nil {
		return 0, 0, false
	}
	for _, line := range strings.Split(string(data), "\n")[2:] {
		idx := strings.Index(line, ":")
		if idx < 0 {
			continue
		}
		name := strings.TrimSpace(line[:idx])
		if name == "lo" {
			continue
		}
		fields := strings.Fields(line[idx+1:])
		if len(fields) < 9 {
			continue
		}
		r, err1 := strconv.ParseFloat(fields[0], 64)
		t, err2 := strconv.ParseFloat(fields[8], 64)
		if err1 == nil && err2 == nil {
			rx += r
			tx += t
			ok = true
		}
	}
	return rx, tx, ok
}

// Processes returns the running processes sorted by resident memory (top 20).
func Processes() []Process {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	pageSize := float64(os.Getpagesize())
	out := make([]Process, 0, 64)
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		pid64, err := strconv.ParseUint(e.Name(), 10, 32)
		if err != nil {
			continue
		}
		pid := uint32(pid64)
		comm, err := os.ReadFile("/proc/" + e.Name() + "/comm")
		if err != nil {
			continue
		}
		name := strings.TrimSpace(string(comm))
		var memMB float64
		if statm, err := os.ReadFile("/proc/" + e.Name() + "/statm"); err == nil {
			fields := strings.Fields(string(statm))
			if len(fields) >= 2 {
				if rssPages, err := strconv.ParseFloat(fields[1], 64); err == nil {
					memMB = rssPages * pageSize / (1024.0 * 1024.0)
				}
			}
		}
		var threads uint32
		if status, err := os.ReadFile("/proc/" + e.Name() + "/status"); err == nil {
			for _, line := range strings.Split(string(status), "\n") {
				if strings.HasPrefix(line, "Threads:") {
					if v, err := strconv.ParseUint(strings.TrimSpace(strings.TrimPrefix(line, "Threads:")), 10, 32); err == nil {
						threads = uint32(v)
					}
					break
				}
			}
		}
		out = append(out, Process{PID: pid, Name: name, MemMB: memMB, Threads: threads})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].MemMB != out[j].MemMB {
			return out[i].MemMB > out[j].MemMB
		}
		return out[i].Name < out[j].Name
	})
	if len(out) > 20 {
		out = out[:20]
	}
	return out
}
