package docker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	pathpkg "path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/dinis/pideck/internal/files"
)

// ProjectInfo describes a Docker project folder detected by PiDeck.
type ProjectInfo struct {
	Path             string      `json:"path"`
	HostPath         string      `json:"host_path"`
	Name             string      `json:"name"`
	Kind             string      `json:"kind"`
	ComposeFile      string      `json:"compose_file,omitempty"`
	ComposeFiles     []string    `json:"compose_files,omitempty"`
	Dockerfile       string      `json:"dockerfile,omitempty"`
	DockerAvailable  bool        `json:"docker_available"`
	ComposeAvailable bool        `json:"compose_available"`
	ToolingError     string      `json:"tooling_error,omitempty"`
	Warning          string      `json:"warning,omitempty"`
	Error            string      `json:"error,omitempty"`
	Containers       []Container `json:"containers,omitempty"`
	Ports            []PortInfo  `json:"ports,omitempty"`
}

// PortInfo is a published local port detected for a project container.
type PortInfo struct {
	ContainerID   string `json:"container_id"`
	ContainerName string `json:"container_name"`
	ContainerPort string `json:"container_port"`
	HostIP        string `json:"host_ip"`
	HostPort      int    `json:"host_port"`
	LocalURL      string `json:"local_url"`
	LANURL        string `json:"lan_url,omitempty"`
	Reachable     bool   `json:"reachable"`
	Running       bool   `json:"running"`
}

var (
	composeFileCandidates = []string{"compose.yaml", "compose.yml", "docker-compose.yml", "docker-compose.yaml"}
	dockerfileCandidates  = []string{"Dockerfile", "dockerfile"}
	nonProjectNameRe      = regexp.MustCompile(`[^a-z0-9_-]+`)
	validProjectNameRe    = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)
	composeTopNameRe      = regexp.MustCompile(`(?m)^name:\s*["']?([A-Za-z0-9][A-Za-z0-9_.-]*)["']?\s*(?:#.*)?$`)
	exposeLineRe          = regexp.MustCompile(`(?im)^\s*EXPOSE\s+(.+)$`)
	composeOverrideNames  = map[string][]string{
		"compose.yaml":        {"compose.override.yaml", "compose.override.yml"},
		"compose.yml":         {"compose.override.yaml", "compose.override.yml"},
		"docker-compose.yml":  {"docker-compose.override.yml", "docker-compose.override.yaml"},
		"docker-compose.yaml": {"docker-compose.override.yml", "docker-compose.override.yaml"},
	}
)

func isPathInside(base, target string) (string, bool) {
	rel, err := filepath.Rel(base, target)
	if err != nil {
		return "", false
	}
	if rel == "." {
		return "", true
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) || filepath.IsAbs(rel) {
		return "", false
	}
	return filepath.ToSlash(rel), true
}

func resolveProjectDir(root, input string) (string, string, error) {
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return "", "", err
	}
	input = strings.TrimSpace(input)
	if input == "" {
		return "", "", errors.New("indique a pasta do projeto")
	}

	var candidates []string
	if filepath.IsAbs(input) {
		candidates = append(candidates, input)
	}
	trimmed := strings.TrimLeft(filepath.ToSlash(input), "/")
	if trimmed != "" {
		candidates = append(candidates, filepath.Join(rootAbs, filepath.FromSlash(trimmed)))
	}

	realRoot, err := filepath.EvalSymlinks(rootAbs)
	if err != nil {
		realRoot = rootAbs
	}
	for _, cand := range candidates {
		absCand, err := filepath.Abs(cand)
		if err != nil {
			continue
		}
		relCand, ok := isPathInside(rootAbs, absCand)
		if !ok {
			continue
		}
		realCand, err := filepath.EvalSymlinks(absCand)
		if err != nil {
			continue
		}
		if _, ok := isPathInside(realRoot, realCand); !ok {
			return "", "", errors.New("acesso fora da raiz de ficheiros não permitido")
		}
		info, err := os.Stat(realCand)
		if err != nil || !info.IsDir() {
			continue
		}
		return realCand, relCand, nil
	}
	if filepath.IsAbs(input) {
		if absCand, err := filepath.Abs(input); err == nil {
			if _, ok := isPathInside(rootAbs, absCand); !ok {
				return "", "", errors.New("acesso fora da raiz de ficheiros não permitido")
			}
		}
	}
	return "", "", errors.New("a pasta indicada não existe ou não é uma pasta")
}

