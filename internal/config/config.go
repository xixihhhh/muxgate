package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/xixihhhh/muxgate/internal/media"
	"gopkg.in/yaml.v3"
)

// Config holds the full MuxGate server and CLI configuration.
type Config struct {
	Server    ServerConfig             `yaml:"server" json:"server"`
	Mode      media.Mode               `yaml:"mode" json:"mode"`
	DataDir   string                   `yaml:"data_dir" json:"data_dir"`
	Pricing   PricingConfig            `yaml:"pricing" json:"pricing"`
	Budget    BudgetConfig             `yaml:"budget" json:"budget"`
	Cache     CacheConfig              `yaml:"cache" json:"cache"`
	VCR       VCRConfig                `yaml:"vcr" json:"vcr"`
	Storage   StorageConfig            `yaml:"storage" json:"storage"`
	Webhook   WebhookConfig            `yaml:"webhook" json:"webhook"`
	Routes    RoutesConfig             `yaml:"routes" json:"routes"`
	Providers map[string]ProviderEntry `yaml:"providers" json:"providers"`
}

type WebhookConfig struct {
	URL           string `yaml:"url" json:"url"`
	Secret        string `yaml:"secret" json:"-"`
	MaxAttempts   int    `yaml:"max_attempts" json:"max_attempts"`
	BaseBackoffMS int    `yaml:"base_backoff_ms" json:"base_backoff_ms"`
	TimeoutSec    int    `yaml:"timeout_sec" json:"timeout_sec"`
}

type ServerConfig struct {
	Addr         string   `yaml:"addr" json:"addr"`
	PublicURL    string   `yaml:"public_url" json:"public_url"`
	APIKey       string   `yaml:"api_key" json:"-"`
	APIKeys      []string `yaml:"api_keys" json:"-"`
	PollInterval string   `yaml:"poll_interval" json:"poll_interval"`
	JobTimeout   string   `yaml:"job_timeout" json:"job_timeout"`
	Workers      int      `yaml:"workers" json:"workers"`
}

type PricingConfig struct {
	File string `yaml:"file" json:"file"`
}

type BudgetConfig struct {
	DailyUSD      float64 `yaml:"daily_usd" json:"daily_usd"`
	MonthlyUSD    float64 `yaml:"monthly_usd" json:"monthly_usd"`
	PerJobUSD     float64 `yaml:"per_job_usd" json:"per_job_usd"`
	RejectHTTP429 bool    `yaml:"reject_http_429" json:"reject_http_429"`
}

type CacheConfig struct {
	Enabled bool `yaml:"enabled" json:"enabled"`
}

type VCRConfig struct {
	Dir    string `yaml:"dir" json:"dir"`
	Record bool   `yaml:"record" json:"record"`
}

type StorageConfig struct {
	AssetsDir string   `yaml:"assets_dir" json:"assets_dir"`
	S3        S3Config `yaml:"s3" json:"s3"`
}

type S3Config struct {
	Enabled       bool   `yaml:"enabled" json:"enabled"`
	Endpoint      string `yaml:"endpoint" json:"endpoint"`
	Region        string `yaml:"region" json:"region"`
	Bucket        string `yaml:"bucket" json:"bucket"`
	Prefix        string `yaml:"prefix" json:"prefix"`
	AccessKey     string `yaml:"access_key" json:"access_key"`
	SecretKey     string `yaml:"secret_key" json:"secret_key"`
	PublicBaseURL string `yaml:"public_base_url" json:"public_base_url"`
}

type RoutesConfig struct {
	Video FallbackRoute `yaml:"video" json:"video"`
	Image FallbackRoute `yaml:"image" json:"image"`
	Audio FallbackRoute `yaml:"audio" json:"audio"`
}

type FallbackRoute struct {
	DefaultModel   string   `yaml:"default_model" json:"default_model"`
	FallbackModels []string `yaml:"fallback_models" json:"fallback_models"`
}

type ProviderEntry struct {
	APIKeys   []string `yaml:"api_keys" json:"-"`
	APIKey    string   `yaml:"api_key" json:"-"`
	SecretKey string   `yaml:"secret_key" json:"-"`
	BaseURL   string   `yaml:"base_url" json:"base_url"`
	Timeout   string   `yaml:"timeout" json:"timeout"`
}

