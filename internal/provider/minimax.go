package provider

import (
	"context"
	"encoding/hex"
	"fmt"
	"net/http"
	"strings"

	"github.com/xixihhhh/muxgate/internal/config"
	"github.com/xixihhhh/muxgate/internal/media"
)

// MiniMaxAdapter integrates MiniMax Hailuo video generation and T2A v2 speech synthesis.
type MiniMaxAdapter struct {
	apiKey  string
	baseURL string
	client  *http.Client
}

func NewMiniMax(entry config.ProviderEntry, client *http.Client) *MiniMaxAdapter {
	base := strings.TrimRight(entry.BaseURL, "/")
	if base == "" {
		base = "https://api.minimaxi.chat"
	}
	return &MiniMaxAdapter{apiKey: entry.APIKey, baseURL: base, client: client}
}

func (a *MiniMaxAdapter) Name() string     { return "minimax" }
func (a *MiniMaxAdapter) Configured() bool { return strings.TrimSpace(a.apiKey) != "" }
func (a *MiniMaxAdapter) Health() HealthInfo {
	return HealthInfo{Name: a.Name(), Configured: a.Configured(), BaseURL: a.baseURL, AuthMode: "MINIMAX_API_KEY (Bearer)"}
}

func (a *MiniMaxAdapter) Submit(ctx context.Context, req *ProviderRequest) (*SubmitResult, error) {
	if !a.Configured() {
		return nil, fmt.Errorf("minimax not configured: set MINIMAX_API_KEY")
	}
	headers := map[string]string{"Authorization": "Bearer " + a.apiKey}

	if req.Model.Modality == media.ModalityAudio {
		voice := req.Request.Voice
		if voice == "" {
			voice = "male-qn-qingse"
		}
		speed := req.Request.Speed
		if speed <= 0 {
			speed = 1.0
		}
		payload := map[string]any{
			"model": req.Model.UpstreamModel,
			"text":  req.Request.Prompt,
			"voice_setting": map[string]any{
				"voice_id": voice,
				"speed":    speed,
			},
			"audio_setting": map[string]any{
				"format": "mp3",
			},
		}
		var resp struct {
			Data struct {
				Audio string `json:"audio"`
			} `json:"data"`
			BaseResp struct {
				StatusCode int    `json:"status_code"`
				StatusMsg  string `json:"status_msg"`
			} `json:"base_resp"`
		}
		if err := doJSON(ctx, a.client, a.Name(), http.MethodPost, a.baseURL+"/v1/t2a_v2", headers, payload, &resp); err != nil {
			return nil, err
		}
		if resp.BaseResp.StatusCode != 0 {
			return nil, fmt.Errorf("minimax speech error (%d): %s", resp.BaseResp.StatusCode, resp.BaseResp.StatusMsg)
		}
		audioBytes, err := hex.DecodeString(resp.Data.Audio)
		if err != nil || len(audioBytes) == 0 {
			return nil, fmt.Errorf("minimax speech returned invalid audio payload")
		}
		return &SubmitResult{
			Done:        true,
			MediaBytes:  audioBytes,
			ContentType: "audio/mpeg",
			Extension:   ".mp3",
		}, nil
	}

	payload := map[string]any{
		"model":  req.Model.UpstreamModel,
		"prompt": req.Request.Prompt,
	}
	if req.Request.DurationSec > 0 {
		payload["duration"] = int(req.Request.DurationSec)
	}
	if req.Request.Resolution != "" {
		payload["resolution"] = req.Request.Resolution
	}
	if req.Request.InputImageURL != "" {
		payload["first_frame_image"] = req.Request.InputImageURL
	}
	var resp struct {
		TaskID   string `json:"task_id"`
		BaseResp struct {
			StatusCode int    `json:"status_code"`
			StatusMsg  string `json:"status_msg"`
		} `json:"base_resp"`
	}
	if err := doJSON(ctx, a.client, a.Name(), http.MethodPost, a.baseURL+"/v1/video_generation", headers, payload, &resp); err != nil {
		return nil, err
	}
	if resp.BaseResp.StatusCode != 0 || resp.TaskID == "" {
		return nil, fmt.Errorf("minimax video error (%d): %s", resp.BaseResp.StatusCode, resp.BaseResp.StatusMsg)
	}
	return &SubmitResult{TaskID: resp.TaskID}, nil
}

func (a *MiniMaxAdapter) Poll(ctx context.Context, submit *SubmitResult, _ *ProviderRequest) (*PollResult, error) {
	headers := map[string]string{"Authorization": "Bearer " + a.apiKey}
	var resp struct {
		Status string `json:"status"`
		FileID string `json:"file_id"`
	}
	url := fmt.Sprintf("%s/v1/query/video_generation?task_id=%s", a.baseURL, submit.TaskID)
	if err := doJSON(ctx, a.client, a.Name(), http.MethodGet, url, headers, nil, &resp); err != nil {
		return nil, err
	}
	switch strings.ToLower(resp.Status) {
	case "success", "succeeded":
		if resp.FileID == "" {
			return &PollResult{State: media.StatusFailed, Error: "minimax succeeded without file_id"}, nil
		}
		var fileResp struct {
			File struct {
				DownloadURL string `json:"download_url"`
			} `json:"file"`
		}
		furl := fmt.Sprintf("%s/v1/files/retrieve?file_id=%s", a.baseURL, resp.FileID)
		if err := doJSON(ctx, a.client, a.Name(), http.MethodGet, furl, headers, nil, &fileResp); err != nil {
			return nil, err
		}
		return &PollResult{State: media.StatusSucceeded, MediaURLs: []string{fileResp.File.DownloadURL}, ContentType: "video/mp4", Extension: ".mp4"}, nil
	case "fail", "failed":
		return &PollResult{State: media.StatusFailed, Error: "minimax video generation failed"}, nil
	default:
		return &PollResult{State: media.StatusRunning}, nil
	}
}

func (a *MiniMaxAdapter) Cancel(_ context.Context, _ *SubmitResult) error { return nil }
