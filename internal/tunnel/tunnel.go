package tunnel

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	ModeQuick = "quick"
	ModeToken = "token"

	maxTokenLen = 4096
	maxLogLines = 20
)

var (
	quickURLRe = regexp.MustCompile(`https://[a-zA-Z0-9-]+\.trycloudflare\.com`)
	domainRe   = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
)

// Config is the persisted Cloudflare Tunnel configuration.
type Config struct {
	Mode    string         `json:"mode"`
	Token   string         `json:"token,omitempty"`
	Domain  string         `json:"domain,omitempty"`
	Targets []TargetConfig `json:"targets,omitempty"`
}

// TargetConfig identifies a Docker container and the local port exposed through cloudflared.
type TargetConfig struct {
	ContainerID   string `json:"container_id"`
	ContainerName string `json:"container_name"`
	Port          int    `json:"port"`
	Mode          string `json:"mode,omitempty"`
	Enabled       bool   `json:"enabled,omitempty"`
}

// TargetInput is sent by the web UI when adding a target container.
type TargetInput struct {
	ContainerID   string `json:"container_id"`
	ContainerName string `json:"container_name"`
	Port          int    `json:"port"`
}

// Input is sent by the web UI when saving the global tunnel configuration.
type Input struct {
	Mode   string `json:"mode"`
	Token  string `json:"token"`
	Domain string `json:"domain"`
}

// StartInput starts a tunnel for a specific container/port, optionally updating global config.
type StartInput struct {
	TargetInput
	Mode   string `json:"mode"`
	Token  string `json:"token"`
	Domain string `json:"domain"`
}

// SecurityInfo describes whether the PiDeck instance is using unsafe defaults.
type SecurityInfo struct {
	DefaultCredentials bool
	InsecureSecret     bool
}

// TargetStatus is the runtime state of one exposed container.
type TargetStatus struct {
	ID            string `json:"id"`
	ContainerID   string `json:"container_id"`
	ContainerName string `json:"container_name"`
	Port          int    `json:"port"`
	LocalURL      string `json:"local_url"`
	Mode          string `json:"mode"`
	Running       bool   `json:"running"`
	Enabled       bool   `json:"enabled"`
	PID           int    `json:"pid,omitempty"`
	URL           string `json:"url"`
	Error         string `json:"error,omitempty"`
	StartedAt     int64  `json:"started_at,omitempty"`
}

// Status is the runtime state returned to the web UI. It never contains the token.
type Status struct {
	Installed        bool           `json:"installed"`
	Running          bool           `json:"running"`
	Active           int            `json:"active"`
	Mode             string         `json:"mode"`
	Domain           string         `json:"domain"`
	TokenSet         bool           `json:"token_set"`
	ConfigPath       string         `json:"config_path"`
	Error            string         `json:"error,omitempty"`
	Targets          []TargetStatus `json:"targets"`
	Insecure         bool           `json:"insecure"`
	SecurityWarnings []string       `json:"security_warnings"`
}

// TargetValidator validates whether a container/port may be exposed (e.g. exists, is
// running, is not PiDeck itself and does not expose the PiDeck port).
type TargetValidator func(containerID, containerName string, port int) error

type targetRuntime struct {
	id        string
	cfg       TargetConfig
	cmd       *exec.Cmd
	done      chan struct{}
	running   bool
	stopping  bool
	mode      string
	url       string
	startedAt time.Time
	lastErr   string
	logTail   []string
}

// Manager controls cloudflared child processes, one per exposed container.
type Manager struct {
	mu         sync.Mutex
	configPath string
	cfg        Config
	targets    []*targetRuntime
	validate   TargetValidator
	lookPath   func(string) (string, error)
	command    func(name string, args ...string) *exec.Cmd
}

// DefaultConfigPath resolves where the tunnel configuration is persisted.
func DefaultConfigPath() string {
	if v := strings.TrimSpace(os.Getenv("PIDECK_CLOUDFLARE_CONFIG")); v != "" {
		return v
	}
	if dir := strings.TrimSpace(os.Getenv("PIDECK_DATA_DIR")); dir != "" {
		return filepath.Join(dir, "cloudflare.json")
	}
	if dir, err := os.UserConfigDir(); err == nil && dir != "" {
		return filepath.Join(dir, "pideck", "cloudflare.json")
	}
	return "pideck-cloudflare.json"
}

