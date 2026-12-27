package provider

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/xixihhhh/muxgate/internal/catalog"
	"github.com/xixihhhh/muxgate/internal/config"
	"github.com/xixihhhh/muxgate/internal/media"
)

// ProviderRequest is the normalized input sent to a provider adapter.
type ProviderRequest struct {
	JobID    string
	CacheKey string
	Model    catalog.ModelSpec
	Request  media.JobRequest
}

// MediaBlob holds an inline binary artifact returned by a provider (e.g. OpenAI b64_json or Mock n > 1).
type MediaBlob struct {
	Bytes       []byte
	ContentType string
	Extension   string
}

// SubmitResult represents the immediate output of Provider.Submit.
// Synchronous adapters (e.g. OpenAI Images/TTS) set Done=true and return MediaBytes/MediaBlobs or MediaURLs directly.
// Async adapters return Done=false and a TaskID (and optional PollURL) for subsequent polling.
type SubmitResult struct {
	keySlot         uint64
	TaskID          string
	PollURL         string
	ResultURL       string
	Done            bool
	MediaURLs       []string
	MediaBytes      []byte
	MediaBlobs      []MediaBlob
	ContentType     string
	Extension       string
	DownloadHeaders map[string]string
}

// PollResult represents the status of an async upstream task.
type PollResult struct {
	State           media.JobStatus // running | succeeded | failed | cancelled
	MediaURLs       []string
	MediaBytes      []byte
	MediaBlobs      []MediaBlob
	ContentType     string
	Extension       string
	DownloadHeaders map[string]string
	Error           string
}

// HealthInfo summarizes provider configuration status for dashboard & doctor commands.
type HealthInfo struct {
	Name       string `json:"name"`
	Configured bool   `json:"configured"`
	Local      bool   `json:"local"`
	BaseURL    string `json:"base_url"`
	AuthMode   string `json:"auth_mode"`
}

// Provider is the pluggable interface implemented by every media vendor adapter.
type Provider interface {
	Name() string
	Configured() bool
	Health() HealthInfo
	Submit(ctx context.Context, req *ProviderRequest) (*SubmitResult, error)
	Poll(ctx context.Context, submit *SubmitResult, req *ProviderRequest) (*PollResult, error)
	Cancel(ctx context.Context, submit *SubmitResult) error
}

// Registry holds all registered provider adapters.
type Registry struct {
	providers map[string]Provider
}

// NewRegistry instantiates all built-in provider adapters from cfg.
func NewRegistry(cfg *config.Config, client *http.Client) *Registry {
	if client == nil {
		client = &http.Client{Timeout: 90 * time.Second}
	}
	r := &Registry{providers: make(map[string]Provider)}
	r.Register(NewSeedance(cfg.Providers["seedance"], client))
	r.Register(NewKling(cfg.Providers["kling"], client))
	r.Register(NewWan(cfg.Providers["wan"], client))
	r.Register(NewMiniMax(cfg.Providers["minimax"], client))
	r.Register(NewVeo(cfg.Providers["veo"], client))
	r.Register(NewFal(cfg.Providers["fal"], client))
	r.Register(NewReplicate(cfg.Providers["replicate"], client))
	r.Register(withKeys(NewOpenAI, cfg.Providers["openai"], client))
	r.Register(withKeys(NewLuma, cfg.Providers["luma"], client))
	r.Register(withKeys(NewRunway, cfg.Providers["runway"], client))
	r.Register(NewComfyUI(cfg.Providers["comfyui"], client))
	r.Register(NewMock(15 * time.Millisecond))
	return r
}

func (r *Registry) Register(p Provider) {
	r.providers[strings.ToLower(p.Name())] = p
}

func (r *Registry) Get(name string) (Provider, bool) {
	p, ok := r.providers[strings.ToLower(name)]
	return p, ok
}

func (r *Registry) IsConfigured(name string) bool {
	p, ok := r.Get(name)
	return ok && p.Configured()
}

func (r *Registry) HealthList() []HealthInfo {
	out := make([]HealthInfo, 0, len(r.providers))
	for _, p := range r.providers {
		out = append(out, p.Health())
	}
	slices.SortFunc(out, func(a, b HealthInfo) int {
		return strings.Compare(a.Name, b.Name)
	})
	return out
}

// HTTPError captures upstream HTTP failure details cleanly.
type HTTPError struct {
	Provider   string
	StatusCode int
	RetryAfter time.Duration
	Body       string
}

func (e *HTTPError) Error() string {
	return fmt.Sprintf("%s upstream HTTP %d: %s", e.Provider, e.StatusCode, e.Body)
}

func doJSON(ctx context.Context, client *http.Client, providerName, method, targetURL string, headers map[string]string, payload any, out any) error {
	var bodyReader io.Reader
	if payload != nil {
		b, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		bodyReader = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, targetURL, bodyReader)
	if err != nil {
		return err
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	return doRequest(client, providerName, req, out)
}

func doRequest(client *http.Client, providerName string, req *http.Request, out any) error {
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("%s request failed: %w", providerName, err)
	}
	defer resp.Body.Close()
	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
	if err != nil {
		return fmt.Errorf("%s read response: %w", providerName, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg := strings.TrimSpace(string(respBytes))
		if key := strings.TrimPrefix(req.Header.Get("Authorization"), "Bearer "); key != "" {
			msg = strings.ReplaceAll(msg, key, "[redacted]")
		}
		if len(msg) > 400 {
			msg = msg[:400]
		}
		var retryAfter time.Duration
		if hint := resp.Header.Get("Retry-After"); hint != "" {
			if sec, err := strconv.ParseUint(hint, 10, 32); err == nil {
				retryAfter = time.Duration(sec) * time.Second
			} else if when, err := http.ParseTime(hint); err == nil {
				retryAfter = max(0, time.Until(when))
			}
		}
		return &HTTPError{Provider: providerName, StatusCode: resp.StatusCode, Body: msg, RetryAfter: retryAfter}
	}
	if out != nil && len(respBytes) > 0 {
		if err := json.Unmarshal(respBytes, out); err != nil {
			return fmt.Errorf("%s decode json: %w", providerName, err)
		}
	}
	return nil
}

// signHS256JWT signs an RFC 7519 HS256 JWT token using pure Go stdlib (used by Kling AI).
func signHS256JWT(accessKey, secretKey string, now time.Time) (string, error) {
	hdr := map[string]string{"alg": "HS256", "typ": "JWT"}
	claims := map[string]any{
		"iss": accessKey,
		"exp": now.Add(30 * time.Minute).Unix(),
		"nbf": now.Add(-5 * time.Second).Unix(),
	}
	hb, err := json.Marshal(hdr)
	if err != nil {
		return "", err
	}
	cb, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	enc := base64.RawURLEncoding
	signingInput := enc.EncodeToString(hb) + "." + enc.EncodeToString(cb)
	mac := hmac.New(sha256.New, []byte(secretKey))
	mac.Write([]byte(signingInput))
	sig := enc.EncodeToString(mac.Sum(nil))
	return signingInput + "." + sig, nil
}
