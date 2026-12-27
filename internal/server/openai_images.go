package server

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"

	"github.com/xixihhhh/muxgate/internal/budget"
	"github.com/xixihhhh/muxgate/internal/engine"
	"github.com/xixihhhh/muxgate/internal/media"
	"github.com/xixihhhh/muxgate/internal/store"
)

const (
	openAIMaxImagesPerRequest = 10
	openAIMinImageDimension   = 64
	openAIMaxImageDimension   = 8192
)

type openAIImageRequest struct {
	Model          string `json:"model"`
	Prompt         string `json:"prompt"`
	N              *int   `json:"n,omitempty"`
	Size           string `json:"size,omitempty"`
	ResponseFormat string `json:"response_format,omitempty"`
	Quality        string `json:"quality,omitempty"`
	Style          string `json:"style,omitempty"`
	User           string `json:"user,omitempty"`

	// Optional MuxGate gateway controls (backwards-compatible with v0.2.0)
	Seed           *int64   `json:"seed,omitempty"`
	MaxCostUSD     *float64 `json:"max_cost_usd,omitempty"`
	Cache          string   `json:"cache,omitempty"`
	FallbackModels []string `json:"fallback_models,omitempty"`
	ProjectID      string   `json:"project_id,omitempty"`
}

type openAIImageDatum struct {
	URL           string `json:"url,omitempty"`
	B64JSON       string `json:"b64_json,omitempty"`
	RevisedPrompt string `json:"revised_prompt,omitempty"`
	AssetID       string `json:"asset_id,omitempty"`
	SHA256        string `json:"sha256,omitempty"`
	S3URL         string `json:"s3_url,omitempty"`
}

