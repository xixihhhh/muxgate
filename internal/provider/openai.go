package provider

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/textproto"
	"net/url"
	"strconv"
	"strings"

	"github.com/xixihhhh/muxgate/internal/config"
	"github.com/xixihhhh/muxgate/internal/media"
)

// OpenAIAdapter integrates Images, Audio Speech and the legacy Videos protocol,
// as well as OpenAI-compatible local TTS servers like Kokoro-FastAPI or CosyVoice.
type OpenAIAdapter struct {
	apiKey  string
	baseURL string
	client  *http.Client
}

func NewOpenAI(entry config.ProviderEntry, client *http.Client) *OpenAIAdapter {
	base := strings.TrimRight(entry.BaseURL, "/")
	if base == "" {
		base = "https://api.openai.com"
	}
	return &OpenAIAdapter{apiKey: entry.APIKey, baseURL: base, client: client}
}

func (a *OpenAIAdapter) Name() string { return "openai" }
func (a *OpenAIAdapter) local() bool {
	u, err := url.Parse(a.baseURL)
	return err == nil && (strings.EqualFold(u.Hostname(), "localhost") || net.ParseIP(u.Hostname()).IsLoopback())
}

func IsRetiredVideoEndpoint(base string) bool {
	u, err := url.Parse(base)
	return base == "" || err != nil || strings.EqualFold(strings.TrimSuffix(u.Hostname(), "."), "api.openai.com")
}
func (a *OpenAIAdapter) Configured() bool {
	if strings.TrimSpace(a.apiKey) != "" {
		return true
	}
	// Allow keyless local OpenAI-compatible servers (e.g. Kokoro / CosyVoice on localhost).
	return a.local()
}
func (a *OpenAIAdapter) Health() HealthInfo {
	return HealthInfo{
		Name:       a.Name(),
		Configured: a.Configured(),
		Local:      a.local(),
		BaseURL:    a.baseURL,
		AuthMode:   "OPENAI_API_KEY (Bearer) or local endpoint",
	}
}

func (a *OpenAIAdapter) Submit(ctx context.Context, req *ProviderRequest) (*SubmitResult, error) {
	if req.Model.Modality == media.ModalityVideo {
		return a.submitVideo(ctx, req)
	}
	if !a.Configured() {
		return nil, fmt.Errorf("openai not configured: set OPENAI_API_KEY (or point OPENAI_BASE_URL to local TTS)")
	}
	if req.Model.Modality == media.ModalityAudio {
		return a.submitSpeech(ctx, req)
	}
	return a.submitImage(ctx, req)
}

func (a *OpenAIAdapter) submitImage(ctx context.Context, req *ProviderRequest) (*SubmitResult, error) {
	payload := map[string]any{
		"model":  req.Model.UpstreamModel,
		"prompt": req.Request.Prompt,
		"n":      max(req.Request.Count, 1),
	}
	if req.Request.Resolution != "" {
		payload["size"] = req.Request.Resolution
	}
	if req.Request.ExtraParams != nil {
		if q, ok := req.Request.ExtraParams["quality"].(string); ok && strings.TrimSpace(q) != "" {
			payload["quality"] = strings.TrimSpace(q)
		}
		if st, ok := req.Request.ExtraParams["style"].(string); ok && strings.TrimSpace(st) != "" {
			payload["style"] = strings.TrimSpace(st)
		}
	}
	headers := map[string]string{}
	if a.apiKey != "" {
		headers["Authorization"] = "Bearer " + a.apiKey
	}
	var resp struct {
		Data []struct {
			URL     string `json:"url"`
			B64JSON string `json:"b64_json"`
		} `json:"data"`
	}
	if err := doJSON(ctx, a.client, a.Name(), http.MethodPost, a.baseURL+"/v1/images/generations", headers, payload, &resp); err != nil {
		return nil, err
	}
	if len(resp.Data) == 0 {
		return nil, fmt.Errorf("openai images returned empty data")
	}
	var blobs []MediaBlob
	var urls []string
	for _, d := range resp.Data {
		if d.B64JSON != "" {
			raw, err := base64.StdEncoding.DecodeString(d.B64JSON)
			if err != nil {
				return nil, fmt.Errorf("decode openai b64_json: %w", err)
			}
			blobs = append(blobs, MediaBlob{Bytes: raw, ContentType: "image/png", Extension: ".png"})
			continue
		}
		if d.URL != "" {
			urls = append(urls, d.URL)
		}
	}
	var firstBytes []byte
	if len(blobs) > 0 {
		firstBytes = blobs[0].Bytes
	}
	return &SubmitResult{
		Done:        true,
		MediaBytes:  firstBytes,
		MediaBlobs:  blobs,
		MediaURLs:   urls,
		ContentType: "image/png",
		Extension:   ".png",
	}, nil
}