func hostPathFor(abs string) string {
	hostRoot := strings.TrimSpace(os.Getenv("PIDECK_HOST_ROOT"))
	if hostRoot == "" {
		return abs
	}
	hostRootAbs, err := filepath.Abs(hostRoot)
	if err != nil {
		return abs
	}
	rel, ok := isPathInside(hostRootAbs, abs)
	if !ok {
		return abs
	}
	if rel == "" {
		return "/"
	}
	return "/" + rel
}

func projectContainsSelf(info ProjectInfo) bool {
	for _, c := range info.Containers {
		if c.Self {
			return true
		}
	}
	return false
}

func projectNameFor(dir string) string {
	base := strings.ToLower(filepath.Base(dir))
	base = nonProjectNameRe.ReplaceAllString(base, "-")
	base = strings.Trim(base, "-_")
	if base == "" {
		base = "pideck"
	}
	if base[0] < 'a' || base[0] > 'z' {
		base = "p-" + base
	}
	if len(base) > 48 {
		base = strings.TrimRight(base[:48], "-_")
	}
	return base
}

func normalizeProjectName(name string) string {
	name = strings.ToLower(strings.TrimSpace(name))
	if name == "" || len(name) > 63 || !validProjectNameRe.MatchString(name) {
		return ""
	}
	return name
}

func detectComposeOverride(dir, compose string) string {
	for _, name := range composeOverrideNames[compose] {
		if info, err := os.Stat(filepath.Join(dir, name)); err == nil && !info.IsDir() {
			return name
		}
	}
	return ""
}

func composeArgs(projectDir string, files []string) []string {
	args := []string{"compose"}
	for _, f := range files {
		f = strings.TrimSpace(f)
		if f == "" {
			continue
		}
		if !filepath.IsAbs(f) {
			f = filepath.Join(projectDir, f)
		}
		args = append(args, "-f", f)
	}
	return args
}

func (p ProjectInfo) composeFiles() []string {
	if len(p.ComposeFiles) > 0 {
		return p.ComposeFiles
	}
	if p.ComposeFile != "" {
		return []string{p.ComposeFile}
	}
	return nil
}

// resolveComposeProjectName uses `docker compose config` (which honours
// top-level `name:`, .env and COMPOSE_PROJECT_NAME) and falls back to parsing
// the compose file when config cannot be rendered.
func resolveComposeProjectName(projectDir string, files []string) string {
	args := append(composeArgs(projectDir, files), "config", "--format", "json")
	if out, _, err := runDockerInDir(20*time.Second, projectDir, args...); err == nil {
		var doc struct {
			Name string `json:"name"`
		}
		if json.Unmarshal([]byte(out), &doc) == nil {
			if name := normalizeProjectName(doc.Name); name != "" {
				return name
			}
		}
	}
	for _, f := range files {
		data, err := os.ReadFile(filepath.Join(projectDir, f))
		if err != nil {
			continue
		}
		if match := composeTopNameRe.FindSubmatch(data); len(match) == 2 {
			if name := normalizeProjectName(string(match[1])); name != "" {
				return name
			}
		}
	}
	return ""
}

func detectProjectFiles(dir string) (string, string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", "", errors.New("não foi possível ler a pasta do projeto: " + err.Error())
	}
	names := map[string]bool{}
	for _, e := range entries {
		if !e.IsDir() {
			names[e.Name()] = true
		}
	}
	compose := ""
	for _, name := range composeFileCandidates {
		if names[name] {
			compose = name
			break
		}
	}
	dockerfile := ""
	for _, name := range dockerfileCandidates {
		if names[name] {
			dockerfile = name
			break
		}
	}
	return compose, dockerfile, nil
}