// New creates a tunnel manager backed by the given config path.
func New(configPath string) *Manager {
	if strings.TrimSpace(configPath) == "" {
		configPath = DefaultConfigPath()
	}
	cfg := loadConfig(configPath)
	m := &Manager{
		configPath: configPath,
		cfg:        cfg,
		lookPath:   exec.LookPath,
		command:    exec.Command,
	}
	for _, tc := range cfg.Targets {
		m.targets = append(m.targets, &targetRuntime{id: targetID(tc.ContainerID, tc.Port), cfg: tc})
	}
	return m
}

// SetTargetValidator defines the validation applied before exposing a container.
func (m *Manager) SetTargetValidator(fn TargetValidator) {
	m.mu.Lock()
	m.validate = fn
	m.mu.Unlock()
}

func (m *Manager) validateTarget(tc TargetConfig) error {
	if m.validate == nil {
		return nil
	}
	return m.validate(tc.ContainerID, tc.ContainerName, tc.Port)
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

func normalizeContainerName(name string) string {
	name = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(name), "/"))
	if len(name) > 128 {
		name = name[:128]
	}
	return name
}

func normalizeTarget(in TargetInput) (TargetConfig, error) {
	id := strings.ToLower(strings.TrimSpace(in.ContainerID))
	if !isHexID(id) {
		return TargetConfig{}, errors.New("identificador de contentor inválido")
	}
	if in.Port < 1 || in.Port > 65535 {
		return TargetConfig{}, errors.New("porta local inválida (use um valor entre 1 e 65535)")
	}
	name := normalizeContainerName(in.ContainerName)
	if name == "" {
		name = id[:12]
	}
	return TargetConfig{ContainerID: id, ContainerName: name, Port: in.Port}, nil
}

func targetID(containerID string, port int) string {
	return strings.ToLower(strings.TrimSpace(containerID)) + ":" + strconv.Itoa(port)
}

func localURLForPort(port int) string {
	return "http://127.0.0.1:" + strconv.Itoa(port)
}

func loadConfig(path string) Config {
	var cfg Config
	if data, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(data, &cfg)
	}
	cfg.Mode = strings.ToLower(strings.TrimSpace(cfg.Mode))
	cfg.Token = strings.TrimSpace(cfg.Token)
	cfg.Domain = normalizeDomain(cfg.Domain)

	if cfg.Token == "" {
		for _, key := range []string{"CLOUDFLARE_TUNNEL_TOKEN", "TUNNEL_TOKEN", "PIDECK_CLOUDFLARE_TOKEN"} {
			if v := strings.TrimSpace(os.Getenv(key)); v != "" {
				cfg.Token = v
				break
			}
		}
	}
	if cfg.Domain == "" {
		for _, key := range []string{"CLOUDFLARE_TUNNEL_DOMAIN", "PIDECK_CLOUDFLARE_DOMAIN"} {
			if v := normalizeDomain(os.Getenv(key)); v != "" {
				cfg.Domain = v
				break
			}
		}
	}
	if cfg.Mode == "" {
		if strings.EqualFold(strings.TrimSpace(os.Getenv("PIDECK_CLOUDFLARE_MODE")), ModeToken) {
			cfg.Mode = ModeToken
		} else {
			cfg.Mode = ModeQuick
		}
	}
	if cfg.Mode != ModeQuick && cfg.Mode != ModeToken {
		cfg.Mode = ModeQuick
	}

	// Drop invalid or duplicate persisted targets while keeping order.
	seen := map[string]bool{}
	clean := make([]TargetConfig, 0, len(cfg.Targets))
	for _, tc := range cfg.Targets {
		norm, err := normalizeTarget(TargetInput{ContainerID: tc.ContainerID, ContainerName: tc.ContainerName, Port: tc.Port})
		if err != nil {
			continue
		}
		id := targetID(norm.ContainerID, norm.Port)
		if seen[id] {
			continue
		}
		seen[id] = true
		if tc.Mode == ModeQuick || tc.Mode == ModeToken {
			norm.Mode = tc.Mode
		}
		norm.Enabled = tc.Enabled
		clean = append(clean, norm)
	}
	cfg.Targets = clean
	return cfg
}