func (a *OpenAIAdapter) submitSpeech(ctx context.Context, req *ProviderRequest) (*SubmitResult, error) {
	voice := req.Request.Voice
	if voice == "" {
		voice = "alloy"
	}
	format := strings.ToLower(req.Request.Format)
	if format == "" {
		format = "mp3"
	}
	payload := map[string]any{
		"model":           req.Model.UpstreamModel,
		"input":           req.Request.Prompt,
		"voice":           voice,
		"response_format": format,
	}
	if req.Request.Speed > 0 {
		payload["speed"] = req.Request.Speed
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, a.baseURL+"/v1/audio/speech", bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if a.apiKey != "" {
		httpReq.Header.Set("Authorization", "Bearer "+a.apiKey)
	}
	resp, err := a.client.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("openai speech request: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 32*1024*1024))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, &HTTPError{Provider: a.Name(), StatusCode: resp.StatusCode, Body: string(body)}
	}
	ct := resp.Header.Get("Content-Type")
	if ct == "" {
		if format == "wav" {
			ct = "audio/wav"
		} else {
			ct = "audio/mpeg"
		}
	}
	return &SubmitResult{Done: true, MediaBytes: body, ContentType: ct, Extension: "." + format}, nil
}

func (a *OpenAIAdapter) videoBase() string {
	return strings.TrimSuffix(a.baseURL, "/v1") + "/v1/videos"
}

func (a *OpenAIAdapter) videoHeaders() map[string]string {
	h := map[string]string{}
	if a.apiKey != "" {
		h["Authorization"] = "Bearer " + a.apiKey
	}
	return h
}

// Preserve the legacy Sora protocol for explicitly configured compatible services.
// OpenAI shut down /v1/videos on 2026-09-24. Do not silently reroute such jobs.
func (a *OpenAIAdapter) submitVideo(ctx context.Context, req *ProviderRequest) (*SubmitResult, error) {
	if IsRetiredVideoEndpoint(a.baseURL) {
		return nil, ErrRetiredVideo
	}
	if !a.Configured() {
		return nil, fmt.Errorf("set OPENAI_API_KEY for the configured video endpoint")
	}
	r := req.Request
	image, err := firstFrame(r, true)
	if err != nil {
		return nil, err
	}
	d := r.DurationSec
	if d == 0 {
		d = 4
	}
	if d != 4 && d != 8 && d != 12 {
		return nil, invalidVideo("Sora duration must be 4, 8 or 12 seconds")
	}
	var size string
	switch strings.ToLower(r.Resolution) {
	case "", "720p":
		switch r.AspectRatio {
		case "", "16:9":
			size = "1280x720"
		case "9:16":
			size = "720x1280"
		}
	case "1080p":
		if req.Model.UpstreamModel == "sora-2-pro" {
			switch r.AspectRatio {
			case "", "7:4", "16:9":
				size = "1792x1024"
			case "4:7", "9:16":
				size = "1024x1792"
			}
		}
	}
	if size == "" {
		return nil, invalidVideo("unsupported Sora resolution or aspect ratio")
	}
	var data bytes.Buffer
	w := multipart.NewWriter(&data)
	for _, kv := range [][2]string{{"model", req.Model.UpstreamModel}, {"prompt", r.Prompt}, {"seconds", strconv.Itoa(int(d))}, {"size", size}} {
		if err := w.WriteField(kv[0], kv[1]); err != nil {
			return nil, err
		}
	}
	if strings.HasPrefix(image, "data:") {
		meta, raw, _ := strings.Cut(image, ",")
		b, err := base64.StdEncoding.DecodeString(raw)
		ct := strings.TrimSuffix(strings.TrimPrefix(meta, "data:"), ";base64")
		if err != nil || len(b) == 0 || http.DetectContentType(b) != ct {
			return nil, invalidVideo("invalid Sora image")
		}
		h := textproto.MIMEHeader{}
		h.Set("Content-Type", ct)
		h.Set("Content-Disposition", `form-data; name="input_reference"; filename="frame.`+strings.TrimPrefix(ct, "image/")+`"`)
		part, err := w.CreatePart(h)
		if err != nil {
			return nil, err
		}
		if _, err = part.Write(b); err != nil {
			return nil, err
		}
	} else if image != "" {
		if err := w.WriteField("input_reference[image_url]", image); err != nil {
			return nil, err
		}
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, a.videoBase(), &data)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Content-Type", w.FormDataContentType())
	for k, v := range a.videoHeaders() {
		request.Header.Set(k, v)
	}
	var resp struct{ ID string }
	if err := doRequest(a.client, a.Name(), request, &resp); err != nil {
		return nil, err
	}
	return videoTask(a.Name(), resp.ID)
}

func (a *OpenAIAdapter) Poll(ctx context.Context, sub *SubmitResult, req *ProviderRequest) (*PollResult, error) {
	if req == nil || req.Model.Modality != media.ModalityVideo {
		return &PollResult{State: media.StatusSucceeded}, nil
	}
	if _, err := videoTask(a.Name(), sub.TaskID); err != nil {
		return nil, err
	}
	u := a.videoBase() + "/" + sub.TaskID
	var resp struct {
		Status string
		Error  struct{ Message string }
	}
	if err := doJSON(ctx, a.client, a.Name(), http.MethodGet, u, a.videoHeaders(), nil, &resp); err != nil {
		return nil, err
	}
	result, err := videoStatus(a.Name(), resp.Status, resp.Error.Message, u+"/content")
	if err == nil && result.State == media.StatusSucceeded {
		result.DownloadHeaders = a.videoHeaders()
	}
	return result, err
}

func (a *OpenAIAdapter) Cancel(ctx context.Context, sub *SubmitResult) error {
	if sub == nil || sub.Done || sub.TaskID == "" {
		return nil
	}
	if _, err := videoTask(a.Name(), sub.TaskID); err != nil {
		return err
	}
	// Only compatible servers may implement DELETE as active cancellation.
	return doJSON(ctx, a.client, a.Name(), http.MethodDelete, a.videoBase()+"/"+sub.TaskID, a.videoHeaders(), nil, nil)
}
