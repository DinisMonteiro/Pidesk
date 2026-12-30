package tunnel

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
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
	Mode   string `json:"mode"`
	Token  string `json:"token,omitempty"`
	Domain string `json:"domain,omitempty"`
}

// Input is sent by the web UI when saving or starting a tunnel.
type Input struct {
	Mode   string `json:"mode"`
	Token  string `json:"token"`
	Domain string `json:"domain"`
}

// SecurityInfo describes whether the PiDeck instance is using unsafe defaults.
type SecurityInfo struct {
	DefaultCredentials bool
	InsecureSecret     bool
}

// Status is the runtime state returned to the web UI. It never contains the token.
type Status struct {
	Installed        bool     `json:"installed"`
	Running          bool     `json:"running"`
	Mode             string   `json:"mode"`
	URL              string   `json:"url"`
	Domain           string   `json:"domain"`
	TokenSet         bool     `json:"token_set"`
	LocalURL         string   `json:"local_url"`
	ConfigPath       string   `json:"config_path"`
	Error            string   `json:"error,omitempty"`
	StartedAt        int64    `json:"started_at,omitempty"`
	Insecure         bool     `json:"insecure"`
	SecurityWarnings []string `json:"security_warnings"`
}

// Manager controls a single cloudflared child process.
type Manager struct {
	mu         sync.Mutex
	configPath string
	localURL   string
	cfg        Config
	cmd        *exec.Cmd
	done       chan struct{}
	running    bool
	stopping   bool
	mode       string
	url        string
	startedAt  time.Time
	lastErr    string
	logTail    []string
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
func New(configPath, localURL string) *Manager {
	if strings.TrimSpace(configPath) == "" {
		configPath = DefaultConfigPath()
	}
	if strings.TrimSpace(localURL) == "" {
		localURL = "http://127.0.0.1:8000"
	}
	return &Manager{
		configPath: configPath,
		localURL:   localURL,
		cfg:        loadConfig(configPath),
	}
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
			return Config{}, errors.New("indique o domínio configurado no Cloudflare Tunnel")
		}
		if len(domain) > 253 || !domainRe.MatchString(domain) {
			return Config{}, errors.New("domínio inválido (exemplo: pideck.exemplo.com)")
		}
		cfg.Domain = domain
	} else if strings.TrimSpace(in.Domain) != "" {
		domain := normalizeDomain(in.Domain)
		if len(domain) > 253 || !domainRe.MatchString(domain) {
			return Config{}, errors.New("domínio inválido (exemplo: pideck.exemplo.com)")
		}
		cfg.Domain = domain
	}
	return cfg, nil
}

// Save validates and persists the tunnel configuration.
func (m *Manager) Save(in Input) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.running {
		return errors.New("pare o túnel antes de alterar a configuração")
	}
	cfg, err := mergeConfig(m.cfg, in)
	if err != nil {
		return err
	}
	if err := writeConfigFile(m.configPath, cfg); err != nil {
		return fmt.Errorf("não foi possível guardar a configuração: %w", err)
	}
	m.cfg = cfg
	return nil
}

func startArgs(cfg Config, localURL string) []string {
	if cfg.Mode == ModeToken {
		return []string{"tunnel", "--no-autoupdate", "run"}
	}
	return []string{"tunnel", "--no-autoupdate", "--url", localURL}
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

// Start launches cloudflared. If in is non-nil, the configuration is validated
// and persisted before starting.
func (m *Manager) Start(in *Input) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.running {
		return errors.New("o túnel já está em execução")
	}
	if in != nil {
		cfg, err := mergeConfig(m.cfg, *in)
		if err != nil {
			return err
		}
		if err := writeConfigFile(m.configPath, cfg); err != nil {
			return fmt.Errorf("não foi possível guardar a configuração: %w", err)
		}
		m.cfg = cfg
	}
	if m.cfg.Mode == ModeToken && m.cfg.Token == "" {
		return errors.New("indique o token do Cloudflare Tunnel")
	}
	if m.cfg.Mode == ModeToken && m.cfg.Domain == "" {
		return errors.New("indique o domínio configurado no Cloudflare Tunnel")
	}

	bin, err := exec.LookPath("cloudflared")
	if err != nil {
		msg := "cloudflared não encontrado. Instale o cloudflared ou use a imagem Docker do PiDeck."
		m.lastErr = msg
		return errors.New(msg)
	}

	mode := m.cfg.Mode
	args := startArgs(m.cfg, m.localURL)
	cmd := exec.Command(bin, args...)
	if mode == ModeToken {
		cmd.Env = envWithToken(m.cfg.Token)
	} else {
		// O modo rápido nunca deve herdar um TUNNEL_TOKEN do ambiente.
		cmd.Env = envWithToken("")
	}
	sink := &lineSink{onLine: func(line string) { m.handleLine(mode, line) }}
	cmd.Stdout = sink
	cmd.Stderr = sink

	m.logTail = nil
	m.lastErr = ""
	m.url = ""
	if mode == ModeToken && m.cfg.Domain != "" {
		m.url = "https://" + m.cfg.Domain
	}

	if err := cmd.Start(); err != nil {
		m.url = ""
		msg := "não foi possível iniciar o cloudflared: " + err.Error()
		m.lastErr = msg
		return errors.New(msg)
	}

	done := make(chan struct{})
	m.cmd = cmd
	m.done = done
	m.running = true
	m.stopping = false
	m.mode = mode
	m.startedAt = time.Now()
	go m.wait(cmd, done)
	return nil
}