// handleOpenAIImage implements the drop-in OpenAI-compatible POST /v1/images/generations proxy,
// routing through MuxGate's SHA-256 cache, auto-mirror Asset Vault, per-project USD budget guard,
// and Prometheus metrics.
func (s *Server) handleOpenAIImage(w http.ResponseWriter, r *http.Request) {
	var body openAIImageRequest
	if err := decodeJSON(r, &body); err != nil {
		s.openaiImageErrors.Add(1)
		writeOpenAIError(w, http.StatusBadRequest, "invalid_request_error", "invalid_json", nil, "invalid JSON request body: "+err.Error())
		return
	}

	prompt := strings.TrimSpace(body.Prompt)
	if prompt == "" {
		s.openaiImageErrors.Add(1)
		writeOpenAIError(w, http.StatusBadRequest, "invalid_request_error", "missing_prompt", "prompt", "prompt is required")
		return
	}

	n := 1
	if body.N != nil {
		n = *body.N
		if n < 1 || n > openAIMaxImagesPerRequest {
			s.openaiImageErrors.Add(1)
			writeOpenAIError(w, http.StatusBadRequest, "invalid_request_error", "invalid_n", "n",
				fmt.Sprintf("n must be between 1 and %d", openAIMaxImagesPerRequest))
			return
		}
	}

	respFormat := strings.ToLower(strings.TrimSpace(body.ResponseFormat))
	if respFormat == "" {
		respFormat = "url"
	}
	if respFormat != "url" && respFormat != "b64_json" {
		s.openaiImageErrors.Add(1)
		writeOpenAIError(w, http.StatusBadRequest, "invalid_request_error", "invalid_response_format", "response_format",
			fmt.Sprintf("unsupported response_format %q: must be \"url\" or \"b64_json\"", body.ResponseFormat))
		return
	}

	normSize, width, height, aspectRatio, err := parseImageSize(body.Size)
	if err != nil {
		s.openaiImageErrors.Add(1)
		writeOpenAIError(w, http.StatusBadRequest, "invalid_request_error", "invalid_size", "size", err.Error())
		return
	}

	quality := strings.ToLower(strings.TrimSpace(body.Quality))
	if quality != "" && !isValidImageQuality(quality) {
		s.openaiImageErrors.Add(1)
		writeOpenAIError(w, http.StatusBadRequest, "invalid_request_error", "invalid_quality", "quality",
			fmt.Sprintf("unsupported quality %q: expected auto, low, medium, high, standard, or hd", body.Quality))
		return
	}

	style := strings.ToLower(strings.TrimSpace(body.Style))
	if style != "" && style != "vivid" && style != "natural" {
		s.openaiImageErrors.Add(1)
		writeOpenAIError(w, http.StatusBadRequest, "invalid_request_error", "invalid_style", "style",
			fmt.Sprintf("unsupported style %q: expected vivid or natural", body.Style))
		return
	}

	cachePolicy := media.CachePolicy(strings.ToLower(strings.TrimSpace(body.Cache)))
	if cachePolicy != "" &&
		cachePolicy != media.CacheDefault &&
		cachePolicy != media.CacheBypass &&
		cachePolicy != media.CacheRefresh &&
		cachePolicy != media.CacheOnly {
		s.openaiImageErrors.Add(1)
		writeOpenAIError(w, http.StatusBadRequest, "invalid_request_error", "invalid_cache_policy", "cache",
			fmt.Sprintf("unsupported cache policy %q: expected default, bypass, refresh, or only", body.Cache))
		return
	}

	if body.MaxCostUSD != nil && *body.MaxCostUSD < 0 {
		s.openaiImageErrors.Add(1)
		writeOpenAIError(w, http.StatusBadRequest, "invalid_request_error", "invalid_max_cost_usd", "max_cost_usd", "max_cost_usd must be non-negative")
		return
	}

	modelName := strings.TrimSpace(body.Model)
	if modelName != "" {
		spec, ok := s.engine.Catalog().Resolve(modelName)
		if !ok {
			s.openaiImageErrors.Add(1)
			writeOpenAIError(w, http.StatusBadRequest, "invalid_request_error", "model_not_found", "model",
				fmt.Sprintf("unknown model %q", modelName))
			return
		}
		if spec.Modality != media.ModalityImage {
			s.openaiImageErrors.Add(1)
			writeOpenAIError(w, http.StatusBadRequest, "invalid_request_error", "invalid_model", "model",
				fmt.Sprintf("model %q has modality %q and does not support /v1/images/generations", spec.ID, spec.Modality))
			return
		}
	}

	var extra map[string]any
	setExtra := func(k string, v any) {
		if extra == nil {
			extra = make(map[string]any)
		}
		extra[k] = v
	}
	if width > 0 && height > 0 {
		setExtra("width", width)
		setExtra("height", height)
	}
	if quality != "" {
		setExtra("quality", quality)
	}
	if style != "" {
		setExtra("style", style)
	}

	projectID := s.requestOpenAIProjectID(r, body.ProjectID, body.User)

	// Enforce per-project API key even when project was selected via body.project_id or body.user.
	if _, authedProj := r.Context().Value(ctxProjectKey).(string); !authedProj {
		globalKey := strings.TrimSpace(s.engine.Config().Server.APIKey)
		token := extractBearerToken(r)
		if globalKey == "" || token != globalKey {
			if proj, ok := s.engine.Store().GetProject(projectID); ok && proj.APIKey != "" && token != proj.APIKey {
				s.openaiImageErrors.Add(1)
				writeOpenAIError(w, http.StatusUnauthorized, "authentication_error", "unauthorized", nil, "missing or invalid project Bearer key")
				return
			}
		}
	}

	job, err := s.engine.Submit(r.Context(), media.JobRequest{
		Model:          modelName,
		Modality:       media.ModalityImage,
		Prompt:         prompt,
		Count:          n,
		Resolution:     normSize,
		AspectRatio:    aspectRatio,
		Seed:           body.Seed,
		ExtraParams:    extra,
		FallbackModels: body.FallbackModels,
		MaxCostUSD:     body.MaxCostUSD,
		Cache:          cachePolicy,
		ProjectID:      projectID,
		IdempotencyKey: strings.TrimSpace(r.Header.Get("Idempotency-Key")),
		Wait:           true,
	})
	if err != nil {
		s.openaiImageErrors.Add(1)
		s.writeOpenAIEngineError(w, err)
		return
	}

	if job.Status == media.StatusFailed {
		s.openaiImageErrors.Add(1)
		if job.ErrorCode == "budget_exceeded" {
			code := http.StatusPaymentRequired
			if s.engine.Config().Budget.RejectHTTP429 {
				code = http.StatusTooManyRequests
			}
			writeOpenAIError(w, code, "insufficient_quota", "budget_exceeded", nil, job.Error)
			return
		}
		msg := job.Error
		if msg == "" {
			msg = "upstream image generation failed"
		}
		writeOpenAIError(w, http.StatusBadGateway, "upstream_error", "generation_failed", nil, msg)
		return
	}
	if job.Status != media.StatusSucceeded || len(job.Assets) == 0 {
		s.openaiImageErrors.Add(1)
		writeOpenAIError(w, http.StatusBadGateway, "upstream_error", "empty_generation", nil, "image generation completed without output assets")
		return
	}

	data := make([]openAIImageDatum, 0, len(job.Assets))
	for _, a := range job.Assets {
		revised := strings.TrimSpace(a.Prompt)
		if revised == "" {
			revised = prompt
		}
		item := openAIImageDatum{
			RevisedPrompt: revised,
			AssetID:       a.ID,
			SHA256:        a.SHA256,
		}
		if respFormat == "b64_json" {
			raw, readErr := s.readVaultAssetBytes(a)
			if readErr != nil {
				s.openaiImageErrors.Add(1)
				writeOpenAIError(w, http.StatusInternalServerError, "api_error", "vault_read_error", nil,
					"failed to read vaulted image bytes: "+readErr.Error())
				return
			}
			item.B64JSON = base64.StdEncoding.EncodeToString(raw)
		} else {
			item.URL = s.absoluteAssetURL(r, a)
			item.S3URL = a.S3URL
		}
		data = append(data, item)
	}

	if job.CacheHit {
		s.openaiImageHits.Add(1)
	} else {
		s.openaiImageMisses.Add(1)
	}

	w.Header().Set("X-MuxGate-Cache", cacheHeader(job.CacheHit))
	w.Header().Set("X-MuxGate-Job-Id", job.ID)
	w.Header().Set("X-MuxGate-Project", job.ProjectID)
	w.Header().Set("X-MuxGate-Model", job.Model)
	w.Header().Set("X-MuxGate-Provider", job.Provider)
	w.Header().Set("X-MuxGate-Cost-USD", strconv.FormatFloat(job.CostUSD, 'f', 4, 64))
	w.Header().Set("X-MuxGate-Saved-USD", strconv.FormatFloat(job.SavedUSD, 'f', 4, 64))
	if len(job.Assets) > 0 {
		w.Header().Set("X-MuxGate-Asset-Id", job.Assets[0].ID)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"created":    job.CreatedAt.Unix(),
		"data":       data,
		"job_id":     job.ID,
		"project_id": job.ProjectID,
		"model":      job.Model,
		"provider":   job.Provider,
		"cache_hit":  job.CacheHit,
		"cost_usd":   job.CostUSD,
		"saved_usd":  job.SavedUSD,
	})
}

