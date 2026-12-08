package config

import (
	"bufio"
	"crypto/rand"
	"encoding/hex"
	"os"
	"strings"
)

type Config struct {
	Port               string
	DatabaseURL        string
	GitHubClientID     string
	GitHubClientSecret string
	GitHubRedirectURL  string
	SessionSecret      string
	KyronixBaseURL     string
	DefaultProvider    string
	DefaultModel       string
	CustomAgentID      string
	DataDir            string
}

func Load() *Config {
	loadDotEnv(".env")

	secret := os.Getenv("SESSION_SECRET")
	if secret == "" {
		// Ephemeral fallback for local dev; set SESSION_SECRET in production.
		buf := make([]byte, 32)
		_, _ = rand.Read(buf)
		secret = hex.EncodeToString(buf)
	}

	return &Config{
		Port:               getEnv("PORT", "8080"),
		DatabaseURL:        os.Getenv("DATABASE_URL"),
		GitHubClientID:     os.Getenv("GITHUB_CLIENT_ID"),
		GitHubClientSecret: os.Getenv("GITHUB_CLIENT_SECRET"),
		GitHubRedirectURL:  getEnv("GITHUB_REDIRECT_URL", "http://localhost:8080/auth/github/callback"),
		SessionSecret:      secret,
		KyronixBaseURL:     getEnv("KYRONIX_BASE_URL", "https://api.kyronix.tech"),
		DefaultProvider:    getEnv("KYRONIX_PROVIDER", "groq"),
		DefaultModel:       getEnv("KYRONIX_MODEL", "openai/gpt-oss-20b"),
		CustomAgentID:      os.Getenv("KYRONIX_CUSTOM_AGENT_ID"),
		DataDir:            getEnv("DATA_DIR", "./data"),
	}
}

func loadDotEnv(path string) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.Trim(strings.TrimSpace(v), `"'`)
		if k != "" && os.Getenv(k) == "" {
			_ = os.Setenv(k, v)
		}
	}
}

func getEnv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
