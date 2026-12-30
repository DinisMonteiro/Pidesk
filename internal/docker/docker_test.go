package docker

import (
	"os"
	"path/filepath"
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

func TestExtractSelfContainerIDsIgnoresHostMounts(t *testing.T) {
	const selfID = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	const otherID = "fedcba9876543210fedcba9876543210fedcba9876543210fedcba9876543210"

	cgroup := "0::/system.slice/docker-" + selfID + ".scope\n"
	ids := extractCgroupContainerIDs(cgroup)
	if len(ids) != 1 || ids[0] != selfID {
		t.Fatalf("cgroup ids = %v, want [%s]", ids, selfID)
	}

	mountinfo := "100 99 0:1 / / rw - overlay overlay rw,lowerdir=/var/lib/docker/overlay2/l/ABC,upperdir=/var/lib/docker/overlay2/" + selfID + "/diff,workdir=/var/lib/docker/overlay2/" + selfID + "/work\n" +
		"101 100 0:2 / /host/var/lib/docker/overlay2/" + otherID + "/merged rw - overlay overlay rw,upperdir=/var/lib/docker/overlay2/" + otherID + "/diff\n"
	ids = extractRootOverlayContainerIDs(mountinfo)
	if len(ids) != 1 || ids[0] != selfID {
		t.Fatalf("mountinfo ids = %v, want only self [%s]", ids, selfID)
	}

	ids = extractCgroupContainerIDs("/host/var/lib/docker/containers/" + otherID + "/hostname")
	if len(ids) != 0 {
		t.Fatalf("unexpected ids from arbitrary path: %v", ids)
	}
}

func TestParseContainerLabels(t *testing.T) {
	cs := parseContainerLines(`{"ID":"abc123def456","Names":"sgai-web-1","State":"running","Labels":"com.docker.compose.project=sgai,com.docker.compose.service=web"}`)
	if len(cs) != 1 || cs[0].Project != "sgai" || cs[0].Service != "web" {
		t.Fatalf("unexpected labels parse: %+v", cs)
	}
	cs = parseContainerLines(`{"ID":"abc123def456","Names":"standalone","State":"running","Labels":"pideck.project=demo"}`)
	if len(cs) != 1 || cs[0].Project != "demo" {
		t.Fatalf("unexpected pideck project label parse: %+v", cs)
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
	if err := validateTunnelTarget(snap, appID, 3306, 8000); err == nil || !strings.Contains(err.Error(), "base de dados") {
		t.Fatalf("expected database port block, got %v", err)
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

func TestDetectProjectFiles(t *testing.T) {
	dir := t.TempDir()
	if compose, dockerfile, err := detectProjectFiles(dir); err != nil || compose != "" || dockerfile != "" {
		t.Fatalf("empty dir: compose=%q dockerfile=%q err=%v", compose, dockerfile, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "docker-compose.yml"), []byte("services: {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	compose, dockerfile, err := detectProjectFiles(dir)
	if err != nil || compose != "docker-compose.yml" || dockerfile != "" {
		t.Fatalf("compose detect: compose=%q dockerfile=%q err=%v", compose, dockerfile, err)
	}
	dir2 := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir2, "Dockerfile"), []byte("FROM alpine\nEXPOSE 8080\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	compose, dockerfile, err = detectProjectFiles(dir2)
	if err != nil || compose != "" || dockerfile != "Dockerfile" {
		t.Fatalf("dockerfile detect: compose=%q dockerfile=%q err=%v", compose, dockerfile, err)
	}
}

func TestInspectProjectWarnings(t *testing.T) {
	empty := t.TempDir()
	info, err := inspectProjectRoot(empty, "vazio")
	if err != nil {
		t.Fatalf("inspect empty: %v", err)
	}
	if info.Kind != "none" || !strings.Contains(info.Error, "não contém compose.yaml") {
		t.Fatalf("expected explicit missing files warning, got %+v", info)
	}

	proj := t.TempDir()
	if err := os.WriteFile(filepath.Join(proj, "compose.yaml"), []byte("services: {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", "")
	info, err = inspectProjectRoot(proj, "sgai")
	if err != nil {
		t.Fatalf("inspect compose: %v", err)
	}
	if info.Kind != "compose" || info.ComposeFile != "compose.yaml" {
		t.Fatalf("unexpected compose info: %+v", info)
	}
	if info.Error == "" || !strings.Contains(info.Error, "Docker CLI não foi encontrado") {
		t.Fatalf("expected tooling error, got %+v", info)
	}
}

func TestProjectSelfGuardAndBindRewrite(t *testing.T) {
	if projectContainsSelf(ProjectInfo{Containers: []Container{{Name: "sgai-web-1"}}}) {
		t.Fatal("normal project should not be treated as self")
	}
	if !projectContainsSelf(ProjectInfo{Containers: []Container{{Name: "sgai-web-1"}, {Name: "pideck", Self: true}}}) {
		t.Fatal("project with PiDeck container must be flagged")
	}

	hostRoot := t.TempDir()
	doc := map[string]interface{}{
		"services": map[string]interface{}{
			"web": map[string]interface{}{
				"volumes": []interface{}{
					map[string]interface{}{"type": "bind", "source": filepath.Join(hostRoot, "home", "pi", "sgai", "data"), "target": "/data"},
					map[string]interface{}{"type": "bind", "source": filepath.Join(hostRoot, "var", "run", "docker.sock"), "target": "/var/run/docker.sock"},
					map[string]interface{}{"type": "bind", "source": filepath.FromSlash("/etc/localtime"), "target": "/etc/localtime"},
				},
			},
		},
	}
	if !rewriteComposeBindSources(doc, hostRoot) {
		t.Fatal("expected bind sources under host root to be rewritten")
	}
	vols := doc["services"].(map[string]interface{})["web"].(map[string]interface{})["volumes"].([]interface{})
	want := []string{"/home/pi/sgai/data", "/var/run/docker.sock", "/etc/localtime"}
	for i, v := range vols {
		got, _ := v.(map[string]interface{})["source"].(string)
		if filepath.ToSlash(got) != want[i] {
			t.Fatalf("volume %d source = %q, want %q", i, got, want[i])
		}
	}
}

func TestResolveProjectDirAndExpose(t *testing.T) {
	root := t.TempDir()
	proj := filepath.Join(root, "projects", "sgai")
	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	abs, rel, err := resolveProjectDir(root, "projects/sgai")
	if err != nil || rel != "projects/sgai" || abs != proj {
		t.Fatalf("resolve: abs=%q rel=%q err=%v", abs, rel, err)
	}
	if _, _, err := resolveProjectDir(root, "../fora"); err == nil {
		t.Fatal("expected path outside root to be rejected")
	}
	df := filepath.Join(proj, "Dockerfile")
	if err := os.WriteFile(df, []byte("FROM nginx\nEXPOSE 8080 8443/tcp\nEXPOSE 9000/udp\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ports := parseDockerfileExpose(df)
	if len(ports) != 2 || ports[0] != 8080 || ports[1] != 8443 {
		t.Fatalf("expose ports = %v", ports)
	}
}

func TestComposeOverrideAndProjectNameFallback(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "compose.yaml"), []byte("name: My_App\nservices: {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "compose.override.yml"), []byte("services: {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := detectComposeOverride(dir, "compose.yaml"); got != "compose.override.yml" {
		t.Fatalf("override = %q, want compose.override.yml", got)
	}
	t.Setenv("PATH", "")
	if got := resolveComposeProjectName(dir, []string{"compose.yaml", "compose.override.yml"}); got != "my_app" {
		t.Fatalf("project name fallback = %q, want my_app", got)
	}
	info := ProjectInfo{Name: "app", ComposeFile: "compose.yaml"}
	info.ComposeFiles = []string{"compose.yaml", "compose.override.yml"}
	if files := info.composeFiles(); len(files) != 2 {
		t.Fatalf("composeFiles = %v", files)
	}
}
