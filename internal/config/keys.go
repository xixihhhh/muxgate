package config

import (
	"crypto/subtle"
	"fmt"
	"strings"
)

func (c ServerConfig) RequiresKey() bool {
	return strings.TrimSpace(c.APIKey) != "" || len(c.APIKeys) > 0
}

// Secret values are never serialized in the API configuration or health response.
func (c ServerConfig) IsAdmin(token string) bool {
	if token == "" {
		return false
	}
	match := subtle.ConstantTimeCompare([]byte(token), []byte(strings.TrimSpace(c.APIKey)))
	for _, key := range c.APIKeys {
		match |= subtle.ConstantTimeCompare([]byte(token), []byte(strings.TrimSpace(key)))
	}
	return match == 1
}

func (c *Config) validateKeys() error {
	validate := func(name, legacy string, keys []string) error {
		if len(keys) > 128 {
			return fmt.Errorf("too many %s keys", name)
		}
		seen := map[string]bool{"": true}
		if legacy != "" {
			if strings.TrimSpace(legacy) == "" {
				return fmt.Errorf("empty %s key", name)
			}
			seen[strings.TrimSpace(legacy)] = true
		}
		for _, v := range keys {
			key := strings.TrimSpace(v)
			if seen[key] {
				return fmt.Errorf("empty or duplicate %s key", name)
			}
			seen[key] = true
		}
		return nil
	}
	if err := validate("server", c.Server.APIKey, c.Server.APIKeys); err != nil {
		return err
	}
	for provider, cfg := range c.Providers {
		if len(cfg.APIKeys) > 0 && provider != "runway" && provider != "luma" && provider != "openai" {
			return fmt.Errorf("%s does not accept an api_keys list", provider)
		}
		if err := validate(provider, cfg.APIKey, cfg.APIKeys); err != nil {
			return err
		}
	}
	return nil
}
