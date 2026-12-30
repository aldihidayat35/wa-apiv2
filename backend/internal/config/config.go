package config

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	AppEnv           string
	AppName          string
	WorkspaceName    string
	Host             string
	Port             int
	PublicURL        string
	Timezone         string
	Location         *time.Location
	StaticDir        string
	UploadDir        string
	GowaStaticsDir   string
	MaxUploadMB      int
	SessionSecret    string
	SessionTTL       time.Duration
	CookieSecure     bool
	SimulationMode   bool
	DatabaseURL      string
	GowaMode         string
	GowaBaseURL      string
	GowaBasicAuth    string
	GowaWebhookSec   string
	GowaDeviceID     string
	GowaBusinessPhone string
	AIMode           string
	AIBaseURL        string
	AIAPIKey         string
	AIModel          string
	AIGlobalEnabled  bool
	AIDebounceSec    int
	PaymentMode      string
	PaymentProvider  string
	PaymentAPIKey    string
	PaymentWebhookSec string
	MigrationsDir    string
}

// Load reads optional dotenv file (without overriding existing OS env) and validates configuration.
func Load(envFiles ...string) (*Config, error) {
	for _, f := range envFiles {
		if f == "" {
			continue
		}
		_ = loadDotEnvIfExists(f)
	}

	cfg := &Config{
		AppEnv:            getEnv("APP_ENV", "development"),
		AppName:           getEnv("APP_NAME", "Ping!"),
		WorkspaceName:     getEnv("APP_WORKSPACE_NAME", "Bisnis Jasa WA"),
		Host:              getEnv("APP_HOST", "127.0.0.1"),
		Port:              getEnvInt("APP_PORT", 8080),
		PublicURL:         strings.TrimRight(strings.TrimSpace(getEnv("APP_PUBLIC_URL", "")), "/"),
		Timezone:          getEnv("APP_TIMEZONE", "Asia/Jakarta"),
		StaticDir:         getEnv("APP_STATIC_DIR", "frontend/dist"),
		UploadDir:         getEnv("UPLOAD_DIR", ".local/uploads"),
		GowaStaticsDir:    strings.TrimSpace(getEnv("GOWA_STATICS_DIR", "")),
		MaxUploadMB:       getEnvInt("MAX_UPLOAD_MB", 25),
		SessionSecret:     getEnv("SESSION_SECRET", ""),
		SessionTTL:        time.Duration(getEnvInt("SESSION_TTL_HOURS", 168)) * time.Hour,
		CookieSecure:      getEnvBool("COOKIE_SECURE", false),
		SimulationMode:    getEnvBool("SIMULATION_MODE", false),
		DatabaseURL:       getEnv("DATABASE_URL", ""),
		GowaMode:          strings.ToLower(getEnv("GOWA_MODE", "simulator")),
		GowaBaseURL:       getEnv("GOWA_BASE_URL", ""),
		GowaBasicAuth:     getEnv("GOWA_BASIC_AUTH", ""),
		GowaWebhookSec:    getEnv("GOWA_WEBHOOK_SECRET", ""),
		GowaDeviceID:      getEnv("GOWA_DEVICE_ID", "sim-main"),
		GowaBusinessPhone: getEnv("GOWA_BUSINESS_PHONE", "+62 812-3456-7890"),
		AIMode:            strings.ToLower(getEnv("AI_MODE", "simulator")),
		AIBaseURL:         getEnv("AI_BASE_URL", ""),
		AIAPIKey:          getEnv("AI_API_KEY", ""),
		AIModel:           getEnv("AI_MODEL", "GLM-5.3-Flash"),
		AIGlobalEnabled:   getEnvBool("AI_GLOBAL_ENABLED", true),
		AIDebounceSec:     getEnvInt("AI_DEBOUNCE_SECONDS", 10),
		PaymentMode:       strings.ToLower(getEnv("PAYMENT_MODE", "simulator")),
		PaymentProvider:   getEnv("PAYMENT_PROVIDER", "simulator"),
		PaymentAPIKey:     getEnv("PAYMENT_API_KEY", ""),
		PaymentWebhookSec: getEnv("PAYMENT_WEBHOOK_SECRET", ""),
		MigrationsDir:     getEnv("MIGRATIONS_DIR", "migrations"),
	}

	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

func (c *Config) Validate() error {
	loc, err := time.LoadLocation(c.Timezone)
	if err != nil {
		return fmt.Errorf("invalid APP_TIMEZONE %q: %w", c.Timezone, err)
	}
	c.Location = loc

	if c.Port < 1 || c.Port > 65535 {
		return fmt.Errorf("invalid APP_PORT: %d", c.Port)
	}
	if strings.TrimSpace(c.DatabaseURL) == "" {
		return errors.New("DATABASE_URL is required")
	}
	if len(c.SessionSecret) < 16 {
		return errors.New("SESSION_SECRET must be at least 16 characters")
	}
	if strings.EqualFold(c.AppEnv, "production") {
		if c.SimulationMode {
			return errors.New("SIMULATION_MODE must be false when APP_ENV=production")
		}
		if len(c.SessionSecret) < 32 {
			return errors.New("SESSION_SECRET must be at least 32 characters in production")
		}
		if c.GowaMode == "simulator" {
			return errors.New("GOWA_MODE cannot be simulator in production")
		}
		if c.PaymentMode == "simulator" {
			return errors.New("PAYMENT_MODE cannot be simulator in production")
		}
	}
	if c.GowaMode != "simulator" && c.GowaMode != "live" {
		return fmt.Errorf("invalid GOWA_MODE %q (expected simulator or live)", c.GowaMode)
	}
	if c.AIMode != "simulator" && c.AIMode != "live" {
		return fmt.Errorf("invalid AI_MODE %q (expected simulator or live)", c.AIMode)
	}
	if c.PaymentMode != "simulator" && c.PaymentMode != "live" {
		return fmt.Errorf("invalid PAYMENT_MODE %q (expected simulator or live)", c.PaymentMode)
	}
	return nil
}

func (c *Config) Addr() string {
	return fmt.Sprintf("%s:%d", c.Host, c.Port)
}

func getEnv(key, fallback string) string {
	if v, ok := os.LookupEnv(key); ok {
		return v
	}
	return fallback
}

func getEnvInt(key string, fallback int) int {
	v, ok := os.LookupEnv(key)
	if !ok || strings.TrimSpace(v) == "" {
		return fallback
	}
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil {
		return fallback
	}
	return n
}

func getEnvBool(key string, fallback bool) bool {
	v, ok := os.LookupEnv(key)
	if !ok || strings.TrimSpace(v) == "" {
		return fallback
	}
	b, err := strconv.ParseBool(strings.TrimSpace(v))
	if err != nil {
		return fallback
	}
	return b
}

func loadDotEnvIfExists(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()

	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		idx := strings.IndexByte(line, '=')
		if idx <= 0 {
			continue
		}
		k := strings.TrimSpace(line[:idx])
		v := strings.TrimSpace(line[idx+1:])
		v = strings.Trim(v, `"'`)
		if _, exists := os.LookupEnv(k); !exists {
			_ = os.Setenv(k, v)
		}
	}
	return sc.Err()
}