func writeConfigFile(path string, cfg Config) error {
	if strings.TrimSpace(path) == "" {
		return errors.New("caminho de configuração inválido")
	}
	if dir := filepath.Dir(path); dir != "." && dir != "" {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(path, append(data, '\n'), 0o600); err != nil {
		return err
	}
	_ = os.Chmod(path, 0o600)
	return nil
}

func normalizeDomain(s string) string {
	s = strings.TrimSpace(s)
	lower := strings.ToLower(s)
	if strings.HasPrefix(lower, "https://") {
		s = s[len("https://"):]
	} else if strings.HasPrefix(lower, "http://") {
		s = s[len("http://"):]
	}
	s = strings.TrimRight(strings.TrimSpace(s), "/")
	return strings.ToLower(s)
}

func mergeConfig(existing Config, in Input) (Config, error) {
	cfg := existing
	mode := strings.ToLower(strings.TrimSpace(in.Mode))
	if mode == "" {
		mode = existing.Mode
	}
	if mode == "" {
		mode = ModeQuick
	}
	if mode != ModeQuick && mode != ModeToken {
		return Config{}, errors.New("modo inválido (use 'quick' ou 'token')")
	}
	cfg.Mode = mode

	if token := strings.TrimSpace(in.Token); token != "" {
		if len(token) > maxTokenLen {
			return Config{}, errors.New("token do túnel demasiado longo")
		}
		if strings.ContainsAny(token, " \t\r\n") {
			return Config{}, errors.New("token do túnel inválido")
		}
		cfg.Token = token
	}

	if mode == ModeToken {
		if cfg.Token == "" {
			return Config{}, errors.New("indique o token do Cloudflare Tunnel")
		}
		domain := normalizeDomain(in.Domain)
		if domain == "" {
			domain = cfg.Domain
		}
		if domain == "" {
			return Config{}, errors.New("indique o domínio configurado no Cloudflare Tunnel")
		}
		if len(domain) > 253 || !domainRe.MatchString(domain) {
			return Config{}, errors.New("domínio inválido (exemplo: app.exemplo.com)")
		}
		cfg.Domain = domain
	} else if strings.TrimSpace(in.Domain) != "" {
		domain := normalizeDomain(in.Domain)
		if len(domain) > 253 || !domainRe.MatchString(domain) {
			return Config{}, errors.New("domínio inválido (exemplo: app.exemplo.com)")
		}
		cfg.Domain = domain
	}
	return cfg, nil
}

func (m *Manager) anyRunningLocked() bool {
	for _, rt := range m.targets {
		if rt.running {
			return true
		}
	}
	return false
}

func (m *Manager) runningModeLocked() string {
	for _, rt := range m.targets {
		if rt.running && rt.mode != "" {
			return rt.mode
		}
	}
	return ""
}

func (m *Manager) findTargetLocked(id string) *targetRuntime {
	id = strings.ToLower(strings.TrimSpace(id))
	for _, rt := range m.targets {
		if rt.id == id {
			return rt
		}
	}
	return nil
}

func (m *Manager) persistLocked() error {
	targets := make([]TargetConfig, 0, len(m.targets))
	for _, rt := range m.targets {
		targets = append(targets, rt.cfg)
	}
	m.cfg.Targets = targets
	if err := writeConfigFile(m.configPath, m.cfg); err != nil {
		return fmt.Errorf("não foi possível guardar a configuração: %w", err)
	}
	return nil
}

// Save validates and persists the global tunnel configuration.
func (m *Manager) Save(in Input) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.anyRunningLocked() {
		return errors.New("pare os túneis ativos antes de alterar a configuração")
	}
	cfg, err := mergeConfig(m.cfg, in)
	if err != nil {
		return err
	}
	m.cfg = cfg
	if err := m.persistLocked(); err != nil {
		return err
	}
	return nil
}

