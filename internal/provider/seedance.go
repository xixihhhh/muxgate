package provider

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/xixihhhh/muxgate/internal/config"
	"github.com/xixihhhh/muxgate/internal/media"
)

// SeedanceAdapter integrates Volcengine Ark / BytePlus Seedance async video generation tasks.
type SeedanceAdapter struct {
	apiKey  string
	baseURL string
	client  *http.Client
}

func NewSeedance(entry config.ProviderEntry, client *http.Client) *SeedanceAdapter {
	base := strings.TrimRight(entry.BaseURL, "/")
	if base == "" {
		base = "https://ark.cn-beijing.volces.com"
	}
	return &SeedanceAdapter{apiKey: entry.APIKey, baseURL: base, client: client}
}

func (a *SeedanceAdapter) Name() string     { return "seedance" }
func (a *SeedanceAdapter) Configured() bool { return strings.TrimSpace(a.apiKey) != "" }
func (a *SeedanceAdapter) Health() HealthInfo {
	return HealthInfo{Name: a.Name(), Configured: a.Configured(), BaseURL: a.baseURL, AuthMode: "ARK_API_KEY (Bearer)"}
}

func (a *SeedanceAdapter) Submit(ctx context.Context, req *ProviderRequest) (*SubmitResult, error) {
	if !a.Configured() {
		return nil, fmt.Errorf("seedance not configured: set ARK_API_KEY")
	}
	if len(req.Request.ReferenceAssetIDs) > 0 {
		return nil, fmt.Errorf("resolve reference_asset_ids in the gateway before submitting to seedance")
	}
	content := []map[string]any{{"type": "text", "text": req.Request.Prompt}}
	if req.Request.InputImageURL != "" {
		content = append(content, map[string]any{
			"type":      "image_url",
			"image_url": map[string]string{"url": req.Request.InputImageURL},
		})
	}
	for _, ref := range req.Request.ReferenceURLs {
		content = append(content, map[string]any{
			"type":      "image_url",
			"image_url": map[string]string{"url": ref},
		})
	}
	payload := map[string]any{
		"model":   req.Model.UpstreamModel,
		"content": content,
	}
	if req.Request.DurationSec > 0 {
		payload["duration"] = int(req.Request.DurationSec)
	}
	if req.Request.Resolution != "" {
		payload["resolution"] = req.Request.Resolution
	}
	if req.Request.AspectRatio != "" {
		payload["ratio"] = req.Request.AspectRatio
	}
	if req.Request.Audio {
		payload["generate_audio"] = true
	}
	if req.Request.Seed != nil {
		payload["seed"] = *req.Request.Seed
	}

	var resp struct {
		ID string `json:"id"`
	}
	headers := map[string]string{"Authorization": "Bearer " + a.apiKey}
	if err := doJSON(ctx, a.client, a.Name(), http.MethodPost, a.baseURL+"/api/v3/contents/generations/tasks", headers, payload, &resp); err != nil {
		return nil, err
	}
	if resp.ID == "" {
		return nil, fmt.Errorf("seedance returned empty task id")
	}
	return &SubmitResult{TaskID: resp.ID}, nil
}

func (a *SeedanceAdapter) Poll(ctx context.Context, submit *SubmitResult, _ *ProviderRequest) (*PollResult, error) {
	var resp struct {
		ID      string `json:"id"`
		Status  string `json:"status"`
		Content struct {
			VideoURL string `json:"video_url"`
		} `json:"content"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	headers := map[string]string{"Authorization": "Bearer " + a.apiKey}
	url := fmt.Sprintf("%s/api/v3/contents/generations/tasks/%s", a.baseURL, submit.TaskID)
	if err := doJSON(ctx, a.client, a.Name(), http.MethodGet, url, headers, nil, &resp); err != nil {
		return nil, err
	}
	switch strings.ToLower(resp.Status) {
	case "succeeded", "completed":
		if resp.Content.VideoURL == "" {
			return &PollResult{State: media.StatusFailed, Error: "seedance succeeded without video_url"}, nil
		}
		return &PollResult{State: media.StatusSucceeded, MediaURLs: []string{resp.Content.VideoURL}, ContentType: "video/mp4", Extension: ".mp4"}, nil
	case "failed":
		msg := "seedance generation failed"
		if resp.Error != nil && resp.Error.Message != "" {
			msg = resp.Error.Message
		}
		return &PollResult{State: media.StatusFailed, Error: msg}, nil
	case "cancelled", "canceled":
		return &PollResult{State: media.StatusCancelled}, nil
	default:
		return &PollResult{State: media.StatusRunning}, nil
	}
}

func (a *SeedanceAdapter) Cancel(ctx context.Context, submit *SubmitResult) error {
	if !a.Configured() || submit.TaskID == "" {
		return nil
	}
	headers := map[string]string{"Authorization": "Bearer " + a.apiKey}
	url := fmt.Sprintf("%s/api/v3/contents/generations/tasks/%s", a.baseURL, submit.TaskID)
	return doJSON(ctx, a.client, a.Name(), http.MethodDelete, url, headers, nil, nil)
}
