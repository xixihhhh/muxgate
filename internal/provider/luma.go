package provider

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/xixihhhh/muxgate/internal/config"
)

// LumaAdapter targets the Dream Machine v1 generation contract.
type LumaAdapter struct {
	apiKey, baseURL string
	client          *http.Client
}

func NewLuma(cfg config.ProviderEntry, client *http.Client) *LumaAdapter {
	base := strings.TrimRight(cfg.BaseURL, "/")
	if base == "" {
		base = "https://api.lumalabs.ai"
	}
	return &LumaAdapter{cfg.APIKey, base, client}
}
func (a *LumaAdapter) Name() string     { return "luma" }
func (a *LumaAdapter) Configured() bool { return strings.TrimSpace(a.apiKey) != "" }
func (a *LumaAdapter) Health() HealthInfo {
	return HealthInfo{Name: a.Name(), Configured: a.Configured(), BaseURL: a.baseURL, AuthMode: "LUMA_API_KEY (Bearer)"}
}
func (a *LumaAdapter) api(ctx context.Context, method, path string, body, resp any) error {
	if !a.Configured() {
		return fmt.Errorf("luma not configured: set LUMA_API_KEY")
	}
	base := strings.TrimSuffix(a.baseURL, "/dream-machine/v1")
	return doJSON(ctx, a.client, a.Name(), method, base+"/dream-machine/v1/generations"+path,
		map[string]string{"Authorization": "Bearer " + a.apiKey}, body, resp)
}

func (a *LumaAdapter) Submit(ctx context.Context, req *ProviderRequest) (*SubmitResult, error) {
	r := req.Request
	image, err := firstFrame(r, false)
	if err != nil {
		return nil, err
	}
	seconds := r.DurationSec
	if seconds == 0 {
		seconds = 5
	}
	if req.Model.UpstreamModel == "ray-3" {
		if seconds < 5 || seconds > 10 {
			return nil, invalidVideo("luma ray-3 accepts 5 to 10 seconds")
		}
	} else if seconds != 5 && seconds != 9 {
		return nil, invalidVideo("luma accepts 5 or 9 seconds")
	}
	res := strings.ToLower(r.Resolution)
	if res == "" {
		res = "720p"
	}
	switch res {
	case "540p", "720p", "1080p", "4k":
	default:
		return nil, invalidVideo("unsupported Luma resolution")
	}
	ratio := r.AspectRatio
	if ratio == "" {
		ratio = "16:9"
	}
	switch ratio {
	case "16:9", "9:16", "4:3", "3:4", "21:9", "9:21", "1:1":
	default:
		return nil, invalidVideo("unsupported Luma aspect ratio")
	}
	payload := map[string]any{"model": req.Model.UpstreamModel, "prompt": r.Prompt, "resolution": res, "duration": fmt.Sprintf("%.0fs", seconds), "aspect_ratio": ratio}
	if image != "" {
		payload["keyframes"] = map[string]any{"frame0": map[string]string{"type": "image", "url": image}}
	}
	var resBody struct{ ID string }
	if err := a.api(ctx, http.MethodPost, "/video", payload, &resBody); err != nil {
		return nil, err
	}
	return videoTask(a.Name(), resBody.ID)
}
func (a *LumaAdapter) Poll(ctx context.Context, sub *SubmitResult, _ *ProviderRequest) (*PollResult, error) {
	if _, err := videoTask(a.Name(), sub.TaskID); err != nil {
		return nil, err
	}
	var resp struct {
		State   string
		Failure string `json:"failure_reason"`
		Assets  struct{ Video string }
	}
	if err := a.api(ctx, http.MethodGet, "/"+sub.TaskID, nil, &resp); err != nil {
		return nil, err
	}
	return videoStatus(a.Name(), resp.State, resp.Failure, resp.Assets.Video)
}
func (a *LumaAdapter) Cancel(ctx context.Context, sub *SubmitResult) error {
	if _, err := videoTask(a.Name(), sub.TaskID); err != nil {
		return err
	}
	// Luma exposes deletion. It does not promise a refund or an immediate stop.
	return a.api(ctx, http.MethodDelete, "/"+sub.TaskID, nil, nil)
}