// AddTarget validates and persists a container/port target without starting it.
func (m *Manager) AddTarget(in TargetInput) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	tc, err := normalizeTarget(in)
	if err != nil {
		return err
	}
	if err := m.validateTarget(tc); err != nil {
		return err
	}
	id := targetID(tc.ContainerID, tc.Port)
	if rt := m.findTargetLocked(id); rt != nil {
		if rt.running {
			return errors.New("pare o túnel deste contentor antes de alterar o alvo")
		}
		rt.cfg.ContainerID = tc.ContainerID
		rt.cfg.ContainerName = tc.ContainerName
		rt.cfg.Port = tc.Port
		rt.lastErr = ""
	} else {
		m.targets = append(m.targets, &targetRuntime{id: id, cfg: tc})
	}
	return m.persistLocked()
}

// RemoveTarget removes a persisted target. Running tunnels must be stopped first.
func (m *Manager) RemoveTarget(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	id = strings.ToLower(strings.TrimSpace(id))
	for i, rt := range m.targets {
		if rt.id != id {
			continue
		}
		if rt.running {
			return errors.New("pare o túnel deste contentor antes de o remover")
		}
		m.targets = append(m.targets[:i], m.targets[i+1:]...)
		return m.persistLocked()
	}
	return errors.New("contentor exposto não encontrado")
}

func startArgs(cfg Config, tc TargetConfig) []string {
	if cfg.Mode == ModeToken {
		return []string{"tunnel", "--no-autoupdate", "run"}
	}
	return []string{"tunnel", "--no-autoupdate", "--url", localURLForPort(tc.Port)}
}

func envWithToken(token string) []string {
	env := os.Environ()
	filtered := make([]string, 0, len(env)+1)
	for _, kv := range env {
		if strings.HasPrefix(kv, "TUNNEL_TOKEN=") {
			continue
		}
		filtered = append(filtered, kv)
	}
	if token == "" {
		return filtered
	}
	return append(filtered, "TUNNEL_TOKEN="+token)
}

// StartTarget starts (or updates and starts) a tunnel for a specific container/port.
func (m *Manager) StartTarget(in StartInput) error {
	return m.startTarget(in, false)
}

func (m *Manager) startTarget(in StartInput, resume bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	tc, err := normalizeTarget(in.TargetInput)
	if err != nil {
		return err
	}
	id := targetID(tc.ContainerID, tc.Port)
	rt := m.findTargetLocked(id)
	if rt != nil && rt.running {
		return errors.New("o túnel deste contentor já está em execução")
	}

	cfg, err := mergeConfig(m.cfg, Input{Mode: in.Mode, Token: in.Token, Domain: in.Domain})
	if err != nil {
		return err
	}
	if m.anyRunningLocked() && m.runningModeLocked() != cfg.Mode {
		return errors.New("pare os túneis ativos antes de alterar o modo")
	}
	if cfg.Mode == ModeToken {
		for _, other := range m.targets {
			if other.id != id && other.running {
				return errors.New("em modo token apenas um contentor pode ser exposto de cada vez; pare o túnel ativo primeiro")
			}
		}
	}
	if err := m.validateTarget(tc); err != nil {
		return err
	}

	bin, lookErr := m.lookPath("cloudflared")
	if lookErr != nil {
		msg := "cloudflared não encontrado. Instale o cloudflared ou use a imagem Docker do PiDeck."
		if rt == nil {
			rt = &targetRuntime{id: id, cfg: tc}
			m.targets = append(m.targets, rt)
		} else {
			rt.cfg.ContainerID = tc.ContainerID
			rt.cfg.ContainerName = tc.ContainerName
			rt.cfg.Port = tc.Port
		}
		if !resume {
			rt.cfg.Enabled = false
		}
		rt.cfg.Mode = cfg.Mode
		rt.lastErr = msg
		m.cfg = cfg
		_ = m.persistLocked()
		return errors.New(msg)
	}
	if rt == nil {
		rt = &targetRuntime{id: id, cfg: tc}
		m.targets = append(m.targets, rt)
	} else {
		rt.cfg.ContainerID = tc.ContainerID
		rt.cfg.ContainerName = tc.ContainerName
		rt.cfg.Port = tc.Port
	}
	mode := cfg.Mode
	rt.cfg.Mode = mode
	if !resume {
		rt.cfg.Enabled = true
	} else if !rt.cfg.Enabled {
		rt.cfg.Enabled = true
	}
	m.cfg = cfg
	if err := m.persistLocked(); err != nil {
		return err
	}

	args := startArgs(cfg, tc)
	cmd := m.command(bin, args...)
	if mode == ModeToken {
		cmd.Env = envWithToken(cfg.Token)
	} else {
		// O modo rápido nunca deve herdar um TUNNEL_TOKEN do ambiente.
		cmd.Env = envWithToken("")
	}
	sink := &lineSink{onLine: func(line string) { m.handleLine(rt, mode, line) }}
	cmd.Stdout = sink
	cmd.Stderr = sink

	rt.logTail = nil
	rt.lastErr = ""
	rt.url = ""
	if mode == ModeToken && cfg.Domain != "" {
		rt.url = "https://" + cfg.Domain
	}

	if err := cmd.Start(); err != nil {
		rt.url = ""
		if !resume {
			rt.cfg.Enabled = false
			_ = m.persistLocked()
		}
		msg := "não foi possível iniciar o cloudflared: " + err.Error()
		rt.lastErr = msg
		return errors.New(msg)
	}

	done := make(chan struct{})
	rt.cmd = cmd
	rt.done = done
	rt.running = true
	rt.stopping = false
	rt.mode = mode
	rt.startedAt = time.Now()
	go m.wait(rt, cmd, done)
	return nil
}

