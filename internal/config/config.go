package config

import (
	"log"
	"os"
	"strconv"

	"golang.org/x/crypto/bcrypt"
)

type Config struct {
	Port              int
	SecretKey         string
	AdminUser         string
	AdminPasswordHash string
	JWTTTLMinutes     int
}

func Load() *Config {
	cfg := &Config{
		Port:              parseInt("PORT", 8000),
		SecretKey:         SecretKey(),
		AdminUser:         os.Getenv("ADMIN_USER"),
		AdminPasswordHash: os.Getenv("ADMIN_PASSWORD_HASH"),
		JWTTTLMinutes:     parseInt("JWT_TTL_MINUTES", 60),
	}

	// Defaults for local development only
	if cfg.AdminUser == "" {
		cfg.AdminUser = "admin"
	}
	if os.Getenv("SECRET_KEY") == "" {
		log.Printf("Warning: SECRET_KEY not set; using insecure development default")
	}

	// If admin password hash is empty in dev, generate one for "admin"
	if cfg.AdminPasswordHash == "" {
		hash, err := bcrypt.GenerateFromPassword([]byte("admin"), bcrypt.DefaultCost)
		if err != nil {
			log.Printf("Warning: could not generate admin password hash: %v", err)
		} else {
			cfg.AdminPasswordHash = string(hash)
			log.Printf("Warning: ADMIN_PASSWORD_HASH not set; generated temporary hash for user %q with password 'admin' (do NOT use in production)", cfg.AdminUser)
		}
	}

	return cfg
}

// SecretKey returns the JWT signing secret from the environment, with a development fallback.
func SecretKey() string {
	if v := os.Getenv("SECRET_KEY"); v != "" {
		return v
	}
	return "dev-secret-key-change-me"
}

func parseInt(name string, fallback int) int {
	if v := os.Getenv(name); v != "" {
		if i, err := strconv.Atoi(v); err == nil {
			return i
		}
	}
	return fallback
}
