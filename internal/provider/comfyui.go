package provider

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/xixihhhh/muxgate/internal/config"
	"github.com/xixihhhh/muxgate/internal/media"
)

// ComfyUIAdapter integrates local ComfyUI (/prompt + /history/{id} + /view) with workflow prompt injection.
type ComfyUIAdapter struct {
	baseURL string
	apiKey  string
	client  *http.Client
}

func NewComfyUI(entry config.ProviderEntry, client *http.Client) *ComfyUIAdapter {
	base := strings.TrimRight(entry.BaseURL, "/")
	if base == "" {
		base = "http://127.0.0.1:8188"
	}
	return &ComfyUIAdapter{baseURL: base, apiKey: entry.APIKey, client: client}
}

func (a *ComfyUIAdapter) Name() string     { return "comfyui" }
func (a *ComfyUIAdapter) Configured() bool { return strings.TrimSpace(a.baseURL) != "" }
func (a *ComfyUIAdapter) Health() HealthInfo {
	return HealthInfo{Name: a.Name(), Configured: a.Configured(), Local: true, BaseURL: a.baseURL, AuthMode: "Local HTTP (no key required)"}
}

func (a *ComfyUIAdapter) Submit(ctx context.Context, req *ProviderRequest) (*SubmitResult, error) {
	// Allow user-supplied ComfyUI workflow graph in extra_params["workflow"], or construct minimal prompt graph.
	var workflow map[string]any
	if wf, ok := req.Request.ExtraParams["workflow"].(map[string]any); ok && len(wf) > 0 {
		workflow = wf
	} else {
		workflow = defaultComfyWorkflow(req.Model.UpstreamModel, req.Request.Prompt, req.Request.NegativePrompt, req.Request.Seed)
	}
	payload := map[string]any{
		"prompt":    workflow,
		"client_id": "muxgate-" + req.JobID,
	}
	headers := map[string]string{}
	if a.apiKey != "" {
		headers["Authorization"] = "Bearer " + a.apiKey
	}
	var resp struct {
		PromptID string `json:"prompt_id"`
	}
	if err := doJSON(ctx, a.client, a.Name(), http.MethodPost, a.baseURL+"/prompt", headers, payload, &resp); err != nil {
		return nil, err
	}
	if resp.PromptID == "" {
		return nil, fmt.Errorf("comfyui returned empty prompt_id")
	}
	return &SubmitResult{TaskID: resp.PromptID}, nil
}

func (a *ComfyUIAdapter) Poll(ctx context.Context, submit *SubmitResult, req *ProviderRequest) (*PollResult, error) {
	headers := map[string]string{}
	if a.apiKey != "" {
		headers["Authorization"] = "Bearer " + a.apiKey
	}
	var history map[string]struct {
		Status struct {
			StatusStr string `json:"status_str"`
			Completed bool   `json:"completed"`
		} `json:"status"`
		Outputs map[string]struct {
			Images []comfyFile `json:"images"`
			Videos []comfyFile `json:"videos"`
			Gifs   []comfyFile `json:"gifs"`
		} `json:"outputs"`
	}
	target := fmt.Sprintf("%s/history/%s", a.baseURL, url.PathEscape(submit.TaskID))
	if err := doJSON(ctx, a.client, a.Name(), http.MethodGet, target, headers, nil, &history); err != nil {
		return nil, err
	}
	entry, ok := history[submit.TaskID]
	if !ok {
		return &PollResult{State: media.StatusRunning}, nil
	}
	if strings.EqualFold(entry.Status.StatusStr, "error") {
		return &PollResult{State: media.StatusFailed, Error: "comfyui execution error"}, nil
	}
	var urls []string
	for _, out := range entry.Outputs {
		for _, f := range append(append(out.Videos, out.Gifs...), out.Images...) {
			if f.Filename == "" {
				continue
			}
			q := url.Values{}
			q.Set("filename", f.Filename)
			if f.Subfolder != "" {
				q.Set("subfolder", f.Subfolder)
			}
			if f.Type != "" {
				q.Set("type", f.Type)
			} else {
				q.Set("type", "output")
			}
			urls = append(urls, a.baseURL+"/view?"+q.Encode())
		}
	}
	if len(urls) == 0 {
		if entry.Status.Completed {
			return &PollResult{State: media.StatusFailed, Error: "comfyui completed without output files"}, nil
		}
		return &PollResult{State: media.StatusRunning}, nil
	}
	ct, ext := "video/mp4", ".mp4"
	if req.Model.Modality == media.ModalityImage {
		ct, ext = "image/png", ".png"
	}
	return &PollResult{State: media.StatusSucceeded, MediaURLs: urls, ContentType: ct, Extension: ext}, nil
}

func (a *ComfyUIAdapter) Cancel(ctx context.Context, _ *SubmitResult) error {
	return doJSON(ctx, a.client, a.Name(), http.MethodPost, a.baseURL+"/interrupt", nil, map[string]any{}, nil)
}

type comfyFile struct {
	Filename  string `json:"filename"`
	Subfolder string `json:"subfolder"`
	Type      string `json:"type"`
}

func defaultComfyWorkflow(model, prompt, neg string, seed *int64) map[string]any {
	s := int64(42)
	if seed != nil {
		s = *seed
	}
	return map[string]any{
		"1": map[string]any{
			"class_type": "MuxGateWorkflowInjector",
			"inputs": map[string]any{
				"model":           model,
				"positive_prompt": prompt,
				"negative_prompt": neg,
				"seed":            s,
			},
		},
	}
}
