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

func TestExtractFullContainerIDs(t *testing.T) {
	const id = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	content := "0::/system.slice/docker-" + id + ".scope\n/host/var/lib/docker/containers/" + id + "/hostname\n12:34"
	ids := extractFullContainerIDs(content)
	if len(ids) != 1 || ids[0] != id {
		t.Fatalf("ids = %v, want [%s]", ids, id)
	}
}

func TestMarkSelfContainers(t *testing.T) {
	const fullID = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	containers := []Container{
		{ID: fullID, Name: "pideck"},
		{ID: "aaaaaaaaaaaa1111", Name: "outro"},
	}
	markSelfContainers(containers, selfRefs{IDs: []string{fullID[:12]}, Names: []string{"pideck"}})
	if !containers[0].Self {
		t.Fatal("expected pideck container to be marked as self")
	}
	if containers[1].Self {
		t.Fatal("unexpected self flag on another container")
	}
}

func TestRemoveArgs(t *testing.T) {
	const id = "0123456789ab"
	args, err := removeArgs(id, false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(args) != 2 || args[0] != "rm" || args[1] != id {
		t.Fatalf("args = %v", args)
	}
	args, err = removeArgs(id, true)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(args) != 3 || args[0] != "rm" || args[1] != "-f" || args[2] != id {
		t.Fatalf("args = %v", args)
	}
	if _, err := removeArgs("../../etc/passwd", true); err == nil {
		t.Fatal("expected invalid id error")
	}
}

func TestRemoveBlocksSelfContainer(t *testing.T) {
	const selfID = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	t.Setenv("PIDECK_SELF_CONTAINER_ID", selfID)
	err := Remove(selfID, true)
	if err == nil || !strings.Contains(err.Error(), "próprio PiDeck") {
		t.Fatalf("expected self protection error, got %v", err)
	}
}

func TestValidateTunnelTarget(t *testing.T) {
	const selfID = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	const appID = "abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789"
	snap := State{
		Available:     true,
		DaemonRunning: true,
		Containers: []Container{
			{ID: selfID, Name: "pideck", State: "running", Self: true},
			{ID: appID, Name: "sgai", State: "running"},
			{ID: "1111222233334444", Name: "parado", State: "exited"},
		},
	}
	if err := validateTunnelTarget(snap, appID, 8080, 8000); err != nil {
		t.Fatalf("unexpected valid target error: %v", err)
	}
	if err := validateTunnelTarget(snap, selfID, 8080, 8000); err == nil || !strings.Contains(err.Error(), "próprio PiDeck") {
		t.Fatalf("expected self protection, got %v", err)
	}
	if err := validateTunnelTarget(snap, appID, 8000, 8000); err == nil || !strings.Contains(err.Error(), "porta do próprio PiDeck") {
		t.Fatalf("expected pideck port protection, got %v", err)
	}
	if err := validateTunnelTarget(snap, "1111222233334444", 8080, 8000); err == nil || !strings.Contains(err.Error(), "não está em execução") {
		t.Fatalf("expected stopped container error, got %v", err)
	}
	if err := validateTunnelTarget(snap, "ffffffffffffffff", 8080, 8000); err == nil || !strings.Contains(err.Error(), "não encontrado") {
		t.Fatalf("expected not found error, got %v", err)
	}
	if err := validateTunnelTarget(snap, "short", 8080, 8000); err == nil {
		t.Fatal("expected invalid id error")
	}
	if err := validateTunnelTarget(snap, appID, 0, 8000); err == nil {
		t.Fatal("expected invalid port error")
	}
	if err := validateTunnelTarget(State{Available: false}, appID, 8080, 8000); err == nil || !strings.Contains(err.Error(), "Docker não está disponível") {
		t.Fatalf("expected unavailable error, got %v", err)
	}
	if err := validateTunnelTarget(State{Available: true, DaemonRunning: false}, appID, 8080, 8000); err == nil || !strings.Contains(err.Error(), "daemon do Docker") {
		t.Fatalf("expected daemon error, got %v", err)
	}
	// Short container IDs (12 hex chars) must also resolve against the full ID.
	if err := validateTunnelTarget(snap, appID[:12], 8080, 8000); err != nil {
		t.Fatalf("short id should be accepted: %v", err)
	}
}

func TestRemoveErrMessage(t *testing.T) {
	msg := removeErrMessage("Error response from daemon: You cannot remove a running container abc. Stop the container before attempting removal or force remove", nil)
	if !strings.Contains(msg, "forçar remoção") {
		t.Fatalf("unexpected running container message: %q", msg)
	}
	msg = removeErrMessage("Error response from daemon: No such container: abc", nil)
	if !strings.Contains(msg, "No such container") {
		t.Fatalf("unexpected passthrough message: %q", msg)
	}
}
