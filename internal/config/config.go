package config

import (
	"bufio"
	"crypto/rand"
	"encoding/hex"
	"log"
	"os"
	"path/filepath"
	"strings"
)

// Config holds runtime configuration loaded from environment variables (and optional .env).
type Config struct {
	ListenAddr           string
	DBDriver             string
	DBDSN                string
	UploadDir            string
	SessionSecret        string
	InitialAdminPassword string
	CORSAllowedOrigins   []string
	TrustProxy           bool
	SecureCookie         bool
}

// Load reads optional .env in the current working directory and populates Config.
func Load() Config {
	loadDotEnv(".env")

	dbDriver := strings.ToLower(strings.TrimSpace(getEnv("DB_DRIVER", "sqlite")))
	if dbDriver == "" {
		dbDriver = "sqlite"
	}

	defaultDSN := "./data/score.db"
	if dbDriver == "mysql" {
		defaultDSN = "ujn:ujn2026@tcp(127.0.0.1:3306)/ujn?parseTime=true&charset=utf8mb4&loc=Local"
	}

	dbDSN := strings.TrimSpace(getEnv("DB_DSN", defaultDSN))
	uploadDir := strings.TrimSpace(getEnv("UPLOAD_DIR", "./data/uploads"))

	secret := strings.TrimSpace(os.Getenv("SESSION_SECRET"))
	if secret == "" {
		secret = loadOrCreateSessionSecret(dbDriver, dbDSN, uploadDir)
	}

	var corsOrigins []string
	if raw := strings.TrimSpace(os.Getenv("CORS_ALLOWED_ORIGINS")); raw != "" {
		for _, part := range strings.Split(raw, ",") {
			if trimmed := strings.TrimSpace(part); trimmed != "" {
				corsOrigins = append(corsOrigins, trimmed)
			}
		}
	}

	return Config{
		ListenAddr:           getEnv("LISTEN_ADDR", ":8080"),
		DBDriver:             dbDriver,
		DBDSN:                dbDSN,
		UploadDir:            uploadDir,
		SessionSecret:        secret,
		InitialAdminPassword: strings.TrimSpace(os.Getenv("ADMIN_PASSWORD")),
		CORSAllowedOrigins:   corsOrigins,
		TrustProxy:           parseBoolEnv("TRUST_PROXY", true),
		SecureCookie:         parseBoolEnv("SECURE_COOKIE", false),
	}
}

func loadOrCreateSessionSecret(dbDriver, dbDSN, uploadDir string) string {
	dataDir := filepath.Dir(uploadDir)
	if dbDriver == "sqlite" && dbDSN != "" && dbDSN != ":memory:" && !strings.HasPrefix(dbDSN, "file:") {
		dataDir = filepath.Dir(dbDSN)
	}
	if dataDir == "" || dataDir == "." {
		dataDir = "./data"
	}

	secretPath := filepath.Join(dataDir, ".session_secret")
	if b, err := os.ReadFile(secretPath); err == nil {
		if s := strings.TrimSpace(string(b)); len(s) >= 32 {
			return s
		}
	}

	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		log.Printf("warning: failed to generate random session secret, using ephemeral fallback: %v", err)
		return "ephemeral-dev-session-secret-change-me"
	}
	secret := hex.EncodeToString(buf)

	if err := os.MkdirAll(dataDir, 0o755); err == nil {
		if err := os.WriteFile(secretPath, []byte(secret+"\n"), 0o600); err != nil {
			log.Printf("warning: could not persist session secret to %s: %v", secretPath, err)
		}
	}
	return secret
}

func getEnv(key, fallback string) string {
	if v, ok := os.LookupEnv(key); ok {
		return v
	}
	return fallback
}

func parseBoolEnv(key string, fallback bool) bool {
	v, ok := os.LookupEnv(key)
	if !ok {
		return fallback
	}
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on", "y":
		return true
	case "0", "false", "no", "off", "n":
		return false
	default:
		return fallback
	}
}

// loadDotEnv reads simple KEY=VALUE lines without overwriting existing environment variables.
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
		idx := strings.IndexByte(line, '=')
		if idx <= 0 {
			continue
		}
		key := strings.TrimSpace(line[:idx])
		val := strings.TrimSpace(line[idx+1:])
		if len(val) >= 2 && ((val[0] == '"' && val[len(val)-1] == '"') || (val[0] == '\'' && val[len(val)-1] == '\'')) {
			val = val[1 : len(val)-1]
		}
		if _, exists := os.LookupEnv(key); !exists {
			_ = os.Setenv(key, val)
		}
	}
}
