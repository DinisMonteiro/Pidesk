package system

import (
	"math"
	"testing"
)

func TestParseMeminfo(t *testing.T) {
	sample := `MemTotal:         948304 kB
MemFree:          312000 kB
MemAvailable:     612340 kB
Buffers:           45000 kB
Cached:           190000 kB
`

	total, avail, ok := parseMeminfo(sample)
	if !ok {
		t.Fatal("expected ok=true")
	}
	if total != 948304 {
		t.Fatalf("total = %v, want 948304", total)
	}
	if avail != 612340 {
		t.Fatalf("avail = %v, want 612340", avail)
	}
}

func TestParseMeminfoFallbackAvailable(t *testing.T) {
	sample := `MemTotal:       1000000 kB
MemFree:         200000 kB
Buffers:          50000 kB
Cached:          150000 kB
`

	_, avail, ok := parseMeminfo(sample)
	if !ok {
		t.Fatal("expected ok=true")
	}
	if avail != 400000 {
		t.Fatalf("avail = %v, want 400000", avail)
	}
}

func TestParseMeminfoMissingTotal(t *testing.T) {
	if _, _, ok := parseMeminfo("MemFree: 100 kB\n"); ok {
		t.Fatal("expected ok=false when MemTotal is missing")
	}
}

func TestParseMeminfoKey(t *testing.T) {
	sample := "MemTotal: 1000 kB\nSwapTotal: 512000 kB\nSwapFree: 498000 kB\n"
	v, ok := parseMeminfoKey(sample, "SwapTotal")
	if !ok || v != 512000 {
		t.Fatalf("SwapTotal = %v, %v", v, ok)
	}
	if _, ok := parseMeminfoKey(sample, "Missing"); ok {
		t.Fatal("expected missing key to return ok=false")
	}
}

func TestParseProcUptime(t *testing.T) {
	secs, ok := parseProcUptime("557486.27 1234567.89\n")
	if !ok {
		t.Fatal("expected ok=true")
	}
	if secs < 557486 || secs > 557487 {
		t.Fatalf("secs = %v, want ~557486.27", secs)
	}
	if _, ok := parseProcUptime("garbage"); ok {
		t.Fatal("expected ok=false for malformed input")
	}
}

func TestParseNetstatE(t *testing.T) {
	sample := `Interface Statistics

                           Received            Sent

Bytes                    3220315751       856033344
Unicast packets           202902098       136149116
`
	rx, tx, ok := parseNetstatE(sample)
	if !ok {
		t.Fatal("expected ok=true")
	}
	if rx != 3220315751 || tx != 856033344 {
		t.Fatalf("rx=%v tx=%v", rx, tx)
	}
	if _, _, ok := parseNetstatE("no counters here"); ok {
		t.Fatal("expected ok=false for empty output")
	}
}

func TestCPUUsage(t *testing.T) {
	// Core 0: 50% busy, core 1: 25% busy between the samples.
	prevIdle := []uint64{100, 100}
	prevTotal := []uint64{200, 200}
	curIdle := []uint64{150, 175}
	curTotal := []uint64{300, 300}

	got := cpuUsage(prevIdle, prevTotal, curIdle, curTotal)
	if len(got) != 2 {
		t.Fatalf("len = %d, want 2", len(got))
	}
	if math.Abs(got[0]-50) > 0.001 {
		t.Fatalf("core0 = %v, want 50", got[0])
	}
	if math.Abs(got[1]-25) > 0.001 {
		t.Fatalf("core1 = %v, want 25", got[1])
	}
}

func TestCPUUsageNoDelta(t *testing.T) {
	got := cpuUsage([]uint64{100}, []uint64{200}, []uint64{100}, []uint64{200})
	if len(got) != 1 || got[0] != 0 {
		t.Fatalf("got %v, want [0]", got)
	}
}