// Default returns a safe, zero-key-ready configuration.
func Default() *Config {
	home, _ := os.UserHomeDir()
	dataDir := filepath.Join(home, ".muxgate", "data")
	if home == "" {
		dataDir = "./data"
	}
	return &Config{
		Server: ServerConfig{
			Addr:         "127.0.0.1:8787",
			PollInterval: "1500ms",
			JobTimeout:   "10m",
			Workers:      4,
		},
		Mode:    media.ModeLive,
		DataDir: dataDir,
		Budget: BudgetConfig{
			DailyUSD:   50.0,
			MonthlyUSD: 500.0,
			PerJobUSD:  10.0,
		},
		Cache: CacheConfig{
			Enabled: true,
		},
		VCR: VCRConfig{
			Record: true,
		},
		Webhook: WebhookConfig{
			MaxAttempts:   3,
			BaseBackoffMS: 500,
			TimeoutSec:    10,
		},
		Routes: RoutesConfig{
			Video: FallbackRoute{
				DefaultModel:   "seedance-2.5",
				FallbackModels: []string{"kling-3.0", "wan-3.0", "comfyui/wan2.1"},
			},
			Image: FallbackRoute{
				DefaultModel:   "gpt-image-1",
				FallbackModels: []string{"fal-flux-pro", "wan-image-2.5", "comfyui/flux-dev"},
			},
			Audio: FallbackRoute{
				DefaultModel:   "openai-tts-1",
				FallbackModels: []string{"minimax-speech-2.5"},
			},
		},
		Providers: map[string]ProviderEntry{
			"seedance":  {BaseURL: "https://ark.cn-beijing.volces.com"},
			"kling":     {BaseURL: "https://api.klingai.com"},
			"wan":       {BaseURL: "https://dashscope.aliyuncs.com"},
			"minimax":   {BaseURL: "https://api.minimaxi.chat"},
			"veo":       {BaseURL: "https://generativelanguage.googleapis.com"},
			"fal":       {BaseURL: "https://queue.fal.run"},
			"replicate": {BaseURL: "https://api.replicate.com"},
			"luma":      {BaseURL: "https://api.lumalabs.ai"},
			"runway":    {BaseURL: "https://api.dev.runwayml.com"},
			"openai":    {BaseURL: "https://api.openai.com"},
			"comfyui":   {BaseURL: "http://127.0.0.1:8188"},
			"mock":      {BaseURL: "local://mock"},
		},
	}
}

// Load reads defaults, overlays YAML config if provided, and applies environment variable overrides.
func Load(path string) (*Config, error) {
	cfg := Default()
	if strings.TrimSpace(path) != "" {
		b, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("read config %s: %w", path, err)
		}
		if err := yaml.Unmarshal(b, cfg); err != nil {
			return nil, fmt.Errorf("parse config %s: %w", path, err)
		}
	}
	cfg.applyEnv()
	cfg.finalize()
	return cfg, cfg.Validate()
}

func (c *Config) applyEnv() {
	if v := os.Getenv("MUXGATE_ADDR"); v != "" {
		c.Server.Addr = v
	}
	if v := os.Getenv("MUXGATE_PUBLIC_URL"); v != "" {
		c.Server.PublicURL = v
	}
	if v := os.Getenv("MUXGATE_API_KEY"); v != "" {
		c.Server.APIKey = v
	}
	if v := os.Getenv("MUXGATE_API_KEYS"); v != "" {
		c.Server.APIKeys = strings.Split(v, ",")
	}
	if v := os.Getenv("MUXGATE_MODE"); v != "" {
		c.Mode = media.Mode(strings.ToLower(strings.TrimSpace(v)))
	}
	if v := os.Getenv("MUXGATE_DATA_DIR"); v != "" {
		c.DataDir = v
	}
	if v := os.Getenv("MUXGATE_PRICING_FILE"); v != "" {
		c.Pricing.File = v
	}
	if v := os.Getenv("MUXGATE_BUDGET_DAILY_USD"); v != "" {
		if f, err := strconv.ParseFloat(v, 64); err == nil {
			c.Budget.DailyUSD = f
		}
	}
	if v := os.Getenv("MUXGATE_BUDGET_MONTHLY_USD"); v != "" {
		if f, err := strconv.ParseFloat(v, 64); err == nil {
			c.Budget.MonthlyUSD = f
		}
	}
	if v := os.Getenv("MUXGATE_BUDGET_PER_JOB_USD"); v != "" {
		if f, err := strconv.ParseFloat(v, 64); err == nil {
			c.Budget.PerJobUSD = f
		}
	}
	if v := os.Getenv("MUXGATE_VCR_DIR"); v != "" {
		c.VCR.Dir = v
	}
	if v := os.Getenv("MUXGATE_VCR_RECORD"); v != "" {
		c.VCR.Record = strings.EqualFold(v, "true") || v == "1"
	}
	if v := os.Getenv("MUXGATE_WEBHOOK_URL"); v != "" {
		c.Webhook.URL = v
	}
	if v := os.Getenv("MUXGATE_WEBHOOK_SECRET"); v != "" {
		c.Webhook.Secret = v
	}

	// Provider API keys and optional custom base URLs
	c.envProvider("seedance", "ARK_API_KEY", "", "ARK_BASE_URL")
	if c.Providers["seedance"].APIKey == "" {
		c.envProvider("seedance", "SEEDANCE_API_KEY", "", "SEEDANCE_BASE_URL")
	}
	c.envProvider("kling", "KLING_ACCESS_KEY", "KLING_SECRET_KEY", "KLING_BASE_URL")
	c.envProvider("wan", "DASHSCOPE_API_KEY", "", "DASHSCOPE_BASE_URL")
	c.envProvider("minimax", "MINIMAX_API_KEY", "", "MINIMAX_BASE_URL")
	c.envProvider("veo", "GEMINI_API_KEY", "", "GEMINI_BASE_URL")
	c.envProvider("fal", "FAL_KEY", "", "FAL_BASE_URL")
	c.envProvider("replicate", "REPLICATE_API_TOKEN", "", "REPLICATE_BASE_URL")
	c.envProvider("luma", "LUMA_API_KEY", "", "LUMA_BASE_URL")
	c.envProvider("runway", "RUNWAY_API_SECRET", "", "RUNWAY_BASE_URL")
	c.envProvider("openai", "OPENAI_API_KEY", "", "OPENAI_BASE_URL")
	c.envProvider("comfyui", "COMFYUI_API_KEY", "", "COMFYUI_URL")

	// Optional S3 mirror
	if v := os.Getenv("MUXGATE_S3_BUCKET"); v != "" {
		c.Storage.S3.Enabled = true
		c.Storage.S3.Bucket = v
	}
	if v := os.Getenv("MUXGATE_S3_ENDPOINT"); v != "" {
		c.Storage.S3.Endpoint = v
	}
	if v := os.Getenv("MUXGATE_S3_REGION"); v != "" {
		c.Storage.S3.Region = v
	}
	if v := os.Getenv("MUXGATE_S3_ACCESS_KEY"); v != "" {
		c.Storage.S3.AccessKey = v
	}
	if v := os.Getenv("MUXGATE_S3_SECRET_KEY"); v != "" {
		c.Storage.S3.SecretKey = v
	}
	if v := os.Getenv("MUXGATE_S3_PUBLIC_URL"); v != "" {
		c.Storage.S3.PublicBaseURL = v
	}
}