// ResumeEnabled restarts the tunnels that were active before PiDeck restarted.
// Targets whose containers are still starting (for example right after a host
// reboot) are retried for a bounded period instead of being given up on.
func (m *Manager) ResumeEnabled() {
	const (
		resumeRetryWindow   = 45 * time.Second
		resumeRetryInterval = 2 * time.Second
	)
	inputs := m.enabledStartInputs()
	if len(inputs) == 0 {
		return
	}
	deadline := time.Now().Add(resumeRetryWindow)
	for {
		var retry []StartInput
		for _, in := range inputs {
			m.mu.Lock()
			rt := m.findTargetLocked(targetID(in.ContainerID, in.Port))
			stillPending := rt != nil && rt.cfg.Enabled && !rt.running
			m.mu.Unlock()
			if !stillPending {
				continue
			}
			if err := m.startTarget(in, true); err != nil {
				if strings.Contains(err.Error(), "cloudflared não encontrado") {
					return
				}
				m.mu.Lock()
				if rt := m.findTargetLocked(targetID(in.ContainerID, in.Port)); rt != nil {
					rt.lastErr = err.Error()
				}
				m.mu.Unlock()
				if transientResumeError(err.Error()) {
					retry = append(retry, in)
				}
			}
		}
		inputs = retry
		if len(inputs) == 0 || time.Now().After(deadline) {
			return
		}
		time.Sleep(resumeRetryInterval)
	}
}

// transientResumeError reports whether a failed resume might succeed once the
// host finishes booting (Docker daemon or target containers still starting).
func transientResumeError(msg string) bool {
	for _, part := range []string{
		"daemon do Docker não está em execução",
		"Docker não está disponível",
		"contentor não encontrado",
		"contentor selecionado não está em execução",
	} {
		if strings.Contains(msg, part) {
			return true
		}
	}
	return false
}

func (m *Manager) enabledStartInputs() []StartInput {
	m.mu.Lock()
	defer m.mu.Unlock()
	var inputs []StartInput
	for _, rt := range m.targets {
		if !rt.cfg.Enabled || rt.running {
			continue
		}
		mode := rt.cfg.Mode
		if mode != ModeQuick && mode != ModeToken {
			mode = m.cfg.Mode
		}
		inputs = append(inputs, StartInput{
			TargetInput: TargetInput{
				ContainerID:   rt.cfg.ContainerID,
				ContainerName: rt.cfg.ContainerName,
				Port:          rt.cfg.Port,
			},
			Mode: mode,
		})
	}
	return inputs
}

