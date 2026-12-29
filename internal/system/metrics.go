package system

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// startTime is used as a fallback uptime source on platforms where the
// system uptime cannot be read cheaply.
var startTime = time.Now()

type DiskInfo struct {
	Mount   string  `json:"mount"`
	Label   string  `json:"label"`
	TotalGB float64 `json:"total_gb"`
	UsedGB  float64 `json:"used_gb"`
	FreeGB  float64 `json:"free_gb"`
}

type NetworkInfo struct {
	Interface   string   `json:"interface"`
	Description string   `json:"description"`
	IP          string   `json:"ip"`
	Prefix      int      `json:"prefix"`
	MAC         string   `json:"mac"`
	Gateway     string   `json:"gateway"`
	DNS         []string `json:"dns"`
	LinkUp      bool     `json:"link_up"`
}

type Process struct {
	PID     uint32  `json:"pid"`
	Name    string  `json:"name"`
	MemMB   float64 `json:"mem_mb"`
	Threads uint32  `json:"threads"`
}

// Sample is a point in the in-memory metrics history returned to the UI.
type Sample struct {
	Time int64    `json:"t"`
	CPU  float64  `json:"cpu"`
	Mem  float64  `json:"mem"`
	Temp *float64 `json:"temp,omitempty"`
	Rx   float64  `json:"rx"`
	Tx   float64  `json:"tx"`
}

type Metrics struct {
	Hostname      string      `json:"hostname"`
	OS            string      `json:"os"`
	OSName        string      `json:"os_name"`
	OSVersion     string      `json:"os_version"`
	Arch          string      `json:"arch"`
	NumCPU        int         `json:"num_cpu"`
	CPUModel      string      `json:"cpu_model"`
	GoVersion     string      `json:"go_version"`
	UptimeSec     float64     `json:"uptime_sec"`
	MemoryTotalMB float64     `json:"memory_total_mb"`
	MemoryUsedMB  float64     `json:"memory_used_mb"`
	MemoryFreeMB  float64     `json:"memory_free_mb"`
	SwapTotalMB   float64     `json:"swap_total_mb"`
	SwapUsedMB    float64     `json:"swap_used_mb"`
	CPUPct        float64     `json:"cpu_pct"`
	CPUPerCore    []float64   `json:"cpu_per_core"`
	TemperatureC  *float64    `json:"temperature_c"` // nil if not available
	Disk          DiskInfo    `json:"disk"`
	Network       NetworkInfo `json:"network"`
	LocalIP       string      `json:"local_ip"`
	PublicIP      string      `json:"public_ip"`
	NetRxBps      float64     `json:"net_rx_bps"`
	NetTxBps      float64     `json:"net_tx_bps"`
	Online        bool        `json:"online"`
	History       []Sample    `json:"history"`
}

type cpuTimes struct {
	idle  uint64
	total uint64
}

// ---------------------------------------------------------------------------
// CPU sampler
// ---------------------------------------------------------------------------

type cpuSamplerState struct {
	mu        sync.Mutex
	prevIdle  []uint64
	prevTotal []uint64
	lastPer   []float64
	lastAvg   float64
}

var cpuSampler cpuSamplerState

func readCPUSample() ([]cpuTimes, bool) {
	cur, ok := readCPUTimes()
	if !ok || len(cur) == 0 {
		return nil, false
	}
	return cur, true
}

func idleTotal(cur []cpuTimes) ([]uint64, []uint64) {
	idle := make([]uint64, len(cur))
	total := make([]uint64, len(cur))
	for i, c := range cur {
		idle[i] = c.idle
		total[i] = c.total
	}
	return idle, total
}

func (s *cpuSamplerState) sample() (float64, []float64) {
	s.mu.Lock()
	defer s.mu.Unlock()

	cur, ok := readCPUSample()
	if !ok {
		return s.lastAvg, s.lastPer
	}

	if len(s.prevIdle) == 0 {
		// Take a short baseline so the very first response already has a
		// meaningful reading instead of a fabricated one.
		prevIdle, prevTotal := idleTotal(cur)
		time.Sleep(120 * time.Millisecond)
		cur, ok = readCPUSample()
		if !ok || len(cur) != len(prevIdle) {
			return s.lastAvg, s.lastPer
		}
		s.prevIdle, s.prevTotal = prevIdle, prevTotal
	}

	if len(cur) != len(s.prevIdle) {
		s.prevIdle, s.prevTotal = idleTotal(cur)
		return s.lastAvg, s.lastPer
	}

	curIdle, curTotal := idleTotal(cur)
	per := cpuUsage(s.prevIdle, s.prevTotal, curIdle, curTotal)
	s.prevIdle, s.prevTotal = curIdle, curTotal

	var sum float64
	count := 0
	for _, v := range per {
		sum += v
		count++
	}
	if count > 0 {
		s.lastAvg = sum / float64(count)
	}
	s.lastPer = per
	return s.lastAvg, per
}