func checkDockerTooling() (bool, bool, string) {
	if _, err := exec.LookPath("docker"); err != nil {
		return false, false, "Docker CLI não foi encontrado neste sistema. Instale o Docker e tente novamente."
	}
	_, errOut, err := runDocker(5*time.Second, "compose", "version")
	if err != nil {
		detail := strings.TrimSpace(errOut)
		if detail != "" {
			detail = ": " + firstShortLine(detail)
		}
		return true, false, "Docker Compose (docker compose) não está disponível neste sistema" + detail + ". Instale o plugin Docker Compose e tente novamente."
	}
	return true, true, ""
}

func firstShortLine(s string) string {
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if len(line) > 240 {
			line = line[:240] + "…"
		}
		return line
	}
	return ""
}

// InspectProject validates a project folder and reports its detected files,
// Docker tooling and current containers/ports.
func InspectProject(input string) (ProjectInfo, error) {
	root := files.Root()
	abs, rel, err := resolveProjectDir(root, input)
	if err != nil {
		return ProjectInfo{}, err
	}
	return inspectProjectRoot(abs, rel)
}

func inspectProjectRoot(abs, rel string) (ProjectInfo, error) {
	info := ProjectInfo{
		Path:     rel,
		HostPath: hostPathFor(abs),
		Name:     projectNameFor(abs),
	}
	compose, dockerfile, err := detectProjectFiles(abs)
	if err != nil {
		return info, err
	}
	info.ComposeFile = compose
	info.Dockerfile = dockerfile
	if compose != "" {
		info.ComposeFiles = []string{compose}
		if override := detectComposeOverride(abs, compose); override != "" {
			info.ComposeFiles = append(info.ComposeFiles, override)
		}
	}

	dockerAvail, composeAvail, toolingErr := checkDockerTooling()
	info.DockerAvailable = dockerAvail
	info.ComposeAvailable = composeAvail
	info.ToolingError = toolingErr

	switch {
	case compose != "":
		info.Kind = "compose"
	case dockerfile != "":
		info.Kind = "dockerfile"
		info.Warning = "Dockerfile detetado sem compose; o PiDeck irá construir a imagem e publicar as portas EXPOSE."
	default:
		info.Kind = "none"
		info.Error = "A pasta não contém compose.yaml, docker-compose.yml nem Dockerfile."
		return info, nil
	}

	if toolingErr != "" {
		info.Error = toolingErr
		return info, nil
	}

	if info.Kind == "compose" {
		if name := resolveComposeProjectName(abs, info.ComposeFiles); name != "" {
			info.Name = name
		}
	}
	fillProjectRuntime(&info, abs)
	return info, nil
}

func normalizeSlashPath(p string) string {
	p = strings.TrimSpace(filepath.ToSlash(p))
	if p == "" {
		return ""
	}
	return strings.TrimRight(pathpkg.Clean(p), "/")
}

func projectMatchesContainer(c Container, name, hostSlash, absSlash string, composePaths []string) bool {
	if name != "" && c.Project == name {
		return true
	}
	if wd := normalizeSlashPath(c.workingDir); wd != "" && (wd == hostSlash || wd == absSlash) {
		return true
	}
	for _, raw := range strings.Split(c.configFiles, ",") {
		cf := normalizeSlashPath(raw)
		if cf == "" {
			continue
		}
		for _, cp := range composePaths {
			if cp != "" && cf == cp {
				return true
			}
		}
	}
	return false
}

func fillProjectRuntime(info *ProjectInfo, absDir string) {
	snap := Snapshot()
	if !snap.DaemonRunning {
		msg := "O daemon do Docker não está em execução; não foi possível listar contentores e portas do projeto."
		if snap.Error != "" {
			msg = snap.Error
		}
		if info.Warning != "" {
			info.Warning += " "
		}
		info.Warning += msg
		return
	}
	hostSlash := normalizeSlashPath(info.HostPath)
	absSlash := normalizeSlashPath(absDir)
	var composePaths []string
	for _, f := range info.composeFiles() {
		composePaths = append(composePaths,
			normalizeSlashPath(filepath.Join(info.HostPath, f)),
			normalizeSlashPath(filepath.Join(absDir, f)),
		)
	}
	var matched []Container
	var ids []string
	for _, c := range snap.Containers {
		if projectMatchesContainer(c, info.Name, hostSlash, absSlash, composePaths) {
			matched = append(matched, c)
			ids = append(ids, c.ID)
		}
	}
	if len(matched) == 0 {
		info.Containers = nil
		return
	}
	// If the stack was originally started with an explicit project name, adopt
	// it so start/stop/restart/down target the same containers.
	if info.Kind == "compose" {
		for _, c := range matched {
			if c.Project != "" && c.Project != info.Name {
				info.Name = c.Project
				break
			}
		}
	}
	info.Containers = matched
	info.Ports = inspectContainerPorts(ids)
	if len(info.Ports) == 0 && len(matched) > 0 {
		if info.Warning != "" {
			info.Warning += " "
		}
		info.Warning += "O projeto não publica nenhuma porta local detetada."
	}
}

