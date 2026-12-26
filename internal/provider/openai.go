package provider

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/xixihhhh/muxgate/internal/config"
	"github.com/xixihhhh/muxgate/internal/media"
)

// OpenAIAdapter integrates OpenAI Images (/v1/images/generations) and Audio Speech (/v1/audio/speech),
// as well as OpenAI-compatible local TTS servers like Kokoro-FastAPI or CosyVoice.
type OpenAIAdapter struct {
	apiKey  string
	baseURL string
	client  *http.Client
}

func NewOpenAI(entry config.ProviderEntry, client *http.Client) *OpenAIAdapter {
	base := strings.TrimRight(entry.BaseURL, "/")
	if base == "" {
		base = "https://api.openai.com"
	}
	return &OpenAIAdapter{apiKey: entry.APIKey, baseURL: base, client: client}
}

func (a *OpenAIAdapter) Name() string { return "openai" }
func (a *OpenAIAdapter) Configured() bool {
	if strings.TrimSpace(a.apiKey) != "" {
		return true
	}
	// Allow keyless local OpenAI-compatible servers (e.g. Kokoro / CosyVoice on localhost).
	return strings.Contains(a.baseURL, "127.0.0.1") || strings.Contains(a.baseURL, "localhost")
}
func (a *OpenAIAdapter) Health() HealthInfo {
	return HealthInfo{
		Name:       a.Name(),
		Configured: a.Configured(),
		Local:      strings.Contains(a.baseURL, "127.0.0.1") || strings.Contains(a.baseURL, "localhost"),
		BaseURL:    a.baseURL,
		AuthMode:   "OPENAI_API_KEY (Bearer) or local endpoint",
	}
}

func (a *OpenAIAdapter) Submit(ctx context.Context, req *ProviderRequest) (*SubmitResult, error) {
	if !a.Configured() {
		return nil, fmt.Errorf("openai not configured: set OPENAI_API_KEY (or point OPENAI_BASE_URL to local TTS)")
	}
	if req.Model.Modality == media.ModalityAudio {
		return a.submitSpeech(ctx, req)
	}
	return a.submitImage(ctx, req)
}

func (a *OpenAIAdapter) submitImage(ctx context.Context, req *ProviderRequest) (*SubmitResult, error) {
	payload := map[string]any{
		"model":  req.Model.UpstreamModel,
		"prompt": req.Request.Prompt,
		"n":      max(req.Request.Count, 1),
	}
	if req.Request.Resolution != "" {
		payload["size"] = req.Request.Resolution
	}
	if req.Request.ExtraParams != nil {
		if q, ok := req.Request.ExtraParams["quality"].(string); ok && strings.TrimSpace(q) != "" {
			payload["quality"] = strings.TrimSpace(q)
		}
		if st, ok := req.Request.ExtraParams["style"].(string); ok && strings.TrimSpace(st) != "" {
			payload["style"] = strings.TrimSpace(st)
		}
	}
	headers := map[string]string{}
	if a.apiKey != "" {
		headers["Authorization"] = "Bearer " + a.apiKey
	}
	var resp struct {
		Data []struct {
			URL     string `json:"url"`
			B64JSON string `json:"b64_json"`
		} `json:"data"`
	}
	if err := doJSON(ctx, a.client, a.Name(), http.MethodPost, a.baseURL+"/v1/images/generations", headers, payload, &resp); err != nil {
		return nil, err
	}
	if len(resp.Data) == 0 {
		return nil, fmt.Errorf("openai images returned empty data")
	}
	var blobs []MediaBlob
	var urls []string
	for _, d := range resp.Data {
		if d.B64JSON != "" {
			raw, err := base64.StdEncoding.DecodeString(d.B64JSON)
			if err != nil {
				return nil, fmt.Errorf("decode openai b64_json: %w", err)
			}
			blobs = append(blobs, MediaBlob{Bytes: raw, ContentType: "image/png", Extension: ".png"})
			continue
		}
		if d.URL != "" {
			urls = append(urls, d.URL)
		}
	}
	var firstBytes []byte
	if len(blobs) > 0 {
		firstBytes = blobs[0].Bytes
	}
	return &SubmitResult{
		Done:        true,
		MediaBytes:  firstBytes,
		MediaBlobs:  blobs,
		MediaURLs:   urls,
		ContentType: "image/png",
		Extension:   ".png",
	}, nil
}

func (a *OpenAIAdapter) submitSpeech(ctx context.Context, req *ProviderRequest) (*SubmitResult, error) {
	voice := req.Request.Voice
	if voice == "" {
		voice = "alloy"
	}
	format := strings.ToLower(req.Request.Format)
	if format == "" {
		format = "mp3"
	}
	payload := map[string]any{
		"model":           req.Model.UpstreamModel,
		"input":           req.Request.Prompt,
		"voice":           voice,
		"response_format": format,
	}
	if req.Request.Speed > 0 {
		payload["speed"] = req.Request.Speed
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, a.baseURL+"/v1/audio/speech", bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if a.apiKey != "" {
		httpReq.Header.Set("Authorization", "Bearer "+a.apiKey)
	}
	resp, err := a.client.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("openai speech request: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 32*1024*1024))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, &HTTPError{Provider: a.Name(), StatusCode: resp.StatusCode, Body: string(body)}
	}
	ct := resp.Header.Get("Content-Type")
	if ct == "" {
		if format == "wav" {
			ct = "audio/wav"
		} else {
			ct = "audio/mpeg"
		}
	}
	return &SubmitResult{Done: true, MediaBytes: body, ContentType: ct, Extension: "." + format}, nil
}

func (a *OpenAIAdapter) Poll(_ context.Context, _ *SubmitResult, _ *ProviderRequest) (*PollResult, error) {
	return &PollResult{State: media.StatusSucceeded}, nil
}

func (a *OpenAIAdapter) Cancel(_ context.Context, _ *SubmitResult) error { return nil }