func (m *Manager) wait(cmd *exec.Cmd, done chan struct{}) {
	err := cmd.Wait()
	m.mu.Lock()
	if m.cmd == cmd {
		wasStopping := m.stopping
		m.cmd = nil
		m.done = nil
		m.running = false
		m.stopping = false
		m.startedAt = time.Time{}
		if wasStopping {
			m.lastErr = ""
			m.url = ""
		} else {
			tail := m.lastLogLineLocked()
			switch {
			case err != nil && tail != "":
				m.lastErr = "o túnel terminou inesperadamente: " + tail
			case err != nil:
				m.lastErr = "o túnel terminou inesperadamente: " + err.Error()
			case tail != "":
				m.lastErr = "o túnel terminou: " + tail
			default:
				m.lastErr = "o túnel terminou inesperadamente"
			}
			m.url = ""
		}
	}
	m.mu.Unlock()
	close(done)
}

func (m *Manager) lastLogLineLocked() string {
	if len(m.logTail) == 0 {
		return ""
	}
	return m.logTail[len(m.logTail)-1]
}

func (m *Manager) handleLine(mode, line string) {
	line = strings.TrimSpace(line)
	if line == "" {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.logTail = append(m.logTail, line)
	if len(m.logTail) > maxLogLines {
		m.logTail = append([]string(nil), m.logTail[len(m.logTail)-maxLogLines:]...)
	}
	if mode == ModeQuick && m.url == "" {
		if u := extractQuickURL(line); u != "" {
			m.url = u
		}
	}
}

// Stop terminates the running cloudflared process.
func (m *Manager) Stop() error {
	m.mu.Lock()
	if !m.running || m.cmd == nil {
		m.mu.Unlock()
		return nil
	}
	cmd := m.cmd
	done := m.done
	m.stopping = true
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

// Status returns the current tunnel state and security warnings.
func (m *Manager) Status(sec SecurityInfo) Status {
	m.mu.Lock()
	defer m.mu.Unlock()

	_, lookErr := exec.LookPath("cloudflared")
	mode := m.cfg.Mode
	if m.running && m.mode != "" {
		mode = m.mode
	}
	if mode == "" {
		mode = ModeQuick
	}
	st := Status{
		Installed:        lookErr == nil,
		Running:          m.running,
		Mode:             mode,
		URL:              m.url,
		Domain:           m.cfg.Domain,
		TokenSet:         m.cfg.Token != "",
		LocalURL:         m.localURL,
		ConfigPath:       m.configPath,
		Error:            m.lastErr,
		Insecure:         sec.DefaultCredentials || sec.InsecureSecret,
		SecurityWarnings: securityWarnings(sec),
	}
	if m.running && !m.startedAt.IsZero() {
		st.StartedAt = m.startedAt.UnixMilli()
	}
	return st
}

func securityWarnings(sec SecurityInfo) []string {
	warnings := make([]string, 0, 2)
	if sec.DefaultCredentials {
		warnings = append(warnings, "Estão a ser usadas credenciais por omissão (admin/admin). Defina ADMIN_PASSWORD_HASH antes de expor o PiDeck publicamente.")
	}
	if sec.InsecureSecret {
		warnings = append(warnings, "A variável SECRET_KEY não está definida com um valor seguro. Defina uma chave secreta forte antes de expor o PiDeck publicamente.")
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