type inspectContainer struct {
	ID    string `json:"Id"`
	Name  string `json:"Name"`
	State struct {
		Running bool   `json:"Running"`
		Status  string `json:"Status"`
	} `json:"State"`
	HostConfig struct {
		NetworkMode string `json:"NetworkMode"`
	} `json:"HostConfig"`
	Config struct {
		ExposedPorts map[string]struct{} `json:"ExposedPorts"`
	} `json:"Config"`
	NetworkSettings struct {
		Ports map[string][]struct {
			HostIP   string `json:"HostIp"`
			HostPort string `json:"HostPort"`
		} `json:"Ports"`
	} `json:"NetworkSettings"`
}

func isTCPPortSpec(spec string) bool {
	_, proto, hasProto := strings.Cut(spec, "/")
	return !hasProto || strings.EqualFold(strings.TrimSpace(proto), "tcp")
}

func inspectContainerPorts(ids []string) []PortInfo {
	args := append([]string{"inspect"}, ids...)
	out, _, err := runDocker(10*time.Second, args...)
	if err != nil {
		return nil
	}
	var containers []inspectContainer
	if err := json.Unmarshal([]byte(out), &containers); err != nil {
		return nil
	}
	lanIP := detectLANIP()
	var ports []PortInfo
	seen := map[string]bool{}
	for _, c := range containers {
		name := strings.TrimPrefix(c.Name, "/")
		for containerPort, bindings := range c.NetworkSettings.Ports {
			if !isTCPPortSpec(containerPort) {
				continue
			}
			for _, b := range bindings {
				if strings.TrimSpace(b.HostPort) == "" {
					continue
				}
				hostPort, err := strconv.Atoi(strings.TrimSpace(b.HostPort))
				if err != nil || hostPort < 1 || hostPort > 65535 {
					continue
				}
				key := c.ID + ":" + containerPort + ":" + strconv.Itoa(hostPort)
				if seen[key] {
					continue
				}
				seen[key] = true
				host := strings.TrimSpace(b.HostIP)
				probeHost := host
				if probeHost == "" || probeHost == "0.0.0.0" || probeHost == "::" || probeHost == "[::]" {
					probeHost = "127.0.0.1"
				}
				displayHost := probeHost
				if displayHost == "::1" {
					displayHost = "127.0.0.1"
				}
				localURL := "http://" + net.JoinHostPort(displayHost, strconv.Itoa(hostPort))
				pi := PortInfo{
					ContainerID:   c.ID,
					ContainerName: name,
					ContainerPort: containerPort,
					HostIP:        host,
					HostPort:      hostPort,
					LocalURL:      localURL,
					Reachable:     c.State.Running && probeTCP(probeHost, hostPort),
					Running:       c.State.Running,
				}
				if lanIP != "" && (host == "" || host == "0.0.0.0" || host == "::" || host == "[::]") {
					pi.LANURL = "http://" + net.JoinHostPort(lanIP, strconv.Itoa(hostPort))
				}
				ports = append(ports, pi)
			}
		}
		// Host-networked containers publish nothing in NetworkSettings.Ports;
		// fall back to the image EXPOSE ports they listen on.
		if strings.EqualFold(strings.TrimSpace(c.HostConfig.NetworkMode), "host") {
			for spec := range c.Config.ExposedPorts {
				if !isTCPPortSpec(spec) {
					continue
				}
				portStr, _, _ := strings.Cut(spec, "/")
				hostPort, err := strconv.Atoi(strings.TrimSpace(portStr))
				if err != nil || hostPort < 1 || hostPort > 65535 {
					continue
				}
				key := c.ID + ":" + spec + ":" + strconv.Itoa(hostPort)
				if seen[key] {
					continue
				}
				seen[key] = true
				pi := PortInfo{
					ContainerID:   c.ID,
					ContainerName: name,
					ContainerPort: spec,
					HostPort:      hostPort,
					LocalURL:      "http://" + net.JoinHostPort("127.0.0.1", strconv.Itoa(hostPort)),
					Reachable:     c.State.Running && probeTCP("127.0.0.1", hostPort),
					Running:       c.State.Running,
				}
				if lanIP != "" {
					pi.LANURL = "http://" + net.JoinHostPort(lanIP, strconv.Itoa(hostPort))
				}
				ports = append(ports, pi)
			}
		}
	}
	sort.Slice(ports, func(i, j int) bool {
		if ports[i].HostPort != ports[j].HostPort {
			return ports[i].HostPort < ports[j].HostPort
		}
		if ports[i].ContainerName != ports[j].ContainerName {
			return ports[i].ContainerName < ports[j].ContainerName
		}
		return ports[i].ContainerPort < ports[j].ContainerPort
	})
	return ports
}

