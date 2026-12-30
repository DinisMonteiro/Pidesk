package tunnel

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	testID1 = "1111111111111111111111111111111111111111111111111111111111111111"
	testID2 = "2222222222222222222222222222222222222222222222222222222222222222"
)

func clearTunnelEnv(t *testing.T) {
	t.Helper()
	for _, key := range []string{
		"PIDECK_CLOUDFLARE_CONFIG", "PIDECK_DATA_DIR", "PIDECK_CLOUDFLARE_MODE",
		"CLOUDFLARE_TUNNEL_TOKEN", "TUNNEL_TOKEN", "PIDECK_CLOUDFLARE_TOKEN",
		"CLOUDFLARE_TUNNEL_DOMAIN", "PIDECK_CLOUDFLARE_DOMAIN",
	} {
		t.Setenv(key, "")
	}
}

func TestHelperProcess(t *testing.T) {
	if os.Getenv("GO_WANT_HELPER_PROCESS") != "1" {
		return
	}
	url := "https://quick-default.trycloudflare.com"
	for i, arg := range os.Args {
		if arg == "--url" && i+1 < len(os.Args) {
			port := os.Args[i+1]
			if idx := strings.LastIndex(port, ":"); idx >= 0 {
				port = port[idx+1:]
			}
			url = "https://quick-" + port + ".trycloudflare.com"
		}
	}
	if logPath := os.Getenv("GO_HELPER_LOG"); logPath != "" {
		if f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600); err == nil {
			token, tokenSet := os.LookupEnv("TUNNEL_TOKEN")
			fmt.Fprintf(f, "args=%s\n", strings.Join(os.Args[1:], " "))
			fmt.Fprintf(f, "token=%s set=%t\n", token, tokenSet)
			_ = f.Close()
		}
	}
	fmt.Fprintln(os.Stdout, "INF |  "+url+"  |")
	time.Sleep(30 * time.Second)
	os.Exit(0)
}

func newTestManager(t *testing.T) (*Manager, string) {
	t.Helper()
	clearTunnelEnv(t)
	path := filepath.Join(t.TempDir(), "data", "cloudflare.json")
	m := New(path)
	m.lookPath = func(string) (string, error) { return "cloudflared", nil }
	t.Cleanup(func() { _ = m.StopAll() })
	return m, path
}

func installFakeCommand(t *testing.T, m *Manager) string {
	t.Helper()
	logPath := filepath.Join(t.TempDir(), "helper.log")
	t.Setenv("GO_WANT_HELPER_PROCESS", "1")
	t.Setenv("GO_HELPER_LOG", logPath)
	m.command = func(name string, args ...string) *exec.Cmd {
		cmdArgs := append([]string{"-test.run=^TestHelperProcess$", "--"}, args...)
		return exec.Command(os.Args[0], cmdArgs...)
	}
	return logPath
}

