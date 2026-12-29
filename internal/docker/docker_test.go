package docker

import (
	"strings"
	"testing"
)

func TestParseContainerLines(t *testing.T) {
	out := `{"ID":"abc123def456","Names":"sega-retro","Image":"nginx:alpine","State":"running","Status":"Up 2 hours","Ports":"0.0.0.0:8080->80/tcp"}
{"ID":"def789abc012","Names":"/base-de-dados","Image":"mariadb:10.11","State":"exited","Status":"Exited (0) 5 minutes ago","Ports":""}`
	cs := parseContainerLines(out)
	if len(cs) != 2 {
		t.Fatalf("len = %d, want 2", len(cs))
	}
	if cs[0].Name != "sega-retro" || cs[0].State != "running" || cs[0].Ports != "0.0.0.0:8080->80/tcp" {
		t.Fatalf("unexpected first container: %+v", cs[0])
	}
	if cs[1].Name != "base-de-dados" {
		t.Fatalf("leading slash not trimmed: %+v", cs[1])
	}
}

func TestParseStatsAndApply(t *testing.T) {
	statsOut := `{"ID":"abc123def456","Name":"sega-retro","CPUPerc":"2.50%","MemPerc":"10.10%","MemUsage":"94.2MiB / 927MiB"}`
	cs := []Container{{ID: "abc123def4567890", Name: "sega-retro"}}
	applyStats(cs, statsOut)
	if cs[0].CPUPct != 2.5 {
		t.Fatalf("cpu = %v, want 2.5", cs[0].CPUPct)
	}
	if cs[0].MemMB < 94.1 || cs[0].MemMB > 94.3 {
		t.Fatalf("mem = %v, want ~94.2", cs[0].MemMB)
	}
	if cs[0].MemLimitMB < 926 || cs[0].MemLimitMB > 928 {
		t.Fatalf("limit = %v, want ~927", cs[0].MemLimitMB)
	}
}

func TestParseSizeMB(t *testing.T) {
	cases := []struct {
		in   string
		want float64
	}{
		{"0B", 0},
		{"1024KiB", 1},
		{"94.2MiB", 94.2},
		{"1.5GiB", 1536},
	}
	for _, c := range cases {
		got, ok := parseSizeMB(c.in)
		if !ok {
			t.Fatalf("parseSizeMB(%q) not ok", c.in)
		}
		if got < c.want-0.01 || got > c.want+0.01 {
			t.Fatalf("parseSizeMB(%q) = %v, want %v", c.in, got, c.want)
		}
	}
	if _, ok := parseSizeMB("abc"); ok {
		t.Fatal("expected parse failure for abc")
	}
	// Docker sometimes formats large sizes as GiB, e.g. "1.84GB".
	if got, ok := parseSizeMB("1.84GB"); !ok || got < 1883 || got > 1885 {
		t.Fatalf("parseSizeMB(1.84GB) = %v, %v", got, ok)
	}
}

func TestParsePercent(t *testing.T) {
	if got := parsePercent("12.34%"); got != 12.34 {
		t.Fatalf("got %v", got)
	}
	if got := parsePercent(""); got != 0 {
		t.Fatalf("got %v", got)
	}
}

func TestDockerErrMessage(t *testing.T) {
	msg := dockerErrMessage("failed to connect to the docker API at npipe:////./pipe/dockerDesktopLinuxEngine; open //./pipe/dockerDesktopLinuxEngine: The system cannot find the file specified.", nil)
	if !strings.Contains(strings.ToLower(msg), "daemon do docker não está em execução") {
		t.Fatalf("unexpected daemon message: %q", msg)
	}
	msg = dockerErrMessage("Error response from daemon: No such container: abc\n", nil)
	if msg != "Error response from daemon: No such container: abc" {
		t.Fatalf("unexpected passthrough message: %q", msg)
	}
}

func TestIsHexID(t *testing.T) {
	if !isHexID("0123456789ab") {
		t.Fatal("expected valid hex id")
	}
	if isHexID("../../etc/passwd") {
		t.Fatal("expected invalid id")
	}
	if isHexID("short") {
		t.Fatal("expected short id to be rejected")
	}
}
