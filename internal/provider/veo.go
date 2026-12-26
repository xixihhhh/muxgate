package provider

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/xixihhhh/muxgate/internal/config"
	"github.com/xixihhhh/muxgate/internal/media"
)

// VeoAdapter integrates Google Gemini / Veo long-running video generation operations.
type VeoAdapter struct {
	apiKey  string
	baseURL string
	client  *http.Client
}

func NewVeo(entry config.ProviderEntry, client *http.Client) *VeoAdapter {
	base := strings.TrimRight(entry.BaseURL, "/")
	if base == "" {
		base = "https://generativelanguage.googleapis.com"
	}
	return &VeoAdapter{apiKey: entry.APIKey, baseURL: base, client: client}
}

func (a *VeoAdapter) Name() string     { return "veo" }
func (a *VeoAdapter) Configured() bool { return strings.TrimSpace(a.apiKey) != "" }
func (a *VeoAdapter) Health() HealthInfo {
	return HealthInfo{Name: a.Name(), Configured: a.Configured(), BaseURL: a.baseURL, AuthMode: "GEMINI_API_KEY (x-goog-api-key)"}
}

func (a *VeoAdapter) Submit(ctx context.Context, req *ProviderRequest) (*SubmitResult, error) {
	if !a.Configured() {
		return nil, fmt.Errorf("veo not configured: set GEMINI_API_KEY")
	}
	params := map[string]any{}
	if req.Request.AspectRatio != "" {
		params["aspectRatio"] = req.Request.AspectRatio
	}
	if req.Request.DurationSec > 0 {
		params["durationSeconds"] = int(req.Request.DurationSec)
	}
	if req.Request.Resolution != "" {
		params["resolution"] = req.Request.Resolution
	}
	payload := map[string]any{
		"instances":  []map[string]any{{"prompt": req.Request.Prompt}},
		"parameters": params,
	}
	headers := map[string]string{"x-goog-api-key": a.apiKey}
	url := fmt.Sprintf("%s/v1beta/models/%s:predictLongRunning", a.baseURL, req.Model.UpstreamModel)
	var resp struct {
		Name string `json:"name"`
	}
	if err := doJSON(ctx, a.client, a.Name(), http.MethodPost, url, headers, payload, &resp); err != nil {
		return nil, err
	}
	if resp.Name == "" {
		return nil, fmt.Errorf("veo returned empty operation name")
	}
	return &SubmitResult{TaskID: resp.Name}, nil
}

func (a *VeoAdapter) Poll(ctx context.Context, submit *SubmitResult, _ *ProviderRequest) (*PollResult, error) {
	headers := map[string]string{"x-goog-api-key": a.apiKey}
	opPath := strings.TrimLeft(submit.TaskID, "/")
	url := fmt.Sprintf("%s/v1beta/%s", a.baseURL, opPath)
	var resp struct {
		Done  bool `json:"done"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
		Response struct {
			GenerateVideoResponse struct {
				GeneratedSamples []struct {
					Video struct {
						URI string `json:"uri"`
					} `json:"video"`
				} `json:"generatedSamples"`
			} `json:"generateVideoResponse"`
		} `json:"response"`
	}
	if err := doJSON(ctx, a.client, a.Name(), http.MethodGet, url, headers, nil, &resp); err != nil {
		return nil, err
	}
	if !resp.Done {
		return &PollResult{State: media.StatusRunning}, nil
	}
	if resp.Error != nil {
		return &PollResult{State: media.StatusFailed, Error: resp.Error.Message}, nil
	}
	var urls []string
	for _, s := range resp.Response.GenerateVideoResponse.GeneratedSamples {
		if s.Video.URI != "" {
			urls = append(urls, s.Video.URI)
		}
	}
	if len(urls) == 0 {
		return &PollResult{State: media.StatusFailed, Error: "veo completed without video uri"}, nil
	}
	return &PollResult{
		State:           media.StatusSucceeded,
		MediaURLs:       urls,
		ContentType:     "video/mp4",
		Extension:       ".mp4",
		DownloadHeaders: map[string]string{"x-goog-api-key": a.apiKey},
	}, nil
}

func (a *VeoAdapter) Cancel(_ context.Context, _ *SubmitResult) error { return nil }