func probeTCP(host string, port int) bool {
	conn, err := net.DialTimeout("tcp", net.JoinHostPort(host, strconv.Itoa(port)), 600*time.Millisecond)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

func detectLANIP() string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return ""
	}
	preferred := ""
	fallback := ""
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		name := strings.ToLower(iface.Name)
		virtual := strings.HasPrefix(name, "docker") || strings.HasPrefix(name, "veth") ||
			strings.HasPrefix(name, "br-") || strings.HasPrefix(name, "virbr") ||
			strings.HasPrefix(name, "vmnet") || strings.HasPrefix(name, "vboxnet") ||
			strings.HasPrefix(name, "zt") || strings.HasPrefix(name, "tailscale")
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			var ip net.IP
			switch v := addr.(type) {
			case *net.IPNet:
				ip = v.IP
			case *net.IPAddr:
				ip = v.IP
			}
			if ip == nil || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
				continue
			}
			v4 := ip.To4()
			if v4 == nil {
				continue
			}
			if virtual {
				if fallback == "" {
					fallback = v4.String()
				}
				continue
			}
			if preferred == "" {
				preferred = v4.String()
			}
		}
	}
	if preferred != "" {
		return preferred
	}
	return fallback
}

func runDockerInDir(timeout time.Duration, dir string, args ...string) (string, string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "docker", args...)
	if dir != "" {
		cmd.Dir = dir
	}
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

func dockerFailure(stderr string, err error) string {
	return dockerErrMessage(stderr, err)
}

func stripHostRootPrefix(source, hostRootAbs string) (string, bool) {
	clean := filepath.Clean(source)
	if !filepath.IsAbs(clean) {
		return "", false
	}
	rel, ok := isPathInside(hostRootAbs, clean)
	if !ok {
		return "", false
	}
	if rel == "" {
		return "/", true
	}
	return "/" + rel, true
}

func rewriteComposeBindSources(value interface{}, hostRootAbs string) bool {
	changed := false
	switch v := value.(type) {
	case map[string]interface{}:
		if typ, _ := v["type"].(string); typ == "bind" {
			if source, ok := v["source"].(string); ok {
				if mapped, ok := stripHostRootPrefix(source, hostRootAbs); ok && mapped != source {
					v["source"] = mapped
					changed = true
				}
			}
		}
		for _, child := range v {
			if rewriteComposeBindSources(child, hostRootAbs) {
				changed = true
			}
		}
	case []interface{}:
		for _, child := range v {
			if rewriteComposeBindSources(child, hostRootAbs) {
				changed = true
			}
		}
	}
	return changed
}

