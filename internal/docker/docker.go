package docker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Container struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Image   string `json:"image"`
	State   string `json:"state"`
	Status  string `json:"status"`
	Ports   string `json:"ports"`
	Project string `json:"project,omitempty"`
	Service string `json:"service,omitempty"`
	// Unexported compose labels used to map projects by folder even when the
	// compose project name differs from the folder name.
	workingDir  string
	configFiles string
	CPUPct      float64 `json:"cpu_pct"`
	MemMB       float64 `json:"mem_mb"`
	MemLimitMB  float64 `json:"mem_limit_mb"`
	MemPct      float64 `json:"mem_pct"`
	Self        bool    `json:"self,omitempty"`
}

type Volume struct {
	Name       string `json:"name"`
	Driver     string `json:"driver"`
	Mountpoint string `json:"mountpoint"`
	Scope      string `json:"scope"`
}

type Network struct {
	Name   string `json:"name"`
	Driver string `json:"driver"`
	Scope  string `json:"scope"`
}

// State describes the current Docker daemon and its resources.
type State struct {
	Available     bool        `json:"available"`
	DaemonRunning bool        `json:"daemon_running"`
	Error         string      `json:"error,omitempty"`
	Version       string      `json:"version,omitempty"`
	Containers    []Container `json:"containers"`
	Images        int         `json:"images"`
	Volumes       []Volume    `json:"volumes"`
	Networks      []Network   `json:"networks"`
	Running       int         `json:"running"`
	Total         int         `json:"total"`
	MemUsedMB     float64     `json:"mem_used_mb"`
	CPUPct        float64     `json:"cpu_pct"`
}

var cache struct {
	mu   sync.Mutex
	snap State
	at   time.Time
}

// Invalidate clears the cached snapshot (used after container actions).
func Invalidate() {
	cache.mu.Lock()
	cache.at = time.Time{}
	cache.mu.Unlock()
}

// Snapshot returns the current Docker state, cached for a few seconds.
func Snapshot() State {
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if !cache.at.IsZero() && time.Since(cache.at) < 4*time.Second {
		return cache.snap
	}
	snap := collect()
	cache.snap = snap
	cache.at = time.Now()
	return snap
}

func runDocker(timeout time.Duration, args ...string) (string, string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "docker", args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	cmd.WaitDelay = 500 * time.Millisecond
	err := cmd.Run()
	if ctx.Err() == context.DeadlineExceeded {
		return stdout.String(), stderr.String(), errors.New("tempo limite excedido")
	}
	return stdout.String(), stderr.String(), err
}

func dockerErrMessage(stderr string, err error) string {
	joined := strings.ToLower(stderr + " " + errString(err))
	for _, kw := range []string{
		"dockerdesktoplinuxengine", "dockerdesktopwindowsengine",
		"cannot connect to the docker daemon", "is the docker daemon running",
		"error during connect", "the system cannot find the file specified",
		"open //./pipe/docker", "connect: no such file or directory",
		"permission denied while trying to connect",
	} {
		if strings.Contains(joined, kw) {
			return "O daemon do Docker não está em execução. Inicie o Docker Desktop (ou o serviço docker) e tente novamente."
		}
	}
	for _, line := range strings.Split(stderr, "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			if len(line) > 240 {
				line = line[:240] + "…"
			}
			return line
		}
	}
	if err != nil {
		return err.Error()
	}
	return "erro desconhecido do Docker"
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func collect() State {
	snap := State{
		Containers: []Container{},
		Volumes:    []Volume{},
		Networks:   []Network{},
	}

	if _, err := exec.LookPath("docker"); err != nil {
		snap.Error = "Docker CLI não foi encontrado neste computador."
		return snap
	}
	snap.Available = true

	out, errOut, err := runDocker(5*time.Second, "ps", "-a", "--no-trunc", "--format", "{{json .}}")
	if err != nil {
		snap.Error = dockerErrMessage(errOut, err)
		return snap
	}
	snap.DaemonRunning = true
	snap.Containers = parseContainerLines(out)
	markSelfContainers(snap.Containers, loadSelfRefs())
	snap.Total = len(snap.Containers)
	for i := range snap.Containers {
		if strings.EqualFold(snap.Containers[i].State, "running") {
			snap.Running++
		}
	}

	if snap.Running > 0 {
		if statsOut, _, err := runDocker(8*time.Second, "stats", "--no-stream", "--format", "{{json .}}"); err == nil {
			applyStats(snap.Containers, statsOut)
		}
	}
	for i := range snap.Containers {
		snap.MemUsedMB += snap.Containers[i].MemMB
		snap.CPUPct += snap.Containers[i].CPUPct
	}

	if v, _, err := runDocker(3*time.Second, "version", "--format", "{{.Server.Version}}"); err == nil {
		snap.Version = strings.TrimSpace(v)
	}
	if imgOut, _, err := runDocker(3*time.Second, "images", "-q"); err == nil {
		snap.Images = countNonEmptyLines(imgOut)
	}
	if volOut, _, err := runDocker(3*time.Second, "volume", "ls", "--format", "{{json .}}"); err == nil {
		snap.Volumes = parseVolumes(volOut)
	}
	if netOut, _, err := runDocker(3*time.Second, "network", "ls", "--format", "{{json .}}"); err == nil {
		snap.Networks = parseNetworks(netOut)
	}
	return snap
}

