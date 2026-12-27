package provider

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/xixihhhh/muxgate/internal/config"
)

type RunwayAdapter struct {
	apiKey, baseURL string
	client          *http.Client
}

func NewRunway(cfg config.ProviderEntry, client *http.Client) *RunwayAdapter {
	base := strings.TrimRight(cfg.BaseURL, "/")
	if base == "" {
		base = "https://api.dev.runwayml.com"
	}
	return &RunwayAdapter{cfg.APIKey, base, client}
}
func (a *RunwayAdapter) Name() string     { return "runway" }
func (a *RunwayAdapter) Configured() bool { return strings.TrimSpace(a.apiKey) != "" }
func (a *RunwayAdapter) Health() HealthInfo {
	return HealthInfo{Name: a.Name(), Configured: a.Configured(), BaseURL: a.baseURL, AuthMode: "RUNWAY_API_SECRET (Bearer)"}
}
func (a *RunwayAdapter) api(ctx context.Context, method, path string, body, resp any) error {
	if !a.Configured() {
		return fmt.Errorf("runway not configured: set RUNWAY_API_SECRET")
	}
	return doJSON(ctx, a.client, a.Name(), method, strings.TrimSuffix(a.baseURL, "/v1")+"/v1/"+path,
		map[string]string{"Authorization": "Bearer " + a.apiKey, "X-Runway-Version": "2024-11-06"}, body, resp)
}
func (a *RunwayAdapter) Submit(ctx context.Context, req *ProviderRequest) (*SubmitResult, error) {
	r := req.Request
	image, err := firstFrame(r, true)
	if err != nil {
		return nil, err
	}
	model := req.Model.UpstreamModel
	if image == "" && model == "gen4_turbo" {
		return nil, invalidVideo("Gen-4 Turbo requires a first frame. Use runway-gen4.5 for text to video")
	}
	if utf8.RuneCountInString(r.Prompt) > 1000 {
		return nil, invalidVideo("Runway prompt exceeds 1000 characters")
	}
	d := r.DurationSec
	if d == 0 {
		d = 5
	}
	if d != math.Trunc(d) || d < 2 || d > 10 {
		return nil, invalidVideo("Runway duration must be 2 to 10 whole seconds")
	}
	if r.Resolution != "" && !strings.EqualFold(r.Resolution, "720p") {
		return nil, invalidVideo("use 720p for Runway Gen-4")
	}
	ratio := map[string]string{"": "1280:720", "16:9": "1280:720", "9:16": "720:1280", "1:1": "960:960", "4:3": "1104:832", "3:4": "832:1104", "21:9": "1584:672"}[r.AspectRatio]
	if ratio == "" || (image == "" && ratio != "1280:720" && ratio != "720:1280") {
		return nil, invalidVideo("unsupported Runway aspect ratio")
	}
	path := "text_to_video"
	payload := map[string]any{"model": model, "promptText": r.Prompt, "duration": int(d), "ratio": ratio}
	if r.Seed != nil {
		if *r.Seed < 0 || *r.Seed > math.MaxUint32 {
			return nil, invalidVideo("Runway seed must fit an unsigned 32-bit number")
		}
		payload["seed"] = *r.Seed
	}
	if image != "" {
		path = "image_to_video"
		payload["promptImage"] = image
	}
	var resp struct{ ID string }
	if err := a.api(ctx, http.MethodPost, path, payload, &resp); err != nil {
		return nil, err
	}
	return videoTask(a.Name(), resp.ID)
}
func (a *RunwayAdapter) Poll(ctx context.Context, sub *SubmitResult, _ *ProviderRequest) (*PollResult, error) {
	if _, err := videoTask(a.Name(), sub.TaskID); err != nil {
		return nil, err
	}
	var resp struct {
		Status, Failure, FailureCode string
		Output                       []string
	}
	if err := a.api(ctx, http.MethodGet, "tasks/"+sub.TaskID, nil, &resp); err != nil {
		return nil, err
	}
	var first string
	if len(resp.Output) > 0 {
		first = resp.Output[0]
	}
	if resp.Failure == "" {
		resp.Failure = resp.FailureCode
	}
	return videoStatus(a.Name(), resp.Status, resp.Failure, first)
}
func (a *RunwayAdapter) Cancel(ctx context.Context, sub *SubmitResult) error {
	if _, err := videoTask(a.Name(), sub.TaskID); err != nil {
		return err
	}
	return a.api(ctx, http.MethodDelete, "tasks/"+sub.TaskID, nil, nil)
}