func waitFor(t *testing.T, what string, fn func() bool) {
	t.Helper()
	deadline := time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) {
		if fn() {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func targetStatus(m *Manager, id string) TargetStatus {
	st := m.Status(SecurityInfo{})
	for _, ts := range st.Targets {
		if ts.ID == id {
			return ts
		}
	}
	return TargetStatus{}
}

func waitForRunningURL(t *testing.T, m *Manager, id, wantURL string) {
	t.Helper()
	waitFor(t, "target "+id+" URL", func() bool {
		ts := targetStatus(m, id)
		return ts.Running && ts.URL == wantURL
	})
}

func TestExtractQuickURL(t *testing.T) {
	line := "2026-12-30T10:00:00Z INF |  https://brave-tiger-123.trycloudflare.com  |"
	if got := extractQuickURL(line); got != "https://brave-tiger-123.trycloudflare.com" {
		t.Fatalf("got %q", got)
	}
	if got := extractQuickURL("https://example.com"); got != "" {
		t.Fatalf("unexpected URL: %q", got)
	}
	if got := extractQuickURL("https://foo.trycloudflare.com.evil.test"); got != "" {
		t.Fatalf("expected spoofed URL to be rejected, got %q", got)
	}
}

func TestQuickTunnelProvisionFailure(t *testing.T) {
	lines := []string{"quick tunnel provisioning failed with status 429: [10000] Tunnelstore request failed"}
	msg, ok := quickTunnelProvisionFailure(lines, nil)
	if !ok || !strings.Contains(msg, "limite de pedidos") || !strings.Contains(msg, "domínio próprio") {
		t.Fatalf("expected rate-limit message, got ok=%v msg=%q", ok, msg)
	}
	if _, ok := quickTunnelProvisionFailure([]string{"connection refused"}, nil); ok {
		t.Fatal("unrelated error must not be treated as rate limit")
	}
	if _, ok := quickTunnelProvisionFailure([]string{"upstream returned error 429"}, nil); ok {
		t.Fatal("unrelated 429 must not be treated as quick tunnel provisioning failure")
	}
}

func TestStartArgs(t *testing.T) {
	tc := TargetConfig{ContainerID: testID1, ContainerName: "sgai", Port: 8000}
	quick := startArgs(Config{Mode: ModeQuick}, tc)
	if strings.Join(quick, " ") != "tunnel --no-autoupdate --url http://127.0.0.1:8000" {
		t.Fatalf("quick args = %v", quick)
	}
	token := startArgs(Config{Mode: ModeToken}, tc)
	if strings.Join(token, " ") != "tunnel --no-autoupdate run" {
		t.Fatalf("token args = %v", token)
	}
}

func TestEnvWithToken(t *testing.T) {
	t.Setenv("TUNNEL_TOKEN", "old-token")
	env := envWithToken("new-token")
	count := 0
	for _, kv := range env {
		if !strings.HasPrefix(kv, "TUNNEL_TOKEN=") {
			continue
		}
		count++
		if kv != "TUNNEL_TOKEN=new-token" {
			t.Fatalf("unexpected token env: %q", kv)
		}
	}
	if count != 1 {
		t.Fatalf("TUNNEL_TOKEN entries = %d, want 1", count)
	}

	env = envWithToken("")
	for _, kv := range env {
		if strings.HasPrefix(kv, "TUNNEL_TOKEN=") {
			t.Fatalf("empty token should remove TUNNEL_TOKEN, found %q", kv)
		}
	}
}

func TestNormalizeTarget(t *testing.T) {
	tc, err := normalizeTarget(TargetInput{ContainerID: " " + strings.ToUpper(testID1) + " ", Port: 8080})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if tc.ContainerID != testID1 || tc.ContainerName != testID1[:12] || tc.Port != 8080 {
		t.Fatalf("unexpected target: %+v", tc)
	}
	if _, err := normalizeTarget(TargetInput{ContainerID: "abc", Port: 8080}); err == nil {
		t.Fatal("expected invalid container id error")
	}
	if _, err := normalizeTarget(TargetInput{ContainerID: testID1, Port: 0}); err == nil {
		t.Fatal("expected invalid port error")
	}
	if _, err := normalizeTarget(TargetInput{ContainerID: testID1, Port: 70000}); err == nil {
		t.Fatal("expected invalid port error")
	}
}

func TestMergeConfig(t *testing.T) {
	cfg, err := mergeConfig(Config{}, Input{Mode: ModeQuick})
	if err != nil || cfg.Mode != ModeQuick {
		t.Fatalf("quick config = %+v, err = %v", cfg, err)
	}
	if _, err := mergeConfig(Config{}, Input{Mode: ModeToken, Domain: "pideck.example.com"}); err == nil {
		t.Fatal("expected missing token error")
	}
	if _, err := mergeConfig(Config{}, Input{Mode: ModeToken, Token: "tok-123"}); err == nil {
		t.Fatal("expected missing domain error")
	}
	if _, err := mergeConfig(Config{}, Input{Mode: "invalid"}); err == nil {
		t.Fatal("expected invalid mode error")
	}
	if _, err := mergeConfig(Config{}, Input{Mode: ModeToken, Token: "tok 123", Domain: "pideck.example.com"}); err == nil {
		t.Fatal("expected invalid token error")
	}
	if _, err := mergeConfig(Config{}, Input{Mode: ModeToken, Token: "tok-123", Domain: "not a domain"}); err == nil {
		t.Fatal("expected invalid domain error")
	}

	cfg = Config{Mode: ModeToken, Token: "existing-token", Domain: "old.example.com"}
	merged, err := mergeConfig(cfg, Input{Mode: ModeToken, Domain: "https://PiDeck.Example.com/"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if merged.Token != "existing-token" || merged.Domain != "pideck.example.com" || merged.Mode != ModeToken {
		t.Fatalf("unexpected merged config: %+v", merged)
	}

	merged, err = mergeConfig(Config{Token: "keep"}, Input{Mode: ModeQuick, Domain: "quick.example.com"})
	if err != nil || merged.Mode != ModeQuick || merged.Token != "keep" || merged.Domain != "quick.example.com" {
		t.Fatalf("unexpected quick config: %+v, err = %v", merged, err)
	}
}

func TestManagerConfigPersistenceAndStatus(t *testing.T) {
	clearTunnelEnv(t)
	path := filepath.Join(t.TempDir(), "data", "cloudflare.json")
	m := New(path)
	m.lookPath = func(string) (string, error) { return "cloudflared", nil }

	st := m.Status(SecurityInfo{})
	if st.Mode != ModeQuick || st.Running || st.Active != 0 || st.TokenSet || !st.Installed {
		t.Fatalf("unexpected initial status: %+v", st)
	}
	if len(st.SecurityWarnings) != 0 || st.Targets == nil || len(st.Targets) != 0 {
		t.Fatalf("unexpected initial status: %+v", st)
	}

	const token = "secret-token-value-123456"
	if err := m.Save(Input{Mode: ModeToken, Token: token, Domain: "https://Pideck.Example.com/"}); err != nil {
		t.Fatalf("Save: %v", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("config file not created: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read config: %v", err)
	}
	if !strings.Contains(string(data), `"mode": "token"`) || !strings.Contains(string(data), token) {
		t.Fatalf("unexpected config file: %s", data)
	}

	m2 := New(path)
	m2.lookPath = func(string) (string, error) { return "cloudflared", nil }
	st = m2.Status(SecurityInfo{DefaultCredentials: true, InsecureSecret: true})
	if st.Mode != ModeToken || !st.TokenSet || st.Domain != "pideck.example.com" {
		t.Fatalf("config not reloaded: %+v", st)
	}
	if !st.Insecure || len(st.SecurityWarnings) != 2 {
		t.Fatalf("expected security warnings, got %+v", st)
	}
	if !strings.Contains(st.SecurityWarnings[0], "ADMIN_PASSWORD_HASH") || !strings.Contains(st.SecurityWarnings[1], "SECRET_KEY") {
		t.Fatalf("unexpected warnings: %v", st.SecurityWarnings)
	}

	raw, err := json.Marshal(st)
	if err != nil {
		t.Fatalf("marshal status: %v", err)
	}
	if strings.Contains(string(raw), token) {
		t.Fatalf("status leaked token: %s", raw)
	}
}

func TestManagerStartQuickMultipleTargetsAndStop(t *testing.T) {
	m, path := newTestManager(t)
	logPath := installFakeCommand(t, m)

	if err := m.AddTarget(TargetInput{ContainerID: testID1, ContainerName: "sgai", Port: 8081}); err != nil {
		t.Fatalf("AddTarget 1: %v", err)
	}
	if err := m.AddTarget(TargetInput{ContainerID: testID2, ContainerName: "outro", Port: 8082}); err != nil {
		t.Fatalf("AddTarget 2: %v", err)
	}

	if err := m.StartTarget(StartInput{
		TargetInput: TargetInput{ContainerID: testID1, ContainerName: "sgai", Port: 8081},
		Mode:        ModeQuick,
	}); err != nil {
		t.Fatalf("StartTarget 1: %v", err)
	}
	if err := m.StartTarget(StartInput{
		TargetInput: TargetInput{ContainerID: testID2, ContainerName: "outro", Port: 8082},
		Mode:        ModeQuick,
	}); err != nil {
		t.Fatalf("StartTarget 2: %v", err)
	}

	id1 := targetID(testID1, 8081)
	id2 := targetID(testID2, 8082)
	waitForRunningURL(t, m, id1, "https://quick-8081.trycloudflare.com")
	waitForRunningURL(t, m, id2, "https://quick-8082.trycloudflare.com")

	st := m.Status(SecurityInfo{})
	if !st.Running || st.Active != 2 || len(st.Targets) != 2 {
		t.Fatalf("unexpected running status: %+v", st)
	}
	waitFor(t, "helper log", func() bool {
		data, err := os.ReadFile(logPath)
		if err != nil {
			return false
		}
		text := string(data)
		return strings.Contains(text, "--url http://127.0.0.1:8081") &&
			strings.Contains(text, "--url http://127.0.0.1:8082") &&
			strings.Contains(text, "token= set=false")
	})

	if err := m.StopTarget(id1); err != nil {
		t.Fatalf("StopTarget 1: %v", err)
	}
	ts1 := targetStatus(m, id1)
	if ts1.Running || ts1.URL != "" {
		t.Fatalf("target 1 still running: %+v", ts1)
	}
	if ts2 := targetStatus(m, id2); !ts2.Running {
		t.Fatalf("target 2 should still be running: %+v", ts2)
	}
	if st = m.Status(SecurityInfo{}); st.Active != 1 {
		t.Fatalf("active = %d, want 1", st.Active)
	}

	if err := m.StopAll(); err != nil {
		t.Fatalf("StopAll: %v", err)
	}
	waitFor(t, "all stopped", func() bool { return !m.Status(SecurityInfo{}).Running })

	reloaded := New(path)
	reloaded.lookPath = func(string) (string, error) { return "cloudflared", nil }
	st = reloaded.Status(SecurityInfo{})
	if len(st.Targets) != 2 || st.Running {
		t.Fatalf("targets not persisted or unexpectedly running: %+v", st)
	}
	if st.Targets[0].Port != 8081 || st.Targets[1].Port != 8082 {
		t.Fatalf("unexpected persisted targets: %+v", st.Targets)
	}
}

func TestManagerTokenModeSingleTargetAndEnv(t *testing.T) {
	m, _ := newTestManager(t)
	logPath := installFakeCommand(t, m)

	if err := m.AddTarget(TargetInput{ContainerID: testID1, ContainerName: "sgai", Port: 8081}); err != nil {
		t.Fatalf("AddTarget 1: %v", err)
	}
	if err := m.AddTarget(TargetInput{ContainerID: testID2, ContainerName: "outro", Port: 8082}); err != nil {
		t.Fatalf("AddTarget 2: %v", err)
	}
	if err := m.StartTarget(StartInput{
		TargetInput: TargetInput{ContainerID: testID1, ContainerName: "sgai", Port: 8081},
		Mode:        ModeToken,
		Token:       "secret-tunnel-token",
		Domain:      "https://App.Example.com/",
	}); err != nil {
		t.Fatalf("StartTarget token: %v", err)
	}
	id1 := targetID(testID1, 8081)
	id2 := targetID(testID2, 8082)
	waitForRunningURL(t, m, id1, "https://app.example.com")

	waitFor(t, "token helper log", func() bool {
		data, err := os.ReadFile(logPath)
		if err != nil {
			return false
		}
		text := string(data)
		return strings.Contains(text, "tunnel --no-autoupdate run") &&
			strings.Contains(text, "token=secret-tunnel-token set=true")
	})
	data, _ := os.ReadFile(logPath)
	if strings.Contains(string(data), "--url") {
		t.Fatalf("token mode must not pass --url: %s", data)
	}

	if err := m.Save(Input{Mode: ModeQuick}); err == nil || !strings.Contains(err.Error(), "pare os túneis ativos") {
		t.Fatalf("expected Save to be blocked while running, got %v", err)
	}
	if err := m.StartTarget(StartInput{
		TargetInput: TargetInput{ContainerID: testID2, ContainerName: "outro", Port: 8082},
		Mode:        ModeToken,
	}); err == nil || !strings.Contains(err.Error(), "apenas um contentor") {
		t.Fatalf("expected single target restriction in token mode, got %v", err)
	}
	if err := m.StartTarget(StartInput{
		TargetInput: TargetInput{ContainerID: testID2, ContainerName: "outro", Port: 8082},
		Mode:        ModeQuick,
	}); err == nil || !strings.Contains(err.Error(), "pare os túneis ativos antes de alterar o modo") {
		t.Fatalf("expected mode switch restriction, got %v", err)
	}

	if err := m.StopAll(); err != nil {
		t.Fatalf("StopAll: %v", err)
	}
	if err := m.StartTarget(StartInput{
		TargetInput: TargetInput{ContainerID: testID2, ContainerName: "outro", Port: 8082},
		Mode:        ModeQuick,
	}); err != nil {
		t.Fatalf("StartTarget quick after stop: %v", err)
	}
	waitForRunningURL(t, m, id2, "https://quick-8082.trycloudflare.com")
	if err := m.StopAll(); err != nil {
		t.Fatalf("StopAll 2: %v", err)
	}
}

func TestManagerTargetValidationAndPersistence(t *testing.T) {
	m, path := newTestManager(t)
	var validatedPort int
	m.SetTargetValidator(func(id, name string, port int) error {
		validatedPort = port
		if port == 9000 {
			return errors.New("porta bloqueada")
		}
		return nil
	})

	if err := m.AddTarget(TargetInput{ContainerID: testID1, ContainerName: "sgai", Port: 9000}); err == nil || !strings.Contains(err.Error(), "porta bloqueada") {
		t.Fatalf("expected validator error, got %v", err)
	}
	if validatedPort != 9000 {
		t.Fatalf("validator did not receive port: %d", validatedPort)
	}
	if st := m.Status(SecurityInfo{}); len(st.Targets) != 0 {
		t.Fatalf("invalid target should not be stored: %+v", st.Targets)
	}

	if err := m.AddTarget(TargetInput{ContainerID: testID1, ContainerName: "sgai", Port: 8081}); err != nil {
		t.Fatalf("AddTarget: %v", err)
	}
	// Re-adding the same container/port updates instead of duplicating.
	if err := m.AddTarget(TargetInput{ContainerID: testID1, ContainerName: "sgai-renomeado", Port: 8081}); err != nil {
		t.Fatalf("AddTarget duplicate: %v", err)
	}
	st := m.Status(SecurityInfo{})
	if len(st.Targets) != 1 || st.Targets[0].ContainerName != "sgai-renomeado" || st.Targets[0].LocalURL != "http://127.0.0.1:8081" {
		t.Fatalf("unexpected targets: %+v", st.Targets)
	}

	reloaded := New(path)
	reloaded.lookPath = func(string) (string, error) { return "cloudflared", nil }
	if st = reloaded.Status(SecurityInfo{}); len(st.Targets) != 1 || st.Targets[0].Port != 8081 {
		t.Fatalf("target not reloaded: %+v", st)
	}

	m.SetTargetValidator(func(id, name string, port int) error {
		if port == 9000 {
			return errors.New("porta bloqueada")
		}
		return nil
	})
	if err := m.StartTarget(StartInput{
		TargetInput: TargetInput{ContainerID: testID1, ContainerName: "sgai", Port: 9000},
		Mode:        ModeQuick,
	}); err == nil || !strings.Contains(err.Error(), "porta bloqueada") {
		t.Fatalf("expected validator error on start, got %v", err)
	}
}

func TestManagerRemoveTargetAndCloudflaredMissing(t *testing.T) {
	m, _ := newTestManager(t)
	m.lookPath = func(string) (string, error) { return "", exec.ErrNotFound }
	installFakeCommand(t, m)

	if err := m.AddTarget(TargetInput{ContainerID: testID1, ContainerName: "sgai", Port: 8081}); err != nil {
		t.Fatalf("AddTarget: %v", err)
	}
	id := targetID(testID1, 8081)
	if err := m.StartTarget(StartInput{
		TargetInput: TargetInput{ContainerID: testID1, ContainerName: "sgai", Port: 8081},
		Mode:        ModeQuick,
	}); err == nil || !strings.Contains(err.Error(), "cloudflared não encontrado") {
		t.Fatalf("expected missing binary error, got %v", err)
	}
	st := m.Status(SecurityInfo{})
	if st.Installed || st.Running || len(st.Targets) != 1 || st.Targets[0].Error == "" {
		t.Fatalf("unexpected status after missing binary: %+v", st)
	}

	m.lookPath = func(string) (string, error) { return "cloudflared", nil }
	if err := m.StartTarget(StartInput{
		TargetInput: TargetInput{ContainerID: testID1, ContainerName: "sgai", Port: 8081},
		Mode:        ModeQuick,
	}); err != nil {
		t.Fatalf("StartTarget: %v", err)
	}
	waitFor(t, "target running", func() bool { return targetStatus(m, id).Running })
	if err := m.RemoveTarget(id); err == nil || !strings.Contains(err.Error(), "pare o túnel") {
		t.Fatalf("expected running remove error, got %v", err)
	}
	if err := m.StopTarget(id); err != nil {
		t.Fatalf("StopTarget: %v", err)
	}
	if err := m.RemoveTarget(id); err != nil {
		t.Fatalf("RemoveTarget: %v", err)
	}
	if st = m.Status(SecurityInfo{}); len(st.Targets) != 0 {
		t.Fatalf("target not removed: %+v", st.Targets)
	}
	if err := m.RemoveTarget(id); err == nil {
		t.Fatal("expected not found error")
	}
}

func TestManagerResumeEnabledAcrossRestart(t *testing.T) {
	m, path := newTestManager(t)
	installFakeCommand(t, m)

	in := StartInput{
		TargetInput: TargetInput{ContainerID: testID1, ContainerName: "sgai", Port: 8081},
		Mode:        ModeQuick,
	}
	if err := m.StartTarget(in); err != nil {
		t.Fatalf("StartTarget: %v", err)
	}
	id := targetID(testID1, 8081)
	waitForRunningURL(t, m, id, "https://quick-8081.trycloudflare.com")
	ts := targetStatus(m, id)
	if ts.PID == 0 || !ts.Enabled {
		t.Fatalf("expected PID and enabled state while running: %+v", ts)
	}

	// Shutdown kills the child process but keeps the target marked for resume.
	m.Shutdown()
	waitFor(t, "target stopped after shutdown", func() bool { return !targetStatus(m, id).Running })
	if ts = targetStatus(m, id); !ts.Enabled {
		t.Fatalf("Shutdown should preserve Enabled for resume: %+v", ts)
	}

	reloaded := New(path)
	reloaded.lookPath = func(string) (string, error) { return "cloudflared", nil }
	installFakeCommand(t, reloaded)
	t.Cleanup(func() { _ = reloaded.StopAll() })
	st := reloaded.Status(SecurityInfo{})
	if len(st.Targets) != 1 || !st.Targets[0].Enabled || st.Targets[0].Running {
		t.Fatalf("unexpected persisted state before resume: %+v", st)
	}
	reloaded.ResumeEnabled()
	waitForRunningURL(t, reloaded, id, "https://quick-8081.trycloudflare.com")

	if err := reloaded.StopTarget(id); err != nil {
		t.Fatalf("StopTarget: %v", err)
	}
	if ts = targetStatus(reloaded, id); ts.Running || ts.Enabled {
		t.Fatalf("StopTarget should disable auto-resume: %+v", ts)
	}

	reloaded2 := New(path)
	reloaded2.lookPath = func(string) (string, error) { return "cloudflared", nil }
	installFakeCommand(t, reloaded2)
	t.Cleanup(func() { _ = reloaded2.StopAll() })
	reloaded2.ResumeEnabled()
	if ts = targetStatus(reloaded2, id); ts.Running || ts.Enabled {
		t.Fatalf("stopped target should not resume: %+v", ts)
	}
}

func TestDefaultConfigPath(t *testing.T) {
	clearTunnelEnv(t)
	t.Setenv("PIDECK_CLOUDFLARE_CONFIG", `C:\custom\cloudflare.json`)
	if got := DefaultConfigPath(); got != `C:\custom\cloudflare.json` {
		t.Fatalf("config override = %q", got)
	}
	t.Setenv("PIDECK_CLOUDFLARE_CONFIG", "")
	t.Setenv("PIDECK_DATA_DIR", filepath.Join("tmp", "data"))
	if got := DefaultConfigPath(); got != filepath.Join("tmp", "data", "cloudflare.json") {
		t.Fatalf("data dir config = %q", got)
	}
}