func countNonEmptyLines(out string) int {
	n := 0
	for _, line := range strings.Split(out, "\n") {
		if strings.TrimSpace(line) != "" {
			n++
		}
	}
	return n
}

func parseContainerLines(out string) []Container {
	containers := []Container{}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var raw map[string]string
		if err := json.Unmarshal([]byte(line), &raw); err != nil {
			continue
		}
		name := strings.TrimPrefix(raw["Names"], "/")
		if idx := strings.Index(name, ","); idx >= 0 {
			name = name[:idx]
		}
		labels := parseLabels(raw["Labels"])
		project := labels["com.docker.compose.project"]
		if project == "" {
			project = labels["pideck.project"]
		}
		containers = append(containers, Container{
			ID:          raw["ID"],
			Name:        name,
			Image:       raw["Image"],
			State:       raw["State"],
			Status:      raw["Status"],
			Ports:       raw["Ports"],
			Project:     project,
			Service:     labels["com.docker.compose.service"],
			workingDir:  labels["com.docker.compose.project.working_dir"],
			configFiles: labels["com.docker.compose.project.config_files"],
		})
	}
	return containers
}

func parseLabels(raw string) map[string]string {
	labels := map[string]string{}
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		key, value, ok := strings.Cut(part, "=")
		if !ok {
			continue
		}
		labels[strings.TrimSpace(key)] = strings.TrimSpace(value)
	}
	return labels
}

type statsEntry struct {
	cpuPct     float64
	memMB      float64
	memLimitMB float64
	memPct     float64
}

func parsePercent(s string) float64 {
	s = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(s), "%"))
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0
	}
	return v
}

func parseSizeMB(s string) (float64, bool) {
	s = strings.TrimSpace(s)
	i := 0
	for i < len(s) && (s[i] >= '0' && s[i] <= '9' || s[i] == '.' || s[i] == ',') {
		i++
	}
	if i == 0 {
		return 0, false
	}
	numStr := strings.ReplaceAll(s[:i], ",", ".")
	v, err := strconv.ParseFloat(numStr, 64)
	if err != nil {
		return 0, false
	}
	unit := strings.ToLower(strings.TrimSpace(s[i:]))
	var mult float64
	switch unit {
	case "b", "bytes":
		mult = 1.0 / (1024 * 1024)
	case "kb", "kib":
		mult = 1.0 / 1024
	case "mb", "mib":
		mult = 1
	case "gb", "gib":
		mult = 1024
	case "tb", "tib":
		mult = 1024 * 1024
	default:
		mult = 1
	}
	return v * mult, true
}