func (m *Manager) wait(rt *targetRuntime, cmd *exec.Cmd, done chan struct{}) {
	err := cmd.Wait()
	m.mu.Lock()
	if rt.cmd == cmd {
		wasStopping := rt.stopping
		rt.cmd = nil
		rt.done = nil
		rt.running = false
		rt.stopping = false
		rt.startedAt = time.Time{}
		if wasStopping {
			rt.lastErr = ""
			rt.url = ""
		} else {
			tail := lastLogLine(rt.logTail)
			if msg, rateLimited := quickTunnelProvisionFailure(rt.logTail, err); rateLimited {
				rt.lastErr = msg
				// Do not auto-resume a quick tunnel that Cloudflare is
				// rate-limiting; each attempt makes the limit worse.
				if rt.cfg.Enabled {
					rt.cfg.Enabled = false
					_ = m.persistLocked()
				}
			} else {
				switch {
				case err != nil && tail != "":
					rt.lastErr = "o túnel terminou inesperadamente: " + tail
				case err != nil:
					rt.lastErr = "o túnel terminou inesperadamente: " + err.Error()
				case tail != "":
					rt.lastErr = "o túnel terminou: " + tail
				default:
					rt.lastErr = "o túnel terminou inesperadamente"
				}
			}
			rt.url = ""
		}
	}
	m.mu.Unlock()
	close(done)
}

func lastLogLine(lines []string) string {
	if len(lines) == 0 {
		return ""
	}
	return lines[len(lines)-1]
}

// quickTunnelProvisionFailure recognises Cloudflare quick-tunnel rate limits
// (HTTP 429 from Tunnelstore) and returns a clear Portuguese message.
func quickTunnelProvisionFailure(lines []string, err error) (string, bool) {
	joined := strings.Join(lines, "\n")
	if err != nil {
		joined += "\n" + err.Error()
	}
	lower := strings.ToLower(joined)
	if !strings.Contains(lower, "429") {
		return "", false
	}
	if !strings.Contains(lower, "tunnelstore") && !strings.Contains(lower, "quick tunnel provisioning") && !strings.Contains(lower, "quick tunnel") {
		return "", false
	}
	return "O Cloudflare recusou temporariamente a criação do túnel rápido (HTTP 429 — limite de pedidos). " +
		"Aguarde alguns minutos antes de tentar novamente ou use um domínio próprio com token do Cloudflare Tunnel.", true
}

func (m *Manager) handleLine(rt *targetRuntime, mode, line string) {
	line = strings.TrimSpace(line)
	if line == "" {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	rt.logTail = append(rt.logTail, line)
	if len(rt.logTail) > maxLogLines {
		rt.logTail = append([]string(nil), rt.logTail[len(rt.logTail)-maxLogLines:]...)
	}
	if mode == ModeQuick && rt.url == "" {
		if u := extractQuickURL(line); u != "" {
			rt.url = u
		}
	}
}

func (m *Manager) stopRunningLockedID(id string) error {
	m.mu.Lock()
	rt := m.findTargetLocked(id)
	if rt == nil || !rt.running || rt.cmd == nil {
		m.mu.Unlock()
		return nil
	}
	cmd := rt.cmd
	done := rt.done
	rt.stopping = true
	m.mu.Unlock()

	if cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
	if done != nil {
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			return errors.New("tempo limite ao parar o túnel")
		}
	}
	return nil
}

// StopTarget terminates the cloudflared process for a specific target and
// disables automatic resume on the next PiDeck start.
func (m *Manager) StopTarget(id string) error {
	id = strings.ToLower(strings.TrimSpace(id))
	m.mu.Lock()
	rt := m.findTargetLocked(id)
	if rt == nil {
		m.mu.Unlock()
		return nil
	}
	changed := rt.cfg.Enabled
	rt.cfg.Enabled = false
	if !rt.running {
		rt.lastErr = ""
		rt.url = ""
	}
	if changed {
		_ = m.persistLocked()
	}
	m.mu.Unlock()
	return m.stopRunningLockedID(id)
}

