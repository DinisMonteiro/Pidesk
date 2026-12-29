package auth_test

import (
	"os"
	"testing"
	"time"

	"github.com/dinis/pideck/internal/auth"
)

func TestHashAndVerifyPassword(t *testing.T) {
	hash, err := auth.HashPassword("secret123")
	if err != nil {
		t.Fatalf("HashPassword failed: %v", err)
	}
	if err := auth.VerifyPassword(hash, "secret123"); err != nil {
		t.Fatalf("VerifyPassword failed: %v", err)
	}
	// Wrong password should fail
	if err := auth.VerifyPassword(hash, "wrongpass"); err == nil {
		t.Fatalf("VerifyPassword should fail with wrong password")
	}
}

func TestGenerateAndValidateToken(t *testing.T) {
	// Set a deterministic secret for the test
	os.Setenv("SECRET_KEY", "test-secret-key")
	defer os.Unsetenv("SECRET_KEY")

	username := "testuser"
	ttl := 10 // minutes

	token, err := auth.GenerateToken(username, ttl)
	if err != nil {
		t.Fatalf("GenerateToken failed: %v", err)
	}

	// Parse token
	claims, err := auth.ValidateToken(token)
	if err != nil {
		t.Fatalf("ValidateToken failed: %v", err)
	}
	if claims.Username != username {
		t.Errorf("Username mismatch: expected %q, got %q", username, claims.Username)
	}
	if claims.ExpiresAt == nil {
		t.Fatalf("ExpiresAt is nil")
	}
	// Ensure token is not expired
	now := time.Now()
	if claims.ExpiresAt.Time.Before(now) {
		t.Errorf("Token is already expired")
	}
	// Ensure token issued at is not in the future
	if claims.IssuedAt != nil && claims.IssuedAt.Time.After(now) {
		t.Errorf("IssuedAt is in the future")
	}
}
