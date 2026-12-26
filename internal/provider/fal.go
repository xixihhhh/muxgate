package provider

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/xixihhhh/muxgate/internal/config"
	"github.com/xixihhhh/muxgate/internal/media"
)

// FalAdapter integrates Fal.ai Queue API (queue.fal.run) for video and image models.
type FalAdapter struct {
	apiKey  string
	baseURL string
	client  *http.Client
}

func NewFal(entry config.ProviderEntry, client *http.Client) *FalAdapter {
	base := strings.TrimRight(entry.BaseURL, "/")
	if base == "" {
		base = "https://queue.fal.run"
	}
	return &FalAdapter{apiKey: entry.APIKey, baseURL: base, client: client}
}

func (a *FalAdapter) Name() string     { return "fal" }
func (a *FalAdapter) Configured() bool { return strings.TrimSpace(a.apiKey) != "" }
func (a *FalAdapter) Health() HealthInfo {
	return HealthInfo{Name: a.Name(), Configured: a.Configured(), BaseURL: a.baseURL, AuthMode: "FAL_KEY (Key)"}
}

func (a *FalAdapter) Submit(ctx context.Context, req *ProviderRequest) (*SubmitResult, error) {
	if !a.Configured() {
		return nil, fmt.Errorf("fal not configured: set FAL_KEY")
	}
	payload := map[string]any{"prompt": req.Request.Prompt}
	if req.Request.DurationSec > 0 {
		payload["duration"] = fmt.Sprintf("%d", int(req.Request.DurationSec))
	}
	if req.Request.AspectRatio != "" {
		payload["aspect_ratio"] = req.Request.AspectRatio
	}
	if req.Request.InputImageURL != "" {
		payload["image_url"] = req.Request.InputImageURL
	}
	if req.Model.Modality == media.ModalityImage {
		if req.Request.Count > 1 {
			payload["num_images"] = req.Request.Count
		}
		if req.Request.ExtraParams != nil {
			w, hasW := req.Request.ExtraParams["width"]
			h, hasH := req.Request.ExtraParams["height"]
			if hasW && hasH {
				payload["image_size"] = map[string]any{"width": w, "height": h}
			}
		}
	}
	headers := map[string]string{"Authorization": "Key " + a.apiKey}
	url := fmt.Sprintf("%s/%s", a.baseURL, strings.TrimLeft(req.Model.UpstreamModel, "/"))
	var resp struct {
		RequestID   string `json:"request_id"`
		StatusURL   string `json:"status_url"`
		ResponseURL string `json:"response_url"`
	}
	if err := doJSON(ctx, a.client, a.Name(), http.MethodPost, url, headers, payload, &resp); err != nil {
		return nil, err
	}
	if resp.RequestID == "" {
		return nil, fmt.Errorf("fal returned empty request_id")
	}
	statusURL := resp.StatusURL
	if statusURL == "" {
		statusURL = fmt.Sprintf("%s/%s/requests/%s/status", a.baseURL, strings.TrimLeft(req.Model.UpstreamModel, "/"), resp.RequestID)
	}
	resultURL := resp.ResponseURL
	if resultURL == "" {
		resultURL = fmt.Sprintf("%s/%s/requests/%s", a.baseURL, strings.TrimLeft(req.Model.UpstreamModel, "/"), resp.RequestID)
	}
	return &SubmitResult{TaskID: resp.RequestID, PollURL: statusURL, ResultURL: resultURL}, nil
}

func (a *FalAdapter) Poll(ctx context.Context, submit *SubmitResult, req *ProviderRequest) (*PollResult, error) {
	headers := map[string]string{"Authorization": "Key " + a.apiKey}
	var statusResp struct {
		Status string `json:"status"`
		Error  string `json:"error"`
	}
	if err := doJSON(ctx, a.client, a.Name(), http.MethodGet, submit.PollURL, headers, nil, &statusResp); err != nil {
		return nil, err
	}
	switch strings.ToUpper(statusResp.Status) {
	case "COMPLETED":
		var out struct {
			Video *struct {
				URL string `json:"url"`
			} `json:"video"`
			Images []struct {
				URL string `json:"url"`
			} `json:"images"`
		}
		if err := doJSON(ctx, a.client, a.Name(), http.MethodGet, submit.ResultURL, headers, nil, &out); err != nil {
			return nil, err
		}
		var urls []string
		if out.Video != nil && out.Video.URL != "" {
			urls = append(urls, out.Video.URL)
		}
		for _, img := range out.Images {
			if img.URL != "" {
				urls = append(urls, img.URL)
			}
		}
		if len(urls) == 0 {
			return &PollResult{State: media.StatusFailed, Error: "fal completed without media URL"}, nil
		}
		ct, ext := "video/mp4", ".mp4"
		if req.Model.Modality == media.ModalityImage {
			ct, ext = "image/png", ".png"
		}
		return &PollResult{State: media.StatusSucceeded, MediaURLs: urls, ContentType: ct, Extension: ext}, nil
	case "FAILED":
		return &PollResult{State: media.StatusFailed, Error: statusResp.Error}, nil
	default:
		return &PollResult{State: media.StatusRunning}, nil
	}
}

func (a *FalAdapter) Cancel(_ context.Context, _ *SubmitResult) error { return nil }