// cpuUsage computes the busy percentage for each core between two samples.
func cpuUsage(prevIdle, prevTotal, curIdle, curTotal []uint64) []float64 {
	n := len(curIdle)
	if len(curTotal) < n {
		n = len(curTotal)
	}
	out := make([]float64, n)
	for i := 0; i < n; i++ {
		if i >= len(prevIdle) || i >= len(prevTotal) {
			continue
		}
		if curTotal[i] <= prevTotal[i] {
			continue
		}
		dt := curTotal[i] - prevTotal[i]
		var di uint64
		if curIdle[i] > prevIdle[i] {
			di = curIdle[i] - prevIdle[i]
		}
		if di > dt {
			di = dt
		}
		pct := 100 * (1 - float64(di)/float64(dt))
		if pct < 0 {
			pct = 0
		}
		if pct > 100 {
			pct = 100
		}
		out[i] = pct
	}
	return out
}

// ---------------------------------------------------------------------------
// Network rate sampler
// ---------------------------------------------------------------------------

type netSamplerState struct {
	mu     sync.Mutex
	init   bool
	lastRx float64
	lastTx float64
	lastT  time.Time
}

var netSampler netSamplerState

func (s *netSamplerState) update(rxBytes, txBytes float64) (float64, float64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	if !s.init {
		s.init = true
		s.lastRx, s.lastTx, s.lastT = rxBytes, txBytes, now
		return 0, 0
	}
	dt := now.Sub(s.lastT).Seconds()
	if dt <= 0 {
		return 0, 0
	}
	rxRate, txRate := 0.0, 0.0
	if rxBytes >= s.lastRx {
		rxRate = (rxBytes - s.lastRx) / dt
	}
	if txBytes >= s.lastTx {
		txRate = (txBytes - s.lastTx) / dt
	}
	s.lastRx, s.lastTx, s.lastT = rxBytes, txBytes, now
	return rxRate, txRate
}

// ---------------------------------------------------------------------------
// History
// ---------------------------------------------------------------------------

var history struct {
	mu    sync.Mutex
	items []Sample
}

const historyMax = 180 // ~15 min at 5s polling

func pushHistory(s Sample) []Sample {
	history.mu.Lock()
	defer history.mu.Unlock()
	history.items = append(history.items, s)
	if len(history.items) > historyMax {
		history.items = append([]Sample(nil), history.items[len(history.items)-historyMax:]...)
	}
	out := make([]Sample, len(history.items))
	copy(out, history.items)
	return out
}

// ---------------------------------------------------------------------------
// Public IP (best effort, cached in background)
// ---------------------------------------------------------------------------

type publicIPState struct {
	mu       sync.Mutex
	ip       string
	fetched  time.Time
	inflight bool
}

var publicIP publicIPState

func (p *publicIPState) get() string {
	p.mu.Lock()
	need := !p.inflight && (p.ip == "" && p.fetched.IsZero() || (!p.fetched.IsZero() && time.Since(p.fetched) > 10*time.Minute))
	if need {
		p.inflight = true
		go p.refresh()
	}
	ip := p.ip
	p.mu.Unlock()
	return ip
}

func (p *publicIPState) refresh() {
	defer func() {
		p.mu.Lock()
		p.inflight = false
		p.mu.Unlock()
	}()

	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get("https://api.ipify.org")
	if err != nil {
		p.mu.Lock()
		p.fetched = time.Now()
		p.mu.Unlock()
		return
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 128))
	if err != nil {
		return
	}
	ip := strings.TrimSpace(string(body))
	p.mu.Lock()
	if net.ParseIP(ip) != nil {
		p.ip = ip
	}
	p.fetched = time.Now()
	p.mu.Unlock()
}

// ---------------------------------------------------------------------------
// Collect
// ---------------------------------------------------------------------------