func parseStats(out string) map[string]statsEntry {
	res := map[string]statsEntry{}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var raw map[string]string
		if err := json.Unmarshal([]byte(line), &raw); err != nil {
			continue
		}
		e := statsEntry{
			cpuPct: parsePercent(raw["CPUPerc"]),
			memPct: parsePercent(raw["MemPerc"]),
		}
		parts := strings.Split(raw["MemUsage"], "/")
		if len(parts) >= 1 {
			e.memMB, _ = parseSizeMB(parts[0])
		}
		if len(parts) >= 2 {
			e.memLimitMB, _ = parseSizeMB(parts[1])
		}
		id := raw["ID"]
		name := raw["Name"]
		if name == "" {
			name = raw["Container"]
		}
		if name != "" {
			res["name:"+name] = e
		}
		if id != "" {
			res["id:"+id] = e
		}
	}
	return res
}

func shortID(id string) string {
	if len(id) > 12 {
		return id[:12]
	}
	return id
}

func applyStats(containers []Container, out string) {
	m := parseStats(out)
	for i := range containers {
		var e statsEntry
		found := false
		if v, ok := m["name:"+containers[i].Name]; ok {
			e, found = v, true
		} else if v, ok := m["id:"+shortID(containers[i].ID)]; ok {
			e, found = v, true
		} else if v, ok := m["id:"+containers[i].ID]; ok {
			e, found = v, true
		}
		if found {
			containers[i].CPUPct = e.cpuPct
			containers[i].MemMB = e.memMB
			containers[i].MemLimitMB = e.memLimitMB
			containers[i].MemPct = e.memPct
		}
	}
}

func parseVolumes(out string) []Volume {
	vols := []Volume{}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var raw map[string]string
		if err := json.Unmarshal([]byte(line), &raw); err != nil {
			continue
		}
		if raw["Name"] == "" {
			continue
		}
		vols = append(vols, Volume{
			Name:       raw["Name"],
			Driver:     raw["Driver"],
			Mountpoint: raw["Mountpoint"],
			Scope:      raw["Scope"],
		})
	}
	return vols
}

func parseNetworks(out string) []Network {
	nets := []Network{}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var raw map[string]string
		if err := json.Unmarshal([]byte(line), &raw); err != nil {
			continue
		}
		if raw["Name"] == "" {
			continue
		}
		nets = append(nets, Network{
			Name:   raw["Name"],
			Driver: raw["Driver"],
			Scope:  raw["Scope"],
		})
	}
	return nets
}

func isHexID(id string) bool {
	if len(id) < 12 || len(id) > 64 {
		return false
	}
	for _, r := range id {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') && (r < 'A' || r > 'F') {
			return false
		}
	}
	return true
}

// Action runs start, stop or restart on a container.
func Action(id, action string) error {
	switch action {
	case "start", "stop", "restart":
	default:
		return errors.New("ação inválida")
	}
	if !isHexID(id) {
		return errors.New("identificador de contentor inválido")
	}
	_, errOut, err := runDocker(20*time.Second, action, id)
	if err != nil {
		return errors.New(dockerErrMessage(errOut, err))
	}
	Invalidate()
	return nil
}

type selfRefs struct {
	IDs   []string
	Names []string
}

func normalizeContainerID(id string) string {
	return strings.ToLower(strings.TrimSpace(id))
}

func normalizeContainerName(name string) string {
	name = strings.TrimPrefix(strings.TrimSpace(name), "/")
	return strings.ToLower(name)
}

func appendUnique(list []string, value string) []string {
	if value == "" {
		return list
	}
	for _, v := range list {
		if v == value {
			return list
		}
	}
	return append(list, value)
}

// extractCgroupContainerIDs extracts only Docker container IDs that appear in
// cgroup paths such as /system.slice/docker-<id>.scope or /docker/<id>.
func extractCgroupContainerIDs(content string) []string {
	var ids []string
	lower := strings.ToLower(content)
	for _, prefix := range []string{"docker-", "/docker/"} {
		offset := 0
		for {
			idx := strings.Index(lower[offset:], prefix)
			if idx < 0 {
				break
			}
			start := offset + idx + len(prefix)
			end := start
			for end < len(lower) && isHexChar(lower[end]) {
				end++
			}
			if end-start == 64 {
				ids = appendUnique(ids, lower[start:end])
			}
			offset = start
		}
	}
	return ids
}

