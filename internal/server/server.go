package server

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/xixihhhh/muxgate/internal/budget"
	"github.com/xixihhhh/muxgate/internal/dashboard"
	"github.com/xixihhhh/muxgate/internal/engine"
	"github.com/xixihhhh/muxgate/internal/media"
	"github.com/xixihhhh/muxgate/internal/version"
)

// Server exposes the Unified Async Media Job API, OpenAI-compatible routes,
// local Asset Vault serving, Prometheus metrics, and the embedded Web Dashboard.
type Server struct {
	engine *engine.Engine
	mux    *http.ServeMux
}

func New(eng *engine.Engine) *Server {
	s := &Server{engine: eng, mux: http.NewServeMux()}
	s.routes()
	return s
}

func (s *Server) Handler() http.Handler {
	return s.corsMiddleware(s.authMiddleware(s.mux))
}

func (s *Server) routes() {
	// Health & Metrics
	s.mux.HandleFunc("GET /healthz", s.handleHealth)
	s.mux.HandleFunc("GET /metrics", s.handleMetrics)

	// Unified Async Media Job API
	s.mux.HandleFunc("POST /v1/media/jobs", s.handleCreateJob)
	s.mux.HandleFunc("GET /v1/media/jobs", s.handleListJobs)
	s.mux.HandleFunc("GET /v1/media/jobs/{id}", s.handleGetJob)
	s.mux.HandleFunc("DELETE /v1/media/jobs/{id}", s.handleDeleteJob)
	s.mux.HandleFunc("POST /v1/media/estimate", s.handleEstimate)

	// Gateway telemetry & assets
	s.mux.HandleFunc("GET /v1/budget", s.handleBudget)
	s.mux.HandleFunc("GET /v1/providers", s.handleProviders)
	s.mux.HandleFunc("GET /v1/assets", s.handleListAssets)
	s.mux.HandleFunc("GET /assets/{id}", s.handleServeAsset)

	// OpenAI-compatible convenience routes
	s.mux.HandleFunc("GET /v1/models", s.handleModels)
	s.mux.HandleFunc("POST /v1/videos/generations", s.handleOpenAIVideo)
	s.mux.HandleFunc("POST /v1/images/generations", s.handleOpenAIImage)
	s.mux.HandleFunc("POST /v1/audio/speech", s.handleOpenAISpeech)

	// Embedded Studio Dashboard
	staticFS := http.FileServer(http.FS(dashboard.FS()))
	s.mux.Handle("GET /", staticFS)
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"status":         "ok",
		"version":        version.Version,
		"mode":           s.engine.Config().Mode,
		"cache_enabled":  s.engine.Config().Cache.Enabled,
		"active_jobs":    s.engine.Store().ActiveJobCount(),
		"vcr_cassettes":  s.engine.VCR().Count(),
		"timestamp":      time.Now().UTC().Format(time.RFC3339),
	})
}

func (s *Server) handleCreateJob(w http.ResponseWriter, r *http.Request) {
	var req media.JobRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	if req.IdempotencyKey == "" {
		req.IdempotencyKey = strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	}
	job, err := s.engine.Submit(r.Context(), req)
	if err != nil {
		s.writeEngineError(w, err)
		return
	}
	status := http.StatusAccepted
	if job.Status.IsTerminal() {
		status = http.StatusOK
	}
	writeJSON(w, status, job)
}

func (s *Server) handleListJobs(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit := 50
	if l, err := strconv.Atoi(q.Get("limit")); err == nil && l > 0 && l <= 500 {
		limit = l
	}
	status := media.JobStatus(strings.ToLower(strings.TrimSpace(q.Get("status"))))
	modality := media.Modality(strings.ToLower(strings.TrimSpace(q.Get("modality"))))
	jobs := s.engine.Store().ListJobs(limit, status, modality)
	writeJSON(w, http.StatusOK, map[string]any{
		"object": "list",
		"data":   jobs,
		"total":  len(jobs),
	})
}

func (s *Server) handleGetJob(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	job, ok := s.engine.Store().GetJob(id)
	if !ok {
		writeError(w, http.StatusNotFound, "not_found", "job not found")
		return
	}
	writeJSON(w, http.StatusOK, job)
}