func (s *Server) requestOpenAIProjectID(r *http.Request, bodyProject, bodyUser string) string {
	if v, ok := r.Context().Value(ctxProjectKey).(string); ok && v != "" {
		return v
	}
	if h := strings.TrimSpace(r.Header.Get("X-MuxGate-Project")); h != "" {
		return h
	}
	if q := strings.TrimSpace(r.URL.Query().Get("project")); q != "" {
		return q
	}
	if p := strings.TrimSpace(bodyProject); p != "" {
		return p
	}
	if u := strings.TrimSpace(bodyUser); u != "" && !strings.ContainsAny(u, " /\\\t\n") {
		return u
	}
	return store.DefaultProjectID
}

func (s *Server) readVaultAssetBytes(a media.Asset) ([]byte, error) {
	if a.LocalPath != "" {
		if raw, err := os.ReadFile(a.LocalPath); err == nil {
			return raw, nil
		}
	}
	resolved, err := s.engine.Vault().ResolvePath(a.ID)
	if err != nil {
		return nil, err
	}
	return os.ReadFile(resolved)
}

func (s *Server) absoluteAssetURL(r *http.Request, a media.Asset) string {
	if strings.HasPrefix(a.URL, "http://") || strings.HasPrefix(a.URL, "https://") {
		return a.URL
	}
	if r != nil && r.Host != "" {
		scheme := "http"
		if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
			scheme = "https"
		}
		return scheme + "://" + r.Host + a.URL
	}
	return a.URL
}

