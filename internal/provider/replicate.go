package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/xixihhhh/muxgate/internal/config"
	"github.com/xixihhhh/muxgate/internal/media"
)

// ReplicateAdapter integrates Replicate Predictions API.
type ReplicateAdapter struct {
	apiKey  string
	baseURL string
	client  *http.Client
}

func NewReplicate(entry config.ProviderEntry, client *http.Client) *ReplicateAdapter {
	base := strings.TrimRight(entry.BaseURL, "/")
	if base == "" {
		base = "https://api.replicate.com"
	}
	return &ReplicateAdapter{apiKey: entry.APIKey, baseURL: base, client: client}
}

func (a *ReplicateAdapter) Name() string     { return "replicate" }
func (a *ReplicateAdapter) Configured() bool { return strings.TrimSpace(a.apiKey) != "" }
func (a *ReplicateAdapter) Health() HealthInfo {
	return HealthInfo{Name: a.Name(), Configured: a.Configured(), BaseURL: a.baseURL, AuthMode: "REPLICATE_API_TOKEN (Bearer)"}
}

func (a *ReplicateAdapter) Submit(ctx context.Context, req *ProviderRequest) (*SubmitResult, error) {
	if !a.Configured() {
		return nil, fmt.Errorf("replicate not configured: set REPLICATE_API_TOKEN")
	}
	input := map[string]any{"prompt": req.Request.Prompt}
	if req.Request.AspectRatio != "" {
		input["aspect_ratio"] = req.Request.AspectRatio
	}
	if req.Request.DurationSec > 0 {
		input["duration"] = int(req.Request.DurationSec)
	}
	if req.Request.Seed != nil {
		input["seed"] = *req.Request.Seed
	}
	payload := map[string]any{"input": input}
	target := fmt.Sprintf("%s/v1/models/%s/predictions", a.baseURL, strings.TrimLeft(req.Model.UpstreamModel, "/"))
	headers := map[string]string{"Authorization": "Bearer " + a.apiKey}

	var resp struct {
		ID   string `json:"id"`
		URLs struct {
			Get    string `json:"get"`
			Cancel string `json:"cancel"`
		} `json:"urls"`
	}
	if err := doJSON(ctx, a.client, a.Name(), http.MethodPost, target, headers, payload, &resp); err != nil {
		return nil, err
	}
	if resp.ID == "" {
		return nil, fmt.Errorf("replicate returned empty prediction id")
	}
	pollURL := resp.URLs.Get
	if pollURL == "" {
		pollURL = fmt.Sprintf("%s/v1/predictions/%s", a.baseURL, resp.ID)
	}
	return &SubmitResult{TaskID: resp.ID, PollURL: pollURL}, nil
}

func (a *ReplicateAdapter) Poll(ctx context.Context, submit *SubmitResult, req *ProviderRequest) (*PollResult, error) {
	headers := map[string]string{"Authorization": "Bearer " + a.apiKey}
	var resp struct {
		Status string          `json:"status"`
		Output json.RawMessage `json:"output"`
		Error  string          `json:"error"`
	}
	if err := doJSON(ctx, a.client, a.Name(), http.MethodGet, submit.PollURL, headers, nil, &resp); err != nil {
		return nil, err
	}
	switch strings.ToLower(resp.Status) {
	case "succeeded":
		var urls []string
		var single string
		if err := json.Unmarshal(resp.Output, &single); err == nil && single != "" {
			urls = append(urls, single)
		} else {
			_ = json.Unmarshal(resp.Output, &urls)
		}
		if len(urls) == 0 {
			return &PollResult{State: media.StatusFailed, Error: "replicate succeeded with empty output"}, nil
		}
		ct, ext := "video/mp4", ".mp4"
		if req.Model.Modality == media.ModalityImage {
			ct, ext = "image/png", ".png"
		}
		return &PollResult{State: media.StatusSucceeded, MediaURLs: urls, ContentType: ct, Extension: ext}, nil
	case "failed":
		return &PollResult{State: media.StatusFailed, Error: resp.Error}, nil
	case "canceled", "cancelled":
		return &PollResult{State: media.StatusCancelled}, nil
	default:
		return &PollResult{State: media.StatusRunning}, nil
	}
}

func (a *ReplicateAdapter) Cancel(ctx context.Context, submit *SubmitResult) error {
	if !a.Configured() || submit.TaskID == "" {
		return nil
	}
	headers := map[string]string{"Authorization": "Bearer " + a.apiKey}
	url := fmt.Sprintf("%s/v1/predictions/%s/cancel", a.baseURL, submit.TaskID)
	return doJSON(ctx, a.client, a.Name(), http.MethodPost, url, headers, nil, nil)
}