// prepareComposeRunFiles translates container-visible host bind paths
// (/host/...) to real host paths before handing the compose config to the
// Docker daemon. Compose files outside a host-root mapping are used as-is.
func prepareComposeRunFiles(projectDir string, files []string, projectName string) ([]string, func(), error) {
	noop := func() {}
	if len(files) == 0 {
		return nil, noop, errors.New("nenhum ficheiro compose indicado")
	}
	absDir, err := filepath.Abs(projectDir)
	if err != nil {
		return nil, noop, err
	}
	absFiles := make([]string, 0, len(files))
	for _, f := range files {
		f = strings.TrimSpace(f)
		if f == "" {
			continue
		}
		if !filepath.IsAbs(f) {
			f = filepath.Join(absDir, f)
		}
		absFiles = append(absFiles, f)
	}
	if len(absFiles) == 0 {
		return nil, noop, errors.New("nenhum ficheiro compose indicado")
	}

	hostRoot := strings.TrimSpace(os.Getenv("PIDECK_HOST_ROOT"))
	if hostRoot == "" {
		return absFiles, noop, nil
	}
	hostRootAbs, err := filepath.Abs(hostRoot)
	if err != nil {
		return absFiles, noop, nil
	}
	if _, ok := isPathInside(hostRootAbs, absDir); !ok {
		return absFiles, noop, nil
	}
	configArgs := composeArgs(absDir, absFiles)
	if projectName != "" {
		configArgs = append(configArgs, "-p", projectName)
	}
	configArgs = append(configArgs, "config", "--format", "json")
	out, errOut, err := runDockerInDir(30*time.Second, absDir, configArgs...)
	if err != nil {
		return nil, noop, fmt.Errorf("não foi possível preparar a configuração compose: %s", dockerFailure(errOut, err))
	}
	var doc map[string]interface{}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		return nil, noop, errors.New("formato de configuração compose não suportado")
	}
	if !rewriteComposeBindSources(doc, hostRootAbs) {
		return absFiles, noop, nil
	}
	data, err := json.Marshal(doc)
	if err != nil {
		return nil, noop, errors.New("não foi possível gerar a configuração compose")
	}
	tmp, err := os.CreateTemp("", "pideck-compose-*.yaml")
	if err != nil {
		return nil, noop, errors.New("não foi possível criar ficheiro temporário para o compose")
	}
	name := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(name)
		return nil, noop, errors.New("não foi possível escrever a configuração compose")
	}
	_ = tmp.Close()
	return []string{name}, func() { _ = os.Remove(name) }, nil
}

func runCompose(projectDir string, files []string, projectName string, timeout time.Duration, args ...string) error {
	runFiles, cleanup, err := prepareComposeRunFiles(projectDir, files, projectName)
	if err != nil {
		return err
	}
	defer cleanup()
	full := []string{"compose"}
	absDir, err := filepath.Abs(projectDir)
	if err == nil {
		full = append(full, "--project-directory", absDir)
	}
	for _, f := range runFiles {
		full = append(full, "-f", f)
	}
	if projectName != "" {
		full = append(full, "-p", projectName)
	}
	full = append(full, args...)
	_, errOut, err := runDockerInDir(timeout, projectDir, full...)
	if err != nil {
		return errors.New(dockerFailure(errOut, err))
	}
	return nil
}

func parseDockerfileExpose(path string) []int {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var ports []int
	seen := map[int]bool{}
	for _, match := range exposeLineRe.FindAllStringSubmatch(string(data), -1) {
		for _, token := range strings.Fields(match[1]) {
			if idx := strings.Index(token, "/"); idx >= 0 {
				proto := token[idx+1:]
				token = token[:idx]
				if !strings.EqualFold(strings.TrimSpace(proto), "tcp") {
					continue
				}
			}
			port, err := strconv.Atoi(token)
			if err != nil || port < 1 || port > 65535 || seen[port] {
				continue
			}
			seen[port] = true
			ports = append(ports, port)
		}
	}
	return ports
}

// UpProject runs `docker compose up -d` (or builds/runs a Dockerfile project)
// and returns the detected containers and published local ports.
func UpProject(input string) (ProjectInfo, error) {
	root := files.Root()
	abs, rel, err := resolveProjectDir(root, input)
	if err != nil {
		return ProjectInfo{}, err
	}
	info, err := inspectProjectRoot(abs, rel)
	if err != nil {
		return info, err
	}
	if info.Error != "" {
		return info, errors.New(info.Error)
	}
	if projectContainsSelf(info) {
		return info, errors.New("este projeto inclui o contentor do próprio PiDeck; operação bloqueada para evitar perder o acesso ao painel")
	}

	switch info.Kind {
	case "compose":
		if err := runCompose(abs, info.composeFiles(), info.Name, 10*time.Minute, "up", "-d"); err != nil {
			return info, fmt.Errorf("não foi possível arrancar o projeto com docker compose up -d: %w", err)
		}
	case "dockerfile":
		if err := upDockerfileProject(abs, info); err != nil {
			return info, err
		}
	default:
		return info, errors.New(info.Error)
	}

	Invalidate()
	updated, err := inspectProjectRoot(abs, rel)
	if err != nil {
		return info, err
	}
	return updated, nil
}