func (s *Server) writeOpenAIEngineError(w http.ResponseWriter, err error) {
	var be *budget.ExceededError
	if errors.As(err, &be) {
		code := http.StatusPaymentRequired
		if s.engine.Config().Budget.RejectHTTP429 {
			code = http.StatusTooManyRequests
		}
		w.Header().Set("X-MuxGate-Project", be.ProjectID)
		writeJSON(w, code, map[string]any{
			"error": map[string]any{
				"message":               be.Message,
				"type":                  "insufficient_quota",
				"param":                 nil,
				"code":                  "budget_exceeded",
				"project_id":            be.ProjectID,
				"limit_type":            be.LimitType,
				"estimated_usd":         be.EstimatedUSD,
				"limit_usd":             be.LimitUSD,
				"remaining_daily_usd":   be.RemainingDailyUSD,
				"remaining_monthly_usd": be.RemainingMonthlyUSD,
			},
		})
		return
	}
	if errors.Is(err, engine.ErrIdempotencyConflict) {
		writeOpenAIError(w, http.StatusConflict, "invalid_request_error", "idempotency_conflict", nil, err.Error())
		return
	}
	if errors.Is(err, engine.ErrCacheMissOnly) {
		writeOpenAIError(w, http.StatusNotFound, "not_found_error", "cache_miss", "cache", err.Error())
		return
	}
	if errors.Is(err, context.DeadlineExceeded) {
		writeOpenAIError(w, http.StatusGatewayTimeout, "timeout_error", "gateway_timeout", nil, err.Error())
		return
	}
	writeOpenAIError(w, http.StatusBadRequest, "invalid_request_error", "invalid_request", nil, err.Error())
}

func writeOpenAIError(w http.ResponseWriter, status int, errType, code string, param any, msg string) {
	writeJSON(w, status, map[string]any{
		"error": map[string]any{
			"message": msg,
			"type":    errType,
			"param":   param,
			"code":    code,
		},
	})
}

func parseImageSize(raw string) (normalized string, width, height int, aspectRatio string, err error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" || s == "auto" {
		return "", 0, 0, "", nil
	}
	switch s {
	case "720p":
		return "720p", 1280, 720, "16:9", nil
	case "1080p":
		return "1080p", 1920, 1080, "16:9", nil
	case "2k":
		return "2k", 2048, 2048, "1:1", nil
	case "4k":
		return "4k", 4096, 4096, "1:1", nil
	}

	parts := strings.Split(s, "x")
	if len(parts) != 2 {
		return "", 0, 0, "", fmt.Errorf("invalid size %q: expected WxH (e.g. 1024x1024, 1792x1024) or auto", raw)
	}
	w, errW := strconv.Atoi(strings.TrimSpace(parts[0]))
	h, errH := strconv.Atoi(strings.TrimSpace(parts[1]))
	if errW != nil || errH != nil {
		return "", 0, 0, "", fmt.Errorf("invalid size %q: width and height must be positive integers", raw)
	}
	if w < openAIMinImageDimension || w > openAIMaxImageDimension || h < openAIMinImageDimension || h > openAIMaxImageDimension {
		return "", 0, 0, "", fmt.Errorf("invalid size %q: dimensions must be between %d and %d pixels", raw, openAIMinImageDimension, openAIMaxImageDimension)
	}
	g := gcdInt(w, h)
	return fmt.Sprintf("%dx%d", w, h), w, h, fmt.Sprintf("%d:%d", w/g, h/g), nil
}

func isValidImageQuality(q string) bool {
	switch q {
	case "auto", "low", "medium", "high", "standard", "hd":
		return true
	default:
		return false
	}
}

func gcdInt(a, b int) int {
	for b != 0 {
		a, b = b, a%b
	}
	if a <= 0 {
		return 1
	}
	return a
}