func (s *Server) handleDeleteJob(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	job, err := s.engine.CancelJob(id)
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, job)
}

func (s *Server) handleEstimate(w http.ResponseWriter, r *http.Request) {
	var req media.EstimateRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	resp, err := s.engine.Estimate(req)
	if err != nil {
		writeError(w, http.StatusBadRequest, "estimate_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleBudget(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.engine.Budget().Status())
}

func (s *Server) handleProviders(w http.ResponseWriter, _ *http.Request) {
	health := s.engine.Registry().HealthList()
	models := s.engine.Catalog().List("")
	counts := map[string]int{}
	for _, m := range models {
		counts[m.Provider]++
	}
	type providerRow struct {
		Name        string `json:"name"`
		Configured  bool   `json:"configured"`
		Local       bool   `json:"local"`
		BaseURL     string `json:"base_url"`
		AuthMode    string `json:"auth_mode"`
		ModelsCount int    `json:"models_count"`
	}
	rows := make([]providerRow, 0, len(health))
	for _, h := range health {
		rows = append(rows, providerRow{
			Name:        h.Name,
			Configured:  h.Configured,
			Local:       h.Local,
			BaseURL:     h.BaseURL,
			AuthMode:    h.AuthMode,
			ModelsCount: counts[h.Name],
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"mode":      s.engine.Config().Mode,
		"providers": rows,
		"routes":    s.engine.Config().Routes,
	})
}

func (s *Server) handleListAssets(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit := 50
	if l, err := strconv.Atoi(q.Get("limit")); err == nil && l > 0 && l <= 200 {
		limit = l
	}
	assets := s.engine.Store().SearchAssets(
		q.Get("q"),
		media.Modality(strings.ToLower(q.Get("modality"))),
		q.Get("model"),
		limit,
	)
	writeJSON(w, http.StatusOK, map[string]any{
		"object": "list",
		"data":   assets,
		"total":  len(assets),
	})
}

func (s *Server) handleServeAsset(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	fullPath, err := s.engine.Vault().ResolvePath(id)
	if err != nil {
		writeError(w, http.StatusNotFound, "asset_not_found", "asset not found")
		return
	}
	f, err := os.Open(fullPath)
	if err != nil {
		writeError(w, http.StatusNotFound, "asset_not_found", "asset not found")
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "io_error", err.Error())
		return
	}
	if meta, ok := s.engine.Store().GetAsset(id); ok && meta.ContentType != "" {
		w.Header().Set("Content-Type", meta.ContentType)
	}
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	w.Header().Set("ETag", `"`+id+`"`)
	http.ServeContent(w, r, id, info.ModTime(), f)
}

func (s *Server) handleModels(w http.ResponseWriter, r *http.Request) {
	mod := media.Modality(strings.ToLower(r.URL.Query().Get("modality")))
	specs := s.engine.Catalog().List(mod)
	type modelObj struct {
		ID                 string             `json:"id"`
		Object             string             `json:"object"`
		OwnedBy            string             `json:"owned_by"`
		DisplayName        string             `json:"display_name"`
		Modality           media.Modality     `json:"modality"`
		Unit               string             `json:"unit"`
		UnitPriceUSD       float64            `json:"unit_price_usd"`
		SupportsAudio      bool               `json:"supports_audio,omitempty"`
		Local              bool               `json:"local,omitempty"`
		Configured         bool               `json:"configured"`
		UpstreamModel      string             `json:"upstream_model"`
		ResolutionPricing  map[string]float64 `json:"resolution_multipliers,omitempty"`
		Aliases            []string           `json:"aliases,omitempty"`
	}
	items := make([]modelObj, 0, len(specs))
	for _, sp := range specs {
		items = append(items, modelObj{
			ID:                sp.ID,
			Object:            "model",
			OwnedBy:           sp.Provider,
			DisplayName:       sp.DisplayName,
			Modality:          sp.Modality,
			Unit:              sp.Unit,
			UnitPriceUSD:      sp.UnitPriceUSD,
			SupportsAudio:     sp.SupportsAudio,
			Local:             sp.Local,
			Configured:        s.engine.Registry().IsConfigured(sp.Provider),
			UpstreamModel:     sp.UpstreamModel,
			ResolutionPricing: sp.ResolutionMultipliers,
			Aliases:           sp.Aliases,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"object": "list",
		"data":   items,
	})
}

// OpenAI-compatible POST /v1/videos/generations
func (s *Server) handleOpenAIVideo(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Model          string   `json:"model"`
		Prompt         string   `json:"prompt"`
		Duration       float64  `json:"duration"`
		DurationSec    float64  `json:"duration_sec"`
		Size           string   `json:"size"`
		Resolution     string   `json:"resolution"`
		AspectRatio    string   `json:"aspect_ratio"`
		Audio          bool     `json:"audio"`
		Seed           *int64   `json:"seed"`
		InputImageURL  string   `json:"input_image_url"`
		FallbackModels []string `json:"fallback_models"`
		MaxCostUSD     *float64 `json:"max_cost_usd"`
		Cache          string   `json:"cache"`
		Wait           *bool    `json:"wait"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	dur := body.DurationSec
	if dur <= 0 {
		dur = body.Duration
	}
	res := body.Resolution
	if res == "" {
		res = body.Size
	}
	wait := true
	if body.Wait != nil {
		wait = *body.Wait
	}
	job, err := s.engine.Submit(r.Context(), media.JobRequest{
		Model:          body.Model,
		Modality:       media.ModalityVideo,
		Prompt:         body.Prompt,
		DurationSec:    dur,
		Resolution:     res,
		AspectRatio:    body.AspectRatio,
		Audio:          body.Audio,
		Seed:           body.Seed,
		InputImageURL:  body.InputImageURL,
		FallbackModels: body.FallbackModels,
		MaxCostUSD:     body.MaxCostUSD,
		Cache:          media.CachePolicy(body.Cache),
		IdempotencyKey: strings.TrimSpace(r.Header.Get("Idempotency-Key")),
		Wait:           wait,
	})
	if err != nil {
		s.writeEngineError(w, err)
		return
	}
	data := make([]map[string]any, 0, len(job.Assets))
	for _, a := range job.Assets {
		data = append(data, map[string]any{
			"url":       a.URL,
			"s3_url":    a.S3URL,
			"asset_id":  a.ID,
			"sha256":    a.SHA256,
			"mime_type": a.ContentType,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"created":   job.CreatedAt.Unix(),
		"job_id":    job.ID,
		"status":    job.Status,
		"model":     job.Model,
		"provider":  job.Provider,
		"cache_hit": job.CacheHit,
		"cost_usd":  job.CostUSD,
		"saved_usd": job.SavedUSD,
		"data":      data,
	})
}

// OpenAI-compatible POST /v1/images/generations
func (s *Server) handleOpenAIImage(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Model      string   `json:"model"`
		Prompt     string   `json:"prompt"`
		N          int      `json:"n"`
		Size       string   `json:"size"`
		Seed       *int64   `json:"seed"`
		MaxCostUSD *float64 `json:"max_cost_usd"`
		Cache      string   `json:"cache"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	job, err := s.engine.Submit(r.Context(), media.JobRequest{
		Model:          body.Model,
		Modality:       media.ModalityImage,
		Prompt:         body.Prompt,
		Count:          body.N,
		Resolution:     body.Size,
		Seed:           body.Seed,
		MaxCostUSD:     body.MaxCostUSD,
		Cache:          media.CachePolicy(body.Cache),
		IdempotencyKey: strings.TrimSpace(r.Header.Get("Idempotency-Key")),
		Wait:           true,
	})
	if err != nil {
		s.writeEngineError(w, err)
		return
	}
	if job.Status == media.StatusFailed {
		writeError(w, http.StatusBadGateway, "generation_failed", job.Error)
		return
	}
	data := make([]map[string]any, 0, len(job.Assets))
	for _, a := range job.Assets {
		data = append(data, map[string]any{
			"url":      a.URL,
			"asset_id": a.ID,
			"sha256":   a.SHA256,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"created":   job.CreatedAt.Unix(),
		"job_id":    job.ID,
		"model":     job.Model,
		"cache_hit": job.CacheHit,
		"cost_usd":  job.CostUSD,
		"saved_usd": job.SavedUSD,
		"data":      data,
	})
}

// OpenAI-compatible POST /v1/audio/speech (returns raw audio bytes with MuxGate telemetry headers)
func (s *Server) handleOpenAISpeech(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Model          string   `json:"model"`
		Input          string   `json:"input"`
		Voice          string   `json:"voice"`
		Speed          float64  `json:"speed"`
		ResponseFormat string   `json:"response_format"`
		MaxCostUSD     *float64 `json:"max_cost_usd"`
		Cache          string   `json:"cache"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	job, err := s.engine.Submit(r.Context(), media.JobRequest{
		Model:          body.Model,
		Modality:       media.ModalityAudio,
		Prompt:         body.Input,
		Voice:          body.Voice,
		Speed:          body.Speed,
		Format:         body.ResponseFormat,
		MaxCostUSD:     body.MaxCostUSD,
		Cache:          media.CachePolicy(body.Cache),
		IdempotencyKey: strings.TrimSpace(r.Header.Get("Idempotency-Key")),
		Wait:           true,
	})
	if err != nil {
		s.writeEngineError(w, err)
		return
	}
	if job.Status != media.StatusSucceeded || len(job.Assets) == 0 {
		writeError(w, http.StatusBadGateway, "generation_failed", job.Error)
		return
	}
	asset := job.Assets[0]
	raw, err := os.ReadFile(asset.LocalPath)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "asset_read_error", err.Error())
		return
	}
	w.Header().Set("Content-Type", asset.ContentType)
	w.Header().Set("X-MuxGate-Job-ID", job.ID)
	w.Header().Set("X-MuxGate-Asset-ID", asset.ID)
	w.Header().Set("X-MuxGate-Cache", cacheHeader(job.CacheHit))
	w.Header().Set("X-MuxGate-Cost-USD", strconv.FormatFloat(job.CostUSD, 'f', 4, 64))
	w.Header().Set("X-MuxGate-Saved-USD", strconv.FormatFloat(job.SavedUSD, 'f', 4, 64))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(raw)
}

func (s *Server) writeEngineError(w http.ResponseWriter, err error) {
	var be *budget.ExceededError
	if errors.As(err, &be) {
		code := http.StatusPaymentRequired
		if s.engine.Config().Budget.RejectHTTP429 {
			code = http.StatusTooManyRequests
		}
		writeJSON(w, code, map[string]any{
			"error": map[string]any{
				"code":                  "budget_exceeded",
				"message":               be.Message,
				"limit_type":            be.LimitType,
				"estimated_usd":         be.EstimatedUSD,
				"limit_usd":             be.LimitUSD,
				"remaining_daily_usd":   be.RemainingDailyUSD,
				"remaining_monthly_usd": be.RemainingMonthlyUSD,
			},
		})
		return
	}
	if errors.Is(err, engine.ErrCacheMissOnly) {
		writeError(w, http.StatusNotFound, "cache_miss", err.Error())
		return
	}
	writeError(w, http.StatusBadRequest, "bad_request", err.Error())
}

func (s *Server) authMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		apiKey := s.engine.Config().Server.APIKey
		if apiKey == "" || !strings.HasPrefix(r.URL.Path, "/v1/") {
			next.ServeHTTP(w, r)
			return
		}
		auth := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if auth == apiKey || r.Header.Get("X-API-Key") == apiKey {
			next.ServeHTTP(w, r)
			return
		}
		writeError(w, http.StatusUnauthorized, "unauthorized", "missing or invalid MuxGate API key")
	})
}

func (s *Server) corsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, DELETE, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, X-API-Key, Idempotency-Key")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func decodeJSON(r *http.Request, dst any) error {
	defer r.Body.Close()
	dec := json.NewDecoder(io.LimitReader(r.Body, 4*1024*1024))
	return dec.Decode(dst)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]any{
		"error": map[string]any{
			"code":    code,
			"message": msg,
		},
	})
}

func cacheHeader(hit bool) string {
	if hit {
		return "HIT"
	}
	return "MISS"
}