func (c *Config) envProvider(name, keyEnv, secretEnv, urlEnv string) {
	if c.Providers == nil {
		c.Providers = make(map[string]ProviderEntry)
	}
	entry := c.Providers[name]
	if keyEnv != "" {
		if v := os.Getenv(keyEnv); v != "" {
			entry.APIKey = v
		}
	}
	if keyEnv != "" && (name == "luma" || name == "runway" || name == "openai") {
		if v := os.Getenv(keyEnv + "S"); v != "" {
			entry.APIKeys = strings.Split(v, ",")
		}
	}
	if secretEnv != "" {
		if v := os.Getenv(secretEnv); v != "" {
			entry.SecretKey = v
		}
	}
	if urlEnv != "" {
		if v := os.Getenv(urlEnv); v != "" {
			entry.BaseURL = v
		}
	}
	c.Providers[name] = entry
}

func (c *Config) finalize() {
	if c.Mode == "" {
		c.Mode = media.ModeLive
	}
	if c.Server.Addr == "" {
		c.Server.Addr = "127.0.0.1:8787"
	}
	if c.Server.Workers <= 0 {
		c.Server.Workers = 4
	}
	if c.Storage.AssetsDir == "" {
		c.Storage.AssetsDir = filepath.Join(c.DataDir, "assets")
	}
	if c.VCR.Dir == "" {
		c.VCR.Dir = filepath.Join(c.DataDir, "cassettes")
	}
	if c.Storage.S3.Region == "" {
		c.Storage.S3.Region = "auto"
	}
	if c.Webhook.MaxAttempts <= 0 {
		c.Webhook.MaxAttempts = 3
	}
	if c.Webhook.BaseBackoffMS <= 0 {
		c.Webhook.BaseBackoffMS = 500
	}
	if c.Webhook.TimeoutSec <= 0 {
		c.Webhook.TimeoutSec = 10
	}
}

// Validate checks basic configuration validity.
func (c *Config) Validate() error {
	if err := c.validateKeys(); err != nil {
		return err
	}
	switch c.Mode {
	case media.ModeLive, media.ModeVCR, media.ModeDryRun:
	default:
		return fmt.Errorf("invalid mode %q (expected live, vcr, or dry-run)", c.Mode)
	}
	if c.Budget.DailyUSD < 0 || c.Budget.MonthlyUSD < 0 || c.Budget.PerJobUSD < 0 {
		return fmt.Errorf("budget limits must be non-negative")
	}
	return nil
}

// PollIntervalDuration parses server.poll_interval with a safe fallback.
func (c *Config) PollIntervalDuration() time.Duration {
	if d, err := time.ParseDuration(c.Server.PollInterval); err == nil && d > 0 {
		return d
	}
	return 1500 * time.Millisecond
}

// JobTimeoutDuration parses server.job_timeout with a safe fallback.
func (c *Config) JobTimeoutDuration() time.Duration {
	if d, err := time.ParseDuration(c.Server.JobTimeout); err == nil && d > 0 {
		return d
	}
	return 10 * time.Minute
}

// FallbackModelsFor returns configured fallback models for a modality.
func (c *Config) FallbackModelsFor(mod media.Modality) []string {
	switch mod {
	case media.ModalityVideo:
		return c.Routes.Video.FallbackModels
	case media.ModalityImage:
		return c.Routes.Image.FallbackModels
	case media.ModalityAudio:
		return c.Routes.Audio.FallbackModels
	default:
		return nil
	}
}