func isHexChar(c byte) bool {
	return (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')
}

// extractRootOverlayContainerIDs extracts the container ID only from the root
// mount overlay options (upperdir/workdir). Scanning the whole mountinfo would
// pick up host container IDs exposed through bind mounts like /:/host.
func extractRootOverlayContainerIDs(content string) []string {
	var ids []string
	for _, line := range strings.Split(content, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 6 || fields[4] != "/" {
			continue
		}
		for _, field := range fields[5:] {
			for _, prefix := range []string{"upperdir=", "workdir="} {
				idx := strings.Index(field, prefix)
				if idx < 0 {
					continue
				}
				value := field[idx+len(prefix):]
				if cut := strings.IndexAny(value, ", "); cut >= 0 {
					value = value[:cut]
				}
				for _, seg := range strings.Split(value, "/") {
					if len(seg) == 64 && isHexID(seg) {
						ids = appendUnique(ids, strings.ToLower(seg))
					}
				}
			}
		}
	}
	return ids
}

func loadSelfRefs() selfRefs {
	var refs selfRefs
	addID := func(v string) {
		v = normalizeContainerID(v)
		if isHexID(v) {
			refs.IDs = appendUnique(refs.IDs, v)
		}
	}
	addName := func(v string) {
		v = normalizeContainerName(v)
		if v != "" {
			refs.Names = appendUnique(refs.Names, v)
		}
	}

	if v := os.Getenv("PIDECK_SELF_CONTAINER_ID"); v != "" {
		addID(v)
	}
	if v := os.Getenv("PIDECK_SELF_CONTAINER"); v != "" {
		if isHexID(normalizeContainerID(v)) {
			addID(v)
		} else {
			addName(v)
		}
	}
	if v := os.Getenv("PIDECK_CONTAINER_NAME"); v != "" {
		addName(v)
	}
	if h, err := os.Hostname(); err == nil {
		addID(h)
	}
	if h := os.Getenv("HOSTNAME"); h != "" {
		addID(h)
	}
	if data, err := os.ReadFile("/proc/self/cgroup"); err == nil {
		for _, id := range extractCgroupContainerIDs(string(data)) {
			addID(id)
		}
	}
	if data, err := os.ReadFile("/proc/self/mountinfo"); err == nil {
		for _, id := range extractRootOverlayContainerIDs(string(data)) {
			addID(id)
		}
	}
	return refs
}

func sameContainerID(a, b string) bool {
	a = normalizeContainerID(a)
	b = normalizeContainerID(b)
	if !isHexID(a) || !isHexID(b) {
		return false
	}
	if a == b {
		return true
	}
	if len(a) < len(b) {
		a, b = b, a
	}
	return len(b) >= 12 && strings.HasPrefix(a, b)
}

func (r selfRefs) matches(id, name string) bool {
	for _, ref := range r.IDs {
		if sameContainerID(id, ref) {
			return true
		}
	}
	name = normalizeContainerName(name)
	for _, ref := range r.Names {
		if name == ref {
			return true
		}
	}
	return false
}

func markSelfContainers(containers []Container, refs selfRefs) {
	for i := range containers {
		containers[i].Self = refs.matches(containers[i].ID, containers[i].Name)
	}
}

func isSelfContainerID(id string) bool {
	refs := loadSelfRefs()
	for _, ref := range refs.IDs {
		if sameContainerID(id, ref) {
			return true
		}
	}
	if len(refs.Names) == 0 {
		return false
	}
	out, _, err := runDocker(3*time.Second, "inspect", "--format", "{{.Name}}", id)
	if err != nil {
		return false
	}
	return refs.matches("", out)
}

func removeArgs(id string, force bool) ([]string, error) {
	if !isHexID(id) {
		return nil, errors.New("identificador de contentor inválido")
	}
	args := []string{"rm"}
	if force {
		args = append(args, "-f")
	}
	return append(args, id), nil
}

func removeErrMessage(stderr string, err error) string {
	joined := strings.ToLower(stderr + " " + errString(err))
	if strings.Contains(joined, "cannot remove a running container") || strings.Contains(joined, "stop the container before attempting removal") {
		return "o contentor está em execução; pare-o primeiro ou use a opção de forçar remoção"
	}
	return dockerErrMessage(stderr, err)
}

// Remove deletes a Docker container. The PiDeck container itself is protected.
func Remove(id string, force bool) error {
	args, err := removeArgs(id, force)
	if err != nil {
		return err
	}
	if isSelfContainerID(id) {
		return errors.New("o contentor do próprio PiDeck não pode ser removido")
	}
	_, errOut, err := runDocker(30*time.Second, args...)
	if err != nil {
		return errors.New(removeErrMessage(errOut, err))
	}
	Invalidate()
	return nil
}

var databasePortNames = map[int]string{
	1433:  "SQL Server",
	1521:  "Oracle",
	3306:  "MySQL/MariaDB",
	5432:  "PostgreSQL",
	5433:  "PostgreSQL",
	5984:  "CouchDB",
	6379:  "Redis",
	9042:  "Cassandra",
	11211: "Memcached",
	27017: "MongoDB",
}

// IsDatabasePort reports whether a local port belongs to a common database
// service that should not be exposed publicly by default.
func IsDatabasePort(port int) (string, bool) {
	name, ok := databasePortNames[port]
	return name, ok
}

// validateTunnelTarget checks whether a container can be exposed through the
// Cloudflare Tunnel manager. PiDeck itself (and its own port) is always blocked.
func validateTunnelTarget(snap State, containerID string, port, pideckPort int) error {
	if !snap.Available {
		return errors.New("o Docker não está disponível neste sistema")
	}
	if !snap.DaemonRunning {
		return errors.New("o daemon do Docker não está em execução")
	}
	if port < 1 || port > 65535 {
		return errors.New("porta local inválida (use um valor entre 1 e 65535)")
	}
	if name, ok := IsDatabasePort(port); ok {
		return fmt.Errorf("a porta %d (%s) é uma porta de base de dados e está bloqueada por omissão", port, name)
	}
	id := normalizeContainerID(containerID)
	if !isHexID(id) {
		return errors.New("identificador de contentor inválido")
	}
	var found *Container
	for i := range snap.Containers {
		c := &snap.Containers[i]
		if sameContainerID(c.ID, id) || normalizeContainerID(c.ID) == id {
			found = c
			break
		}
	}
	if found == nil {
		return errors.New("contentor não encontrado")
	}
	if found.Self {
		return errors.New("o contentor do próprio PiDeck não pode ser exposto")
	}
	if !strings.EqualFold(strings.TrimSpace(found.State), "running") {
		return errors.New("o contentor selecionado não está em execução")
	}
	if pideckPort > 0 && port == pideckPort {
		return errors.New("a porta do próprio PiDeck não pode ser exposta")
	}
	return nil
}

// ValidateTunnelTarget validates a container/port pair against the current Docker state.
func ValidateTunnelTarget(containerID string, port, pideckPort int) error {
	return validateTunnelTarget(Snapshot(), containerID, port, pideckPort)
}

// Logs returns the last tail lines of a container's log output.
func Logs(id string, tail int) (string, error) {
	if !isHexID(id) {
		return "", errors.New("identificador de contentor inválido")
	}
	if tail <= 0 || tail > 2000 {
		tail = 200
	}
	out, errOut, err := runDocker(8*time.Second, "logs", "--tail", strconv.Itoa(tail), id)
	if err != nil && strings.TrimSpace(out) == "" {
		return "", errors.New(dockerErrMessage(errOut, err))
	}
	res := out
	if strings.TrimSpace(errOut) != "" {
		if res != "" && !strings.HasSuffix(res, "\n") {
			res += "\n"
		}
		res += errOut
	}
	if len(res) > 64*1024 {
		res = res[len(res)-64*1024:]
	}
	return res, nil
}
