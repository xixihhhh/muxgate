package provider

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/xixihhhh/muxgate/internal/config"
	"github.com/xixihhhh/muxgate/internal/media"
)

// KlingAdapter integrates Kling AI video generation with HS256 JWT authentication.
type KlingAdapter struct {
	accessKey string
	secretKey string
	baseURL   string
	client    *http.Client
}

func NewKling(entry config.ProviderEntry, client *http.Client) *KlingAdapter {
	base := strings.TrimRight(entry.BaseURL, "/")
	if base == "" {
		base = "https://api.klingai.com"
	}
	return &KlingAdapter{accessKey: entry.APIKey, secretKey: entry.SecretKey, baseURL: base, client: client}
}

func (a *KlingAdapter) Name() string { return "kling" }
func (a *KlingAdapter) Configured() bool {
	return strings.TrimSpace(a.accessKey) != "" && strings.TrimSpace(a.secretKey) != ""
}
func (a *KlingAdapter) Health() HealthInfo {
	return HealthInfo{Name: a.Name(), Configured: a.Configured(), BaseURL: a.baseURL, AuthMode: "KLING_ACCESS_KEY + KLING_SECRET_KEY (HS256 JWT)"}
}

func (a *KlingAdapter) authHeader() (map[string]string, error) {
	token, err := signHS256JWT(a.accessKey, a.secretKey, time.Now())
	if err != nil {
		return nil, err
	}
	return map[string]string{"Authorization": "Bearer " + token}, nil
}

func (a *KlingAdapter) Submit(ctx context.Context, req *ProviderRequest) (*SubmitResult, error) {
	if !a.Configured() {
		return nil, fmt.Errorf("kling not configured: set KLING_ACCESS_KEY and KLING_SECRET_KEY")
	}
	headers, err := a.authHeader()
	if err != nil {
		return nil, err
	}
	endpoint := "/v1/videos/text2video"
	payload := map[string]any{
		"model_name": req.Model.UpstreamModel,
		"prompt":     req.Request.Prompt,
		"mode":       "pro",
	}
	if req.Request.InputImageURL != "" {
		endpoint = "/v1/videos/image2video"
		payload["image"] = req.Request.InputImageURL
	}
	if req.Request.NegativePrompt != "" {
		payload["negative_prompt"] = req.Request.NegativePrompt
	}
	if req.Request.DurationSec > 0 {
		payload["duration"] = fmt.Sprintf("%d", int(req.Request.DurationSec))
	}
	if req.Request.AspectRatio != "" {
		payload["aspect_ratio"] = req.Request.AspectRatio
	}
	if req.Request.Audio {
		payload["sound"] = "on"
	}

	var resp struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    struct {
			TaskID string `json:"task_id"`
		} `json:"data"`
	}
	if err := doJSON(ctx, a.client, a.Name(), http.MethodPost, a.baseURL+endpoint, headers, payload, &resp); err != nil {
		return nil, err
	}
	if resp.Code != 0 || resp.Data.TaskID == "" {
		return nil, fmt.Errorf("kling submit error (code %d): %s", resp.Code, resp.Message)
	}
	return &SubmitResult{
		TaskID:  resp.Data.TaskID,
		PollURL: fmt.Sprintf("%s%s/%s", a.baseURL, endpoint, resp.Data.TaskID),
	}, nil
}

func (a *KlingAdapter) Poll(ctx context.Context, submit *SubmitResult, _ *ProviderRequest) (*PollResult, error) {
	headers, err := a.authHeader()
	if err != nil {
		return nil, err
	}
	pollURL := submit.PollURL
	if pollURL == "" {
		pollURL = fmt.Sprintf("%s/v1/videos/text2video/%s", a.baseURL, submit.TaskID)
	}
	var resp struct {
		Code int `json:"code"`
		Data struct {
			TaskStatus    string `json:"task_status"`
			TaskStatusMsg string `json:"task_status_msg"`
			TaskResult    struct {
				Videos []struct {
					URL string `json:"url"`
				} `json:"videos"`
			} `json:"task_result"`
		} `json:"data"`
	}
	if err := doJSON(ctx, a.client, a.Name(), http.MethodGet, pollURL, headers, nil, &resp); err != nil {
		return nil, err
	}
	switch strings.ToLower(resp.Data.TaskStatus) {
	case "succeed", "succeeded":
		urls := make([]string, 0, len(resp.Data.TaskResult.Videos))
		for _, v := range resp.Data.TaskResult.Videos {
			if v.URL != "" {
				urls = append(urls, v.URL)
			}
		}
		if len(urls) == 0 {
			return &PollResult{State: media.StatusFailed, Error: "kling succeeded without video URL"}, nil
		}
		return &PollResult{State: media.StatusSucceeded, MediaURLs: urls, ContentType: "video/mp4", Extension: ".mp4"}, nil
	case "failed":
		msg := resp.Data.TaskStatusMsg
		if msg == "" {
			msg = "kling task failed"
		}
		return &PollResult{State: media.StatusFailed, Error: msg}, nil
	default:
		return &PollResult{State: media.StatusRunning}, nil
	}
}

func (a *KlingAdapter) Cancel(_ context.Context, _ *SubmitResult) error { return nil }
