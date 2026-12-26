package provider

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/xixihhhh/muxgate/internal/config"
	"github.com/xixihhhh/muxgate/internal/media"
)

// WanAdapter integrates Alibaba Cloud DashScope Wan async video and image tasks.
type WanAdapter struct {
	apiKey  string
	baseURL string
	client  *http.Client
}

func NewWan(entry config.ProviderEntry, client *http.Client) *WanAdapter {
	base := strings.TrimRight(entry.BaseURL, "/")
	if base == "" {
		base = "https://dashscope.aliyuncs.com"
	}
	return &WanAdapter{apiKey: entry.APIKey, baseURL: base, client: client}
}

func (a *WanAdapter) Name() string     { return "wan" }
func (a *WanAdapter) Configured() bool { return strings.TrimSpace(a.apiKey) != "" }
func (a *WanAdapter) Health() HealthInfo {
	return HealthInfo{Name: a.Name(), Configured: a.Configured(), BaseURL: a.baseURL, AuthMode: "DASHSCOPE_API_KEY (Bearer)"}
}

func (a *WanAdapter) Submit(ctx context.Context, req *ProviderRequest) (*SubmitResult, error) {
	if !a.Configured() {
		return nil, fmt.Errorf("wan not configured: set DASHSCOPE_API_KEY")
	}
	endpoint := "/api/v1/services/aigc/video-generation/video-synthesis"
	if req.Model.Modality == media.ModalityImage {
		endpoint = "/api/v1/services/aigc/text2image/image-synthesis"
	}
	input := map[string]any{"prompt": req.Request.Prompt}
	if req.Request.NegativePrompt != "" {
		input["negative_prompt"] = req.Request.NegativePrompt
	}
	if req.Request.InputImageURL != "" {
		input["img_url"] = req.Request.InputImageURL
	}
	params := map[string]any{}
	if req.Request.DurationSec > 0 && req.Model.Modality == media.ModalityVideo {
		params["duration"] = int(req.Request.DurationSec)
	}
	if req.Request.Resolution != "" {
		params["size"] = req.Request.Resolution
	}
	if req.Model.Modality == media.ModalityImage && req.Request.Count > 1 {
		params["n"] = req.Request.Count
	}
	if req.Request.Audio {
		params["audio"] = true
	}
	if req.Request.Seed != nil {
		params["seed"] = *req.Request.Seed
	}
	payload := map[string]any{
		"model":      req.Model.UpstreamModel,
		"input":      input,
		"parameters": params,
	}
	headers := map[string]string{
		"Authorization":     "Bearer " + a.apiKey,
		"X-DashScope-Async": "enable",
	}
	var resp struct {
		Output struct {
			TaskID string `json:"task_id"`
		} `json:"output"`
		Message string `json:"message"`
	}
	if err := doJSON(ctx, a.client, a.Name(), http.MethodPost, a.baseURL+endpoint, headers, payload, &resp); err != nil {
		return nil, err
	}
	if resp.Output.TaskID == "" {
		return nil, fmt.Errorf("wan returned empty task_id: %s", resp.Message)
	}
	return &SubmitResult{TaskID: resp.Output.TaskID}, nil
}

func (a *WanAdapter) Poll(ctx context.Context, submit *SubmitResult, req *ProviderRequest) (*PollResult, error) {
	headers := map[string]string{"Authorization": "Bearer " + a.apiKey}
	var resp struct {
		Output struct {
			TaskStatus string `json:"task_status"`
			VideoURL   string `json:"video_url"`
			Results    []struct {
				URL string `json:"url"`
			} `json:"results"`
			Message string `json:"message"`
		} `json:"output"`
	}
	url := fmt.Sprintf("%s/api/v1/tasks/%s", a.baseURL, submit.TaskID)
	if err := doJSON(ctx, a.client, a.Name(), http.MethodGet, url, headers, nil, &resp); err != nil {
		return nil, err
	}
	switch strings.ToUpper(resp.Output.TaskStatus) {
	case "SUCCEEDED":
		var urls []string
		if resp.Output.VideoURL != "" {
			urls = append(urls, resp.Output.VideoURL)
		}
		for _, r := range resp.Output.Results {
			if r.URL != "" {
				urls = append(urls, r.URL)
			}
		}
		if len(urls) == 0 {
			return &PollResult{State: media.StatusFailed, Error: "wan succeeded without output URL"}, nil
		}
		ct, ext := "video/mp4", ".mp4"
		if req.Model.Modality == media.ModalityImage {
			ct, ext = "image/png", ".png"
		}
		return &PollResult{State: media.StatusSucceeded, MediaURLs: urls, ContentType: ct, Extension: ext}, nil
	case "FAILED":
		msg := resp.Output.Message
		if msg == "" {
			msg = "wan task failed"
		}
		return &PollResult{State: media.StatusFailed, Error: msg}, nil
	case "CANCELED", "CANCELLED":
		return &PollResult{State: media.StatusCancelled}, nil
	default:
		return &PollResult{State: media.StatusRunning}, nil
	}
}

func (a *WanAdapter) Cancel(_ context.Context, _ *SubmitResult) error { return nil }
