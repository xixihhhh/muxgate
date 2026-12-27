package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRotatingConfig(t *testing.T) {
	t.Setenv("MUXGATE_API_KEY", "")
	t.Setenv("MUXGATE_API_KEYS", "mg-blue, mg-green")
	t.Setenv("LUMA_API_KEY", "lm-single")
	t.Setenv("RUNWAY_API_SECRET", "rw-secret")
	t.Setenv("OPENAI_API_KEYS", "compat-1,compat-2")
	path := filepath.Join(t.TempDir(), "example.yaml")
	if err := os.WriteFile(path, []byte("server:\n  api_key: mg-legacy\nproviders:\n  luma:\n    base_url: https://example.invalid\n"), 0600); err != nil {
		t.Fatal(err)
	}
	c, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"mg-blue", "mg-green", "mg-legacy"} {
		if !c.Server.IsAdmin(key) {
			t.Fatal("admin key rejected")
		}
	}
	if c.Server.IsAdmin("") || c.Server.IsAdmin("invalid") {
		t.Fatal("unexpected access")
	}
	if c.Providers["luma"].APIKey != "lm-single" || c.Providers["luma"].BaseURL != "https://example.invalid" ||
		c.Providers["runway"].APIKey != "rw-secret" || len(c.Providers["openai"].APIKeys) != 2 {
		t.Fatal("provider setting not applied")
	}
	raw, _ := json.Marshal(c)
	for _, key := range []string{"mg-blue", "mg-legacy", "lm-single", "rw-secret", "compat-1"} {
		if strings.Contains(string(raw), key) {
			t.Fatal("exposed key")
		}
	}
	for _, keys := range []string{" ", "repeat,repeat", "abc,,xyz"} {
		t.Setenv("MUXGATE_API_KEYS", keys)
		if _, err := Load(path); err == nil {
			t.Fatal("invalid key list accepted")
		}
	}
}