func Collect() Metrics {
	var m Metrics

	m.Hostname, _ = os.Hostname()
	m.OS = runtime.GOOS
	m.Arch = runtime.GOARCH
	m.NumCPU = runtime.NumCPU()
	m.GoVersion = runtime.Version()
	m.OSName, m.OSVersion, m.CPUModel = platformInfo()

	m.UptimeSec = collectUptime()
	m.MemoryTotalMB, m.MemoryUsedMB, m.MemoryFreeMB = collectMemory()
	m.SwapTotalMB, m.SwapUsedMB = collectSwap()
	m.CPUPct, m.CPUPerCore = cpuSampler.sample()
	m.Disk = collectDisk()
	m.Network = collectNetwork()
	m.LocalIP = m.Network.IP

	// Temperature (Linux only)
	if runtime.GOOS == "linux" {
		if data, err := os.ReadFile("/sys/class/thermal/thermal_zone0/temp"); err == nil {
			if tempInt, err := strconv.Atoi(strings.TrimSpace(string(data))); err == nil {
				tC := float64(tempInt) / 1000.0
				m.TemperatureC = &tC
			}
		}
	}

	if rx, tx, ok := readNetworkTotals(); ok {
		m.NetRxBps, m.NetTxBps = netSampler.update(rx, tx)
	}

	m.PublicIP = publicIP.get()
	m.Online = true

	memPct := 0.0
	if m.MemoryTotalMB > 0 {
		memPct = clampPct(m.MemoryUsedMB / m.MemoryTotalMB * 100)
	}
	var tempCopy *float64
	if m.TemperatureC != nil {
		v := *m.TemperatureC
		tempCopy = &v
	}
	m.History = pushHistory(Sample{
		Time: time.Now().UnixMilli(),
		CPU:  m.CPUPct,
		Mem:  memPct,
		Temp: tempCopy,
		Rx:   m.NetRxBps,
		Tx:   m.NetTxBps,
	})

	return m
}

// StaticInfo returns platform information that does not require sampling.
func StaticInfo() map[string]interface{} {
	hostname, _ := os.Hostname()
	osName, osVersion, cpuModel := platformInfo()
	totalMB, _, _ := collectMemory()
	return map[string]interface{}{
		"hostname":        hostname,
		"os":              runtime.GOOS,
		"os_name":         osName,
		"os_version":      osVersion,
		"arch":            runtime.GOARCH,
		"cpu_model":       cpuModel,
		"num_cpu":         runtime.NumCPU(),
		"memory_total_mb": totalMB,
		"go_version":      runtime.Version(),
	}
}

func clampPct(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return v
}

// Helper to format uptime nicely (optional)
func (m Metrics) UptimeHuman() string {
	h := int(m.UptimeSec / 3600)
	minutes := int(m.UptimeSec) % 3600
	return fmt.Sprintf("%02dh%02dm", h, minutes)
}

// ---------------------------------------------------------------------------
// Shared parsers
// ---------------------------------------------------------------------------

// parseMeminfo extracts total and available memory (in kB) from the contents
// of /proc/meminfo. It returns ok=false when the required fields are missing.
func parseMeminfo(data string) (totalKB, availKB float64, ok bool) {
	var freeKB, buffersKB, cachedKB float64
	var hasAvail bool

	for _, line := range strings.Split(data, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		key := strings.TrimSuffix(fields[0], ":")
		val, err := strconv.ParseFloat(fields[1], 64)
		if err != nil {
			continue
		}
		switch key {
		case "MemTotal":
			totalKB = val
		case "MemAvailable":
			availKB = val
			hasAvail = true
		case "MemFree":
			freeKB = val
		case "Buffers":
			buffersKB = val
		case "Cached":
			cachedKB = val
		}
	}

	if totalKB <= 0 {
		return 0, 0, false
	}
	if !hasAvail {
		availKB = freeKB + buffersKB + cachedKB
	}
	return totalKB, availKB, true
}

// parseMeminfoKey returns the value (in kB) for a single /proc/meminfo key.
func parseMeminfoKey(data, wanted string) (float64, bool) {
	for _, line := range strings.Split(data, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		if strings.TrimSuffix(fields[0], ":") != wanted {
			continue
		}
		val, err := strconv.ParseFloat(fields[1], 64)
		if err != nil {
			return 0, false
		}
		return val, true
	}
	return 0, false
}

// parseProcUptime extracts the system uptime in seconds from /proc/uptime.
func parseProcUptime(data string) (float64, bool) {
	fields := strings.Fields(data)
	if len(fields) == 0 {
		return 0, false
	}
	secs, err := strconv.ParseFloat(fields[0], 64)
	if err != nil || secs < 0 {
		return 0, false
	}
	return secs, true
}

// parseNetstatE extracts the cumulative received/sent byte counters from the
// output of "netstat -e" on Windows.
func parseNetstatE(data string) (rx, tx float64, ok bool) {
	for _, line := range strings.Split(data, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 3 {
			continue
		}
		if !strings.EqualFold(fields[0], "bytes") {
			continue
		}
		r, err1 := strconv.ParseFloat(fields[1], 64)
		t, err2 := strconv.ParseFloat(fields[2], 64)
		if err1 == nil && err2 == nil {
			return r, t, true
		}
	}
	return 0, 0, false
}
