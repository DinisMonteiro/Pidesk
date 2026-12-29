//go:build windows

package system

import (
	"net"
	"os"
	"os/exec"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

var (
	kernel32                     = syscall.NewLazyDLL("kernel32.dll")
	psapi                        = syscall.NewLazyDLL("psapi.dll")
	ntdll                        = syscall.NewLazyDLL("ntdll.dll")
	procGlobalMemoryStatusEx     = kernel32.NewProc("GlobalMemoryStatusEx")
	procGetTickCount64           = kernel32.NewProc("GetTickCount64")
	procGetDiskFreeSpaceExW      = kernel32.NewProc("GetDiskFreeSpaceExW")
	procGetVolumeInformationW    = kernel32.NewProc("GetVolumeInformationW")
	procCreateToolhelp32Snapshot = kernel32.NewProc("CreateToolhelp32Snapshot")
	procProcess32FirstW          = kernel32.NewProc("Process32FirstW")
	procProcess32NextW           = kernel32.NewProc("Process32NextW")
	procOpenProcess              = kernel32.NewProc("OpenProcess")
	procCloseHandle              = kernel32.NewProc("CloseHandle")
	procGetProcessMemoryInfo     = psapi.NewProc("GetProcessMemoryInfo")
	procNtQuerySystemInformation = ntdll.NewProc("NtQuerySystemInformation")
)

type memoryStatusEx struct {
	Length               uint32
	MemoryLoad           uint32
	TotalPhys            uint64
	AvailPhys            uint64
	TotalPageFile        uint64
	AvailPageFile        uint64
	TotalVirtual         uint64
	AvailVirtual         uint64
	AvailExtendedVirtual uint64
}

func readMemoryStatus() (memoryStatusEx, bool) {
	var st memoryStatusEx
	st.Length = uint32(unsafe.Sizeof(st))
	r1, _, _ := procGlobalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&st)))
	return st, r1 != 0
}

func platformInfo() (osName, osVersion, cpuModel string) {
	cpuModel = strings.TrimSpace(regReadString(`HARDWARE\DESCRIPTION\System\CentralProcessor\0`, "ProcessorNameString"))

	winKey := `SOFTWARE\Microsoft\Windows NT\CurrentVersion`
	osName = strings.TrimSpace(regReadString(winKey, "ProductName"))
	if osName == "" {
		osName = "Windows"
	}
	display := strings.TrimSpace(regReadString(winKey, "DisplayVersion"))
	build := strings.TrimSpace(regReadString(winKey, "CurrentBuild"))
	ubr, _ := regReadDWord(winKey, "UBR")

	var parts []string
	if display != "" {
		parts = append(parts, display)
	}
	if build != "" {
		b := "build " + build
		if ubr > 0 {
			b += "." + strconv.FormatUint(uint64(ubr), 10)
		}
		parts = append(parts, b)
	}
	osVersion = strings.Join(parts, " ")
	return osName, osVersion, cpuModel
}

func collectUptime() float64 {
	if procGetTickCount64.Find() == nil {
		ms, _, _ := procGetTickCount64.Call()
		return float64(ms) / 1000.0
	}
	return time.Since(startTime).Seconds()
}

func collectMemory() (totalMB, usedMB, freeMB float64) {
	st, ok := readMemoryStatus()
	if !ok {
		return 0, 0, 0
	}
	const mb = 1024.0 * 1024.0
	totalMB = float64(st.TotalPhys) / mb
	freeMB = float64(st.AvailPhys) / mb
	usedMB = totalMB - freeMB
	if usedMB < 0 {
		usedMB = 0
	}
	return totalMB, usedMB, freeMB
}

func collectSwap() (totalMB, usedMB float64) {
	st, ok := readMemoryStatus()
	if !ok {
		return 0, 0
	}
	const mb = 1024.0 * 1024.0
	pagefileTotal := float64(st.TotalPageFile) - float64(st.TotalPhys)
	commitUsed := float64(st.TotalPageFile) - float64(st.AvailPageFile)
	physUsed := float64(st.TotalPhys) - float64(st.AvailPhys)
	if pagefileTotal < 0 {
		pagefileTotal = 0
	}
	used := commitUsed - physUsed
	if used < 0 {
		used = 0
	}
	if used > pagefileTotal {
		used = pagefileTotal
	}
	return pagefileTotal / mb, used / mb
}

type processorPerformanceInformation struct {
	IdleTime       int64
	KernelTime     int64
	UserTime       int64
	DpcTime        int64
	InterruptTime  int64
	InterruptCount uint32
}