// StopAll terminates every running cloudflared process and disables automatic
// resume of all targets.
func (m *Manager) StopAll() error {
	m.mu.Lock()
	ids := make([]string, 0, len(m.targets))
	changed := false
	for _, rt := range m.targets {
		if rt.running {
			ids = append(ids, rt.id)
		}
		if rt.cfg.Enabled {
			rt.cfg.Enabled = false
			changed = true
		}
	}
	if changed {
		_ = m.persistLocked()
	}
	m.mu.Unlock()
	var firstErr error
	for _, id := range ids {
		if err := m.stopRunningLockedID(id); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// Shutdown terminates child processes without changing the persisted targets,
// so enabled tunnels are resumed the next time PiDeck starts.
func (m *Manager) Shutdown() {
	m.mu.Lock()
	ids := make([]string, 0, len(m.targets))
	for _, rt := range m.targets {
		if rt.running {
			ids = append(ids, rt.id)
		}
	}
	m.mu.Unlock()
	for _, id := range ids {
		_ = m.stopRunningLockedID(id)
	}
}

// Status returns the current tunnel state and security warnings.
func (m *Manager) Status(sec SecurityInfo) Status {
	m.mu.Lock()
	defer m.mu.Unlock()

	_, lookErr := m.lookPath("cloudflared")
	mode := m.cfg.Mode
	if mode == "" {
		mode = ModeQuick
	}
	targets := make([]TargetStatus, 0, len(m.targets))
	active := 0
	for _, rt := range m.targets {
		tMode := mode
		if rt.cfg.Mode == ModeQuick || rt.cfg.Mode == ModeToken {
			tMode = rt.cfg.Mode
		}
		if rt.running && rt.mode != "" {
			tMode = rt.mode
		}
		ts := TargetStatus{
			ID:            rt.id,
			ContainerID:   rt.cfg.ContainerID,
			ContainerName: rt.cfg.ContainerName,
			Port:          rt.cfg.Port,
			LocalURL:      localURLForPort(rt.cfg.Port),
			Mode:          tMode,
			Running:       rt.running,
			Enabled:       rt.cfg.Enabled,
			URL:           rt.url,
			Error:         rt.lastErr,
		}
		if rt.running {
			active++
			if rt.cmd != nil && rt.cmd.Process != nil {
				ts.PID = rt.cmd.Process.Pid
			}
			if !rt.startedAt.IsZero() {
				ts.StartedAt = rt.startedAt.UnixMilli()
			}
		}
		targets = append(targets, ts)
	}
	return Status{
		Installed:        lookErr == nil,
		Running:          active > 0,
		Active:           active,
		Mode:             mode,
		Domain:           m.cfg.Domain,
		TokenSet:         m.cfg.Token != "",
		ConfigPath:       m.configPath,
		Targets:          targets,
		Insecure:         sec.DefaultCredentials || sec.InsecureSecret,
		SecurityWarnings: securityWarnings(sec),
	}
}

func securityWarnings(sec SecurityInfo) []string {
	warnings := make([]string, 0, 2)
	if sec.DefaultCredentials {
		warnings = append(warnings, "Estão a ser usadas credenciais por omissão (admin/admin). Defina ADMIN_PASSWORD_HASH antes de expor contentores publicamente.")
	}
	if sec.InsecureSecret {
		warnings = append(warnings, "A variável SECRET_KEY não está definida com um valor seguro. Defina uma chave secreta forte antes de expor contentores publicamente.")
	}
	return warnings
}

func extractQuickURL(line string) string {
	loc := quickURLRe.FindStringIndex(line)
	if loc == nil {
		return ""
	}
	end := loc[1]
	if end < len(line) {
		c := line[end]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '.' {
			return ""
		}
	}
	return strings.ToLower(line[loc[0]:end])
}

type lineSink struct {
	mu     sync.Mutex
	buf    string
	onLine func(string)
}

func (s *lineSink) Write(p []byte) (int, error) {
	s.mu.Lock()
	s.buf += string(p)
	var lines []string
	for {
		idx := strings.IndexByte(s.buf, '\n')
		if idx < 0 {
			break
		}
		if line := strings.TrimSpace(s.buf[:idx]); line != "" {
			lines = append(lines, line)
		}
		s.buf = s.buf[idx+1:]
	}
	if len(s.buf) > 64*1024 {
		if line := strings.TrimSpace(s.buf); line != "" {
			lines = append(lines, line)
		}
		s.buf = ""
	}
	s.mu.Unlock()
	for _, line := range lines {
		s.onLine(line)
	}
	return len(p), nil
}
