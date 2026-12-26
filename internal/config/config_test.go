package config

import "testing"

func TestConfigEnvOverrides(t *testing.T) {
	t.Setenv("MUXGATE_MODE", "dry-run")
	t.Setenv("MUXGATE_BUDGET_DAILY_USD", "25.5")
	t.Setenv("ARK_API_KEY", "ark-secret")
	cfg, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Mode != "dry-run" || cfg.Budget.DailyUSD != 25.5 || cfg.Providers["seedance"].APIKey != "ark-secret" {
		t.Fatalf("env overrides not applied: %+v", cfg)
	}
}