func readCPUTimes() ([]cpuTimes, bool) {
	n := runtime.NumCPU()
	if n <= 0 {
		return nil, false
	}
	buf := make([]processorPerformanceInformation, n)
	var retLen uint32
	// SystemProcessorPerformanceInformation = 8
	status, _, _ := procNtQuerySystemInformation.Call(
		8,
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(len(buf))*unsafe.Sizeof(buf[0]),
		uintptr(unsafe.Pointer(&retLen)),
	)
	if status != 0 {
		return nil, false
	}
	out := make([]cpuTimes, n)
	for i := 0; i < n; i++ {
		var idle, kernel, user uint64
		if buf[i].IdleTime > 0 {
			idle = uint64(buf[i].IdleTime)
		}
		if buf[i].KernelTime > 0 {
			kernel = uint64(buf[i].KernelTime)
		}
		if buf[i].UserTime > 0 {
			user = uint64(buf[i].UserTime)
		}
		out[i] = cpuTimes{idle: idle, total: kernel + user}
	}
	return out, true
}

func collectDisk() DiskInfo {
	drive := strings.TrimRight(os.Getenv("SystemDrive"), `\`)
	if drive == "" {
		drive = "C:"
	}
	root := drive + `\`

	total, free, ok := diskSpace(root)
	if !ok {
		return DiskInfo{Mount: drive}
	}
	const gb = 1024.0 * 1024.0 * 1024.0
	used := total - free
	if used < 0 {
		used = 0
	}
	label := volumeLabel(root)
	if label == "" {
		label = "Disco local (" + drive + ")"
	} else {
		label = label + " (" + drive + ")"
	}
	return DiskInfo{
		Mount:   drive,
		Label:   label,
		TotalGB: total / gb,
		UsedGB:  used / gb,
		FreeGB:  free / gb,
	}
}

func diskSpace(root string) (total, free float64, ok bool) {
	p, err := syscall.UTF16PtrFromString(root)
	if err != nil {
		return 0, 0, false
	}
	var freeToCaller, totalBytes, totalFree uint64
	r1, _, _ := procGetDiskFreeSpaceExW.Call(
		uintptr(unsafe.Pointer(p)),
		uintptr(unsafe.Pointer(&freeToCaller)),
		uintptr(unsafe.Pointer(&totalBytes)),
		uintptr(unsafe.Pointer(&totalFree)),
	)
	if r1 == 0 {
		return 0, 0, false
	}
	return float64(totalBytes), float64(totalFree), true
}

func volumeLabel(root string) string {
	p, err := syscall.UTF16PtrFromString(root)
	if err != nil {
		return ""
	}
	buf := make([]uint16, 261)
	r1, _, _ := procGetVolumeInformationW.Call(
		uintptr(unsafe.Pointer(p)),
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(len(buf)),
		0, 0, 0, 0, 0,
	)
	if r1 == 0 {
		return ""
	}
	return strings.TrimSpace(syscall.UTF16ToString(buf))
}

func firstNonEmpty(lists ...[]string) string {
	for _, l := range lists {
		for _, s := range l {
			if s = strings.TrimSpace(s); s != "" {
				return s
			}
		}
	}
	return ""
}

func isVirtualAdapter(name, desc string) bool {
	s := strings.ToLower(name + " " + desc)
	for _, kw := range []string{
		"virtual", "vpn", "hamachi", "radmin", "virtualbox", "vmware",
		"hyper-v", "vethernet", "loopback", "tap-", "tun ", "wireguard",
		"zerotier", "tailscale", "bluetooth", "wan miniport", "kernel debug",
		"wi-fi direct", "pseudo", "npcap", "km-test",
	} {
		if strings.Contains(s, kw) {
			return true
		}
	}
	return false
}

func collectNetwork() NetworkInfo {
	ifaces, _ := net.Interfaces()

	descByGUID := map[string]string{}
	classBase := `SYSTEM\CurrentControlSet\Control\Class\{4D36E972-E325-11CE-BFC1-08002BE10318}`
	for _, sub := range regEnumSubkeys(classBase) {
		path := classBase + `\` + sub
		guid := regReadString(path, "NetCfgInstanceId")
		if guid == "" {
			continue
		}
		descByGUID[strings.ToUpper(guid)] = regReadString(path, "DriverDesc")
	}

	type regIface struct {
		desc    string
		gateway string
		dns     []string
	}
	regs := map[string]regIface{}
	tcpBase := `SYSTEM\CurrentControlSet\Services\Tcpip\Parameters\Interfaces`
	netBase := `SYSTEM\CurrentControlSet\Control\Network\{4D36E972-E325-11CE-BFC1-08002BE10318}`
	for _, guid := range regEnumSubkeys(tcpBase) {
		path := tcpBase + `\` + guid
		name := regReadString(netBase+`\`+guid+`\Connection`, "Name")
		if name == "" {
			continue
		}
		gw := firstNonEmpty(regReadStrings(path, "DhcpDefaultGateway"), regReadStrings(path, "DefaultGateway"))
		dnsRaw := firstNonEmpty(regReadStrings(path, "DhcpNameServer"), regReadStrings(path, "NameServer"))
		var dns []string
		for _, part := range strings.FieldsFunc(dnsRaw, func(r rune) bool {
			return r == ',' || r == ' ' || r == ';'
		}) {
			if part = strings.TrimSpace(part); part != "" {
				dns = append(dns, part)
			}
		}
		regs[strings.ToLower(name)] = regIface{
			desc:    descByGUID[strings.ToUpper(guid)],
			gateway: gw,
			dns:     dns,
		}
	}

	var best *NetworkInfo
	bestScore := -1
	for i := range ifaces {
		it := &ifaces[i]
		if it.Flags&net.FlagUp == 0 || it.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := it.Addrs()
		if err != nil {
			continue
		}
		var ip net.IP
		var ipNet *net.IPNet
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok {
				if v4 := n.IP.To4(); v4 != nil && !v4.IsLinkLocalUnicast() {
					ip, ipNet = v4, n
					break
				}
			}
		}
		if ip == nil {
			continue
		}
		r := regs[strings.ToLower(it.Name)]
		prefix := 0
		if ones, _ := ipNet.Mask.Size(); ones > 0 {
			prefix = ones
		}
		mac := ""
		if len(it.HardwareAddr) > 0 {
			mac = strings.ToUpper(it.HardwareAddr.String())
		}
		info := NetworkInfo{
			Interface:   it.Name,
			Description: r.desc,
			IP:          ip.String(),
			Prefix:      prefix,
			MAC:         mac,
			Gateway:     r.gateway,
			DNS:         r.dns,
			LinkUp:      true,
		}
		score := 0
		if !isVirtualAdapter(it.Name, r.desc) {
			score += 100
		}
		if r.gateway != "" {
			score += 50
		}
		if len(r.dns) > 0 {
			score += 10
		}
		if score > bestScore {
			bestScore = score
			cp := info
			best = &cp
		}
	}
	if best != nil {
		return *best
	}

	// Fallback: first up, non-loopback interface with an IPv4 address.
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
			return NetworkInfo{Interface: it.Name, IP: v4.String(), Prefix: prefix, MAC: mac, LinkUp: true}
		}
	}
	return NetworkInfo{}
}

func readNetworkTotals() (float64, float64, bool) {
	cmd := exec.Command("netstat", "-e")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	out, err := cmd.Output()
	if err != nil {
		return 0, 0, false
	}
	return parseNetstatE(string(out))
}

type processEntry32W struct {
	Size            uint32
	Usage           uint32
	ProcessID       uint32
	DefaultHeapID   uintptr
	ModuleID        uint32
	Threads         uint32
	ParentProcessID uint32
	PriClassBase    int32
	Flags           uint32
	ExeFile         [260]uint16
}

type processMemoryCounters struct {
	Cb                      uint32
	PageFaultCount          uint32
	PeakWorkingSetSize      uintptr
	WorkingSetSize          uintptr
	QuotaPeakPagedPoolUsage uintptr
	QuotaPagedPoolUsage     uintptr
	QuotaPeakNonPagedPool   uintptr
	QuotaNonPagedPoolUsage  uintptr
	PagefileUsage           uintptr
	PeakPagefileUsage       uintptr
}

// Processes returns the running processes sorted by resident memory (top 20).
func Processes() []Process {
	snap, _, _ := procCreateToolhelp32Snapshot.Call(0x00000002, 0)
	if snap == 0 || snap == ^uintptr(0) {
		return nil
	}
	defer procCloseHandle.Call(snap)

	out := make([]Process, 0, 64)
	var entry processEntry32W
	entry.Size = uint32(unsafe.Sizeof(entry))
	r, _, _ := procProcess32FirstW.Call(snap, uintptr(unsafe.Pointer(&entry)))
	for r != 0 {
		pid := entry.ProcessID
		name := syscall.UTF16ToString(entry.ExeFile[:])
		if pid != 0 && name != "" {
			memMB := 0.0
			// PROCESS_QUERY_INFORMATION | PROCESS_VM_READ
			h, _, _ := procOpenProcess.Call(0x0400|0x0010, 0, uintptr(pid))
			if h == 0 {
				// PROCESS_QUERY_LIMITED_INFORMATION
				h, _, _ = procOpenProcess.Call(0x1000, 0, uintptr(pid))
			}
			if h != 0 {
				var pmc processMemoryCounters
				pmc.Cb = uint32(unsafe.Sizeof(pmc))
				ok, _, _ := procGetProcessMemoryInfo.Call(h, uintptr(unsafe.Pointer(&pmc)), uintptr(pmc.Cb))
				procCloseHandle.Call(h)
				if ok != 0 {
					memMB = float64(pmc.WorkingSetSize) / (1024.0 * 1024.0)
				}
			}
			out = append(out, Process{PID: pid, Name: name, MemMB: memMB, Threads: entry.Threads})
		}
		r, _, _ = procProcess32NextW.Call(snap, uintptr(unsafe.Pointer(&entry)))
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
