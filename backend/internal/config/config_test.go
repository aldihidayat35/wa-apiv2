package config

import "testing"

func validBaseConfig() *Config {
	return &Config{
		AppEnv:         "development",
		Port:           8080,
		Timezone:       "Asia/Jakarta",
		DatabaseURL:    "postgres://postgres@127.0.0.1:5432/gowa_biz_test?sslmode=disable",
		SessionSecret:  "this-is-a-secure-test-secret-key-32b",
		SimulationMode: true,
		GowaMode:       "simulator",
		AIMode:         "simulator",
		PaymentMode:    "simulator",
	}
}

func TestConfigValidateDevOK(t *testing.T) {
	if err := validBaseConfig().Validate(); err != nil {
		t.Fatalf("expected valid dev config, got error: %v", err)
	}
}

func TestConfigRejectsSimulationInProd(t *testing.T) {
	cfg := validBaseConfig()
	cfg.AppEnv = "production"
	cfg.SimulationMode = true
	if err := cfg.Validate(); err == nil {
		t.Fatal("expected error when SIMULATION_MODE=true in production")
	}
}

func TestConfigRejectsSimulatorAdaptersInProd(t *testing.T) {
	cfg := validBaseConfig()
	cfg.AppEnv = "production"
	cfg.SimulationMode = false
	cfg.GowaMode = "simulator"
	cfg.PaymentMode = "live"
	if err := cfg.Validate(); err == nil {
		t.Fatal("expected error when GOWA_MODE=simulator in production")
	}

	cfg.GowaMode = "live"
	cfg.PaymentMode = "simulator"
	if err := cfg.Validate(); err == nil {
		t.Fatal("expected error when PAYMENT_MODE=simulator in production")
	}
}

func TestConfigRejectsShortSecret(t *testing.T) {
	cfg := validBaseConfig()
	cfg.SessionSecret = "short"
	if err := cfg.Validate(); err == nil {
		t.Fatal("expected error for short SESSION_SECRET")
	}
}