func upDockerfileProject(projectDir string, info ProjectInfo) error {
	dockerfilePath := filepath.Join(projectDir, info.Dockerfile)
	expose := parseDockerfileExpose(dockerfilePath)
	if len(expose) == 0 {
		return errors.New("o Dockerfile não declara nenhuma porta EXPOSE; adicione compose.yaml para controlar portas e volumes")
	}
	image := "pideck-" + info.Name + ":latest"
	_, errOut, err := runDockerInDir(10*time.Minute, projectDir, "build", "-t", image, "-f", dockerfilePath, projectDir)
	if err != nil {
		return errors.New("falha ao construir a imagem Docker: " + dockerFailure(errOut, err))
	}
	containerName := "pideck-" + info.Name
	if runningOut, _, err := runDocker(5*time.Second, "inspect", "-f", "{{.State.Running}}", containerName); err == nil {
		if strings.EqualFold(strings.TrimSpace(runningOut), "true") {
			return nil
		}
		_, startOut, startErr := runDocker(30*time.Second, "start", containerName)
		if startErr != nil {
			return errors.New("falha ao iniciar o contentor do projeto: " + dockerFailure(startOut, startErr))
		}
		return nil
	}
	runArgs := []string{"run", "-d",
		"--name", containerName,
		"--label", "pideck.project=" + info.Name,
	}
	for _, port := range expose {
		spec := "0.0.0.0:" + strconv.Itoa(port) + ":" + strconv.Itoa(port)
		runArgs = append(runArgs, "-p", spec)
	}
	runArgs = append(runArgs, image)
	_, errOut, err = runDockerInDir(3*time.Minute, projectDir, runArgs...)
	if err != nil {
		return errors.New("falha ao arrancar o contentor do projeto: " + dockerFailure(errOut, err))
	}
	return nil
}

// ProjectAction controls a project stack independently from its Cloudflare tunnel.
func ProjectAction(input, action string) error {
	action = strings.ToLower(strings.TrimSpace(action))
	switch action {
	case "up", "start", "stop", "restart", "down":
	default:
		return errors.New("ação de projeto inválida (use start, stop, restart, up ou down)")
	}
	if action == "up" {
		_, err := UpProject(input)
		return err
	}

	root := files.Root()
	abs, rel, err := resolveProjectDir(root, input)
	if err != nil {
		return err
	}
	info, err := inspectProjectRoot(abs, rel)
	if err != nil {
		return err
	}
	if info.Error != "" {
		return errors.New(info.Error)
	}
	if projectContainsSelf(info) {
		return errors.New("este projeto inclui o contentor do próprio PiDeck; operação bloqueada para evitar perder o acesso ao painel")
	}

	if info.Kind == "compose" {
		var args []string
		switch action {
		case "start":
			args = []string{"start"}
		case "stop":
			args = []string{"stop"}
		case "restart":
			args = []string{"restart"}
		case "down":
			args = []string{"down"}
		}
		if err := runCompose(abs, info.composeFiles(), info.Name, 3*time.Minute, args...); err != nil {
			return err
		}
		Invalidate()
		return nil
	}

	containerName := "pideck-" + info.Name
	switch action {
	case "down":
		_, errOut, err := runDocker(30*time.Second, "rm", "-f", containerName)
		if err != nil {
			return errors.New(dockerFailure(errOut, err))
		}
		Invalidate()
		return nil
	default:
		id := ""
		for _, c := range info.Containers {
			id = c.ID
			break
		}
		if id == "" {
			return errors.New("contentor do projeto não encontrado")
		}
		if err := Action(id, action); err != nil {
			return err
		}
		return nil
	}
}
