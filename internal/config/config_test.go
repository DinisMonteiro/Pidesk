package config

import (
	"testing"

	"golang.org/x/crypto/bcrypt"
)

func TestLoadFlagsDefaultCredentialsAndSecret(t *testing.T) {
	t.Setenv("SECRET_KEY", "")
	t.Setenv("ADMIN_USER", "")
	t.Setenv("ADMIN_PASSWORD_HASH", "")

	cfg := Load()
	if !cfg.DefaultCredentials {
		t.Fatal("expected DefaultCredentials=true with generated admin/admin hash")
	}
	if !cfg.InsecureSecret {
		t.Fatal("expected InsecureSecret=true without SECRET_KEY")
	}
	if cfg.AdminUser != "admin" {
		t.Fatalf("AdminUser = %q, want admin", cfg.AdminUser)
	}
	if err := bcrypt.CompareHashAndPassword([]byte(cfg.AdminPasswordHash), []byte("admin")); err != nil {
		t.Fatalf("generated hash does not match admin: %v", err)
	}
}

func TestLoadFlagsSecureConfiguration(t *testing.T) {
	hash, err := bcrypt.GenerateFromPassword([]byte("uma-palavra-passe-forte"), bcrypt.MinCost)
	if err != nil {
		t.Fatalf("hash: %v", err)
	}
	t.Setenv("SECRET_KEY", "chave-secreta-forte-e-aleatoria-1234567890")
	t.Setenv("ADMIN_USER", "operador")
	t.Setenv("ADMIN_PASSWORD_HASH", string(hash))

	cfg := Load()
	if cfg.DefaultCredentials {
		t.Fatal("expected DefaultCredentials=false")
	}
	if cfg.InsecureSecret {
		t.Fatal("expected InsecureSecret=false")
	}
}

func TestLoadFlagsAdminHashWithDefaultPassword(t *testing.T) {
	hash, err := bcrypt.GenerateFromPassword([]byte("admin"), bcrypt.MinCost)
	if err != nil {
		t.Fatalf("hash: %v", err)
	}
	t.Setenv("SECRET_KEY", "muda-esta-chave-secreta-em-producao")
	t.Setenv("ADMIN_USER", "admin")
	t.Setenv("ADMIN_PASSWORD_HASH", string(hash))

	cfg := Load()
	if !cfg.DefaultCredentials {
		t.Fatal("expected DefaultCredentials=true for admin/admin hash")
	}
	if !cfg.InsecureSecret {
		t.Fatal("expected placeholder SECRET_KEY to be flagged as insecure")
	}
}
