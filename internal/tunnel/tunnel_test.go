package tunnel

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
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

func TestStartArgs(t *testing.T) {
	quick := startArgs(Config{Mode: ModeQuick}, "http://127.0.0.1:8000")
	if strings.Join(quick, " ") != "tunnel --no-autoupdate --url http://127.0.0.1:8000" {
		t.Fatalf("quick args = %v", quick)
	}
	token := startArgs(Config{Mode: ModeToken}, "http://127.0.0.1:8000")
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
	m := New(path, "http://127.0.0.1:8000")

	st := m.Status(SecurityInfo{})
	if st.Mode != ModeQuick || st.Running || st.TokenSet || !st.Installed && st.Error != "" {
		t.Fatalf("unexpected initial status: %+v", st)
	}
	if len(st.SecurityWarnings) != 0 {
		t.Fatalf("unexpected warnings: %v", st.SecurityWarnings)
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

	m2 := New(path, "http://127.0.0.1:8000")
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

func TestSaveRejectedWhileRunning(t *testing.T) {
	clearTunnelEnv(t)
	m := New(filepath.Join(t.TempDir(), "cloudflare.json"), "http://127.0.0.1:8000")
	m.running = true
	err := m.Save(Input{Mode: ModeQuick})
	if err == nil || !strings.Contains(err.Error(), "pare o túnel") {
		t.Fatalf("expected running error, got %v", err)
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
