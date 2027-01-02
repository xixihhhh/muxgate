package server

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/xixihhhh/muxgate/internal/budget"
	"github.com/xixihhhh/muxgate/internal/dashboard"
	"github.com/xixihhhh/muxgate/internal/engine"
	"github.com/xixihhhh/muxgate/internal/media"
	"github.com/xixihhhh/muxgate/internal/store"
	"github.com/xixihhhh/muxgate/internal/version"
)

//go:embed openapi.yaml
var openapiYAML []byte

type ctxKey string

const ctxProjectKey ctxKey = "muxgate_project_id"

// Server exposes the Unified Async Media Job API, Batch & shot-manifest.json Matrix Engine,
// Multi-Project Quotas, Asset Vault Upload/Purge, HMAC Webhooks, Live SSE Stream, OpenAPI 3.1,
// OpenAI-compatible routes, Prometheus metrics, and the embedded 4-Tab Web Dashboard.
type Server struct {
	engine            *engine.Engine
	mux               *http.ServeMux
	openaiImageHits   atomic.Int64
	openaiImageMisses atomic.Int64
	openaiImageErrors atomic.Int64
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
	// Health, Metrics & OpenAPI 3.1
	s.mux.HandleFunc("GET /healthz", s.handleHealth)
	s.mux.HandleFunc("GET /metrics", s.handleMetrics)
	s.mux.HandleFunc("POST /v1/admin/freeze", s.setFrozen(true))
	s.mux.HandleFunc("POST /v1/admin/unfreeze", s.setFrozen(false))
	s.mux.HandleFunc("GET /v1/ledger/export", s.handleLedger)
	s.mux.HandleFunc("GET /openapi.yaml", s.handleOpenAPI)

	// Unified Async Media Job API
	s.mux.HandleFunc("POST /v1/media/jobs", s.generation(s.handleCreateJob))
	s.mux.HandleFunc("GET /v1/media/jobs", s.handleListJobs)
	s.mux.HandleFunc("GET /v1/media/jobs/{id}", s.handleGetJob)
	s.mux.HandleFunc("DELETE /v1/media/jobs/{id}", s.handleDeleteJob)
	s.mux.HandleFunc("POST /v1/media/estimate", s.handleEstimate)

	// Batch & shot-manifest.json v1.0 Matrix Engine
	s.mux.HandleFunc("POST /v1/media/batches", s.generation(s.handleCreateBatch))
	s.mux.HandleFunc("POST /v1/media/batches/from-manifest", s.generation(s.handleCreateBatchFromManifest))
	s.mux.HandleFunc("GET /v1/media/batches", s.handleListBatches)
	s.mux.HandleFunc("GET /v1/media/batches/{id}", s.handleGetBatch)
	s.mux.HandleFunc("GET /v1/media/batches/{id}/manifest", s.handleGetBatchManifest)

	// Multi-Project Tenants & Budget Quotas
	s.mux.HandleFunc("POST /v1/projects", s.handleCreateProject)
	s.mux.HandleFunc("GET /v1/projects", s.handleListProjects)
	s.mux.HandleFunc("GET /v1/budget", s.handleBudget)

	// Providers, Telemetry, Webhooks & Live SSE
	s.mux.HandleFunc("GET /v1/providers", s.handleProviders)
	s.mux.HandleFunc("GET /v1/providers/stats", s.handleProviderStats)
	s.mux.HandleFunc("GET /v1/webhooks/deliveries", s.handleWebhookDeliveries)
	s.mux.HandleFunc("GET /v1/events", s.handleSSEEvents)

	// Reference Asset Vault Upload, Listing, Purge & Immutable Serving
	s.mux.HandleFunc("POST /v1/assets/upload", s.handleUploadAsset)
	s.mux.HandleFunc("GET /v1/assets", s.handleListAssets)
	s.mux.HandleFunc("DELETE /v1/assets/{id}", s.handleDeleteAsset)
	s.mux.HandleFunc("GET /assets/{id}", s.handleServeAsset)

	// OpenAI-compatible convenience routes
	s.mux.HandleFunc("GET /v1/models", s.handleModels)
	s.mux.HandleFunc("GET /v1/capabilities", s.handleCapabilities)
	s.mux.HandleFunc("POST /v1/videos", s.generation(s.handleCreateVideo))
	s.mux.HandleFunc("GET /v1/videos/{id}", s.handleGetVideo)
	s.mux.HandleFunc("GET /v1/videos/{id}/content", s.handleVideoContent)
	s.mux.HandleFunc("POST /v1/videos/generations", s.generation(s.handleOpenAIVideo))
	s.mux.HandleFunc("POST /v1/images/generations", s.generation(s.handleOpenAIImage))
	s.mux.HandleFunc("POST /v1/audio/speech", s.generation(s.handleOpenAISpeech))

	// Embedded 4-Tab Broadcast Studio Dashboard
	staticFS := http.FileServer(http.FS(dashboard.FS()))
	s.mux.Handle("GET /{$}", staticFS)
	s.mux.Handle("GET /index.html", staticFS)
}

func (s *Server) handleOpenAPI(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/yaml; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=300")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(openapiYAML)
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"status":          "ok",
		"version":         version.Version,
		"mode":            s.engine.Config().Mode,
		"cache_enabled":   s.engine.Config().Cache.Enabled,
		"active_jobs":     s.engine.Store().ActiveJobCount(),
		"vcr_cassettes":   s.engine.VCR().Count(),
		"sse_subscribers": s.engine.Events().SubscriberCount(),
		"timestamp":       time.Now().UTC().Format(time.RFC3339),
	})
}

func (s *Server) requestProjectID(r *http.Request, bodyProject string) string {
	if v, ok := r.Context().Value(ctxProjectKey).(string); ok && v != "" {
		return v
	}
	if h := strings.TrimSpace(r.Header.Get("X-MuxGate-Project")); h != "" {
		return h
	}
	if q := strings.TrimSpace(r.URL.Query().Get("project")); q != "" {
		return q
	}
	if strings.TrimSpace(bodyProject) != "" {
		return strings.TrimSpace(bodyProject)
	}
	return store.DefaultProjectID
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
	req.ProjectID = s.requestProjectID(r, req.ProjectID)
	if !s.canAccessProject(r, req.ProjectID) {
		writeError(w, http.StatusUnauthorized, "unauthorized", "project API key required")
		return
	}
	job, err := s.engine.Submit(r.Context(), req)
	if err != nil {
		s.writeEngineError(w, err)
		return
	}
	setJobHeaders(w, job)
	status := http.StatusAccepted
	if job.ErrorCode == "budget_exceeded" {
		status = s.budgetRejectionStatus()
	} else if job.Status.IsTerminal() {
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
	project := projectFilter(r)
	jobs := s.engine.Store().ListJobsFiltered(limit, status, modality, project)
	queued, inFlight := s.engine.Store().QueueDepth(project)
	writeJSON(w, http.StatusOK, map[string]any{
		"object": "list",
		"data":   jobs,
		"active": queued + inFlight,
		"total":  len(jobs),
	})
}

func (s *Server) handleGetJob(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	job, ok := s.engine.Store().GetJob(id)
	if !ok || !s.canAccessProject(r, job.ProjectID) {
		writeError(w, http.StatusNotFound, "not_found", "job not found")
		return
	}
	setJobHeaders(w, job)
	writeJSON(w, http.StatusOK, job)
}

func (s *Server) handleDeleteJob(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if existing, ok := s.engine.Store().GetJob(id); !ok || !s.canAccessProject(r, existing.ProjectID) {
		writeError(w, http.StatusNotFound, "not_found", "job not found")
		return
	}
	job, err := s.engine.CancelJob(id)
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found", err.Error())
		return
	}
	setJobHeaders(w, job)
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

func (s *Server) handleCreateBatch(w http.ResponseWriter, r *http.Request) {
	var req media.BatchRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	req.ProjectID = s.requestProjectID(r, req.ProjectID)
	if !s.canAccessProject(r, req.ProjectID) {
		writeError(w, http.StatusUnauthorized, "unauthorized", "project API key required")
		return
	}
	batch, err := s.engine.SubmitBatch(r.Context(), req)
	if err != nil {
		s.writeEngineError(w, err)
		return
	}
	status := http.StatusAccepted
	if batch.BudgetTripped && batch.Status == media.BatchStatusFailed {
		status = s.budgetRejectionStatus()
	} else if batch.Status.IsTerminal() {
		status = http.StatusOK
	}
	writeJSON(w, status, batch)
}

func (s *Server) handleCreateBatchFromManifest(w http.ResponseWriter, r *http.Request) {
	defer r.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(r.Body, 8*1024*1024))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}

	// Probe whether caller posted a raw shot-manifest.json v1.0 directly or wrapped in { "manifest": {...} }
	var probe map[string]json.RawMessage
	if err := json.Unmarshal(raw, &probe); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "invalid JSON: "+err.Error())
		return
	}

	var req media.ManifestBatchRequest
	if _, wrapped := probe["manifest"]; wrapped {
		if err := json.Unmarshal(raw, &req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
			return
		}
	} else {
		var manifest media.ShotManifest
		if err := json.Unmarshal(raw, &manifest); err != nil {
			writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
			return
		}
		req.Manifest = manifest
	}

	// Allow query parameter overrides for raw manifest uploads
	q := r.URL.Query()
	if req.Model == "" && q.Get("model") != "" {
		req.Model = q.Get("model")
	}
	if req.Resolution == "" && q.Get("resolution") != "" {
		req.Resolution = q.Get("resolution")
	}
	if !req.Audio && (q.Get("audio") == "true" || q.Get("audio") == "1") {
		req.Audio = true
	}
	if req.Concurrency == 0 && q.Get("concurrency") != "" {
		if c, err := strconv.Atoi(q.Get("concurrency")); err == nil {
			req.Concurrency = c
		}
	}
	if req.MaxCostUSD == nil && q.Get("max_cost_usd") != "" {
		if f, err := strconv.ParseFloat(q.Get("max_cost_usd"), 64); err == nil {
			req.MaxCostUSD = &f
		}
	}
	if !req.Wait && (q.Get("wait") == "true" || q.Get("wait") == "1") {
		req.Wait = true
	}

	req.ProjectID = s.requestProjectID(r, req.ProjectID)
	if !s.canAccessProject(r, req.ProjectID) {
		writeError(w, http.StatusUnauthorized, "unauthorized", "project API key required")
		return
	}
	batch, err := s.engine.SubmitManifestBatch(r.Context(), req)
	if err != nil {
		s.writeEngineError(w, err)
		return
	}
	status := http.StatusAccepted
	if batch.BudgetTripped && batch.Status == media.BatchStatusFailed {
		status = s.budgetRejectionStatus()
	} else if batch.Status.IsTerminal() {
		status = http.StatusOK
	}
	writeJSON(w, status, batch)
}

func (s *Server) handleListBatches(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit := 50
	if l, err := strconv.Atoi(q.Get("limit")); err == nil && l > 0 && l <= 200 {
		limit = l
	}
	status := media.BatchStatus(strings.ToLower(strings.TrimSpace(q.Get("status"))))
	project := projectFilter(r)
	batches := s.engine.Store().ListBatches(limit, status, project)
	writeJSON(w, http.StatusOK, map[string]any{
		"object": "list",
		"data":   batches,
		"total":  len(batches),
	})
}

func (s *Server) handleGetBatch(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	batch, ok := s.engine.Store().GetBatch(id)
	if !ok || !s.canAccessProject(r, batch.ProjectID) {
		writeError(w, http.StatusNotFound, "not_found", "batch not found")
		return
	}
	writeJSON(w, http.StatusOK, batch)
}

func (s *Server) handleGetBatchManifest(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	batch, ok := s.engine.Store().GetBatch(id)
	if !ok || !s.canAccessProject(r, batch.ProjectID) {
		writeError(w, http.StatusNotFound, "not_found", "batch not found")
		return
	}
	if batch.ResolvedManifest == nil {
		writeError(w, http.StatusConflict, "manifest_not_ready", "batch has not completed yet")
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`inline; filename="%s.shot-manifest.json"`, batch.ID))
	w.WriteHeader(http.StatusOK)
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	_ = enc.Encode(batch.ResolvedManifest)
}

func (s *Server) handleCreateProject(w http.ResponseWriter, r *http.Request) {
	// Apply partial updates over the current project so key rotation preserves caps and hooks.
	var body json.RawMessage
	var identity struct {
		ID string `json:"id"`
	}
	if err := decodeJSON(r, &body); err != nil || json.Unmarshal(body, &identity) != nil {
		writeError(w, http.StatusBadRequest, "invalid_project", "Choose a project ID and valid settings.")
		return
	}
	var req media.Project
	if existing, ok := s.engine.Store().GetProject(identity.ID); ok {
		if existing.HasKey() && !s.admin(r) {
			writeError(w, 403, "admin_required", "Only an administrator can replace project keys.")
			return
		}
		req = *existing
	}
	if err := json.Unmarshal(body, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_project", "Check the project settings and key list.")
		return
	}
	proj, err := s.engine.UpsertProject(req)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_project", err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, media.ProjectSummary{
		ID:              proj.ID,
		Name:            proj.Name,
		DailyLimitUSD:   proj.DailyLimitUSD,
		MonthlyLimitUSD: proj.MonthlyLimitUSD,
		PerJobLimitUSD:  proj.PerJobLimitUSD,
		HasAPIKey:       proj.HasKey(),
		WebhookURL:      proj.WebhookURL,
		CreatedAt:       proj.CreatedAt,
		UpdatedAt:       proj.UpdatedAt,
		Budget:          s.engine.Budget().StatusForProject(proj.ID),
	})
}

func (s *Server) handleListProjects(w http.ResponseWriter, r *http.Request) {
	projects := s.engine.ListProjectSummaries()
	if scoped, ok := r.Context().Value(ctxProjectKey).(string); ok {
		all := projects
		projects = nil
		for _, p := range all {
			if p.ID == scoped {
				projects = []media.ProjectSummary{p}
				break
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"object": "list",
		"data":   projects,
		"total":  len(projects),
	})
}

func (s *Server) handleBudget(w http.ResponseWriter, r *http.Request) {
	project := projectFilter(r)
	writeJSON(w, http.StatusOK, s.engine.Budget().StatusForProject(project))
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

func (s *Server) handleProviderStats(w http.ResponseWriter, r *http.Request) {
	stats := s.engine.ProviderStatsForProject(projectFilter(r))
	var totalReq, totalSucc, totalFail, totalCache, totalFB int64
	var totalSpend, totalSaved float64
	for _, st := range stats {
		totalReq += st.Requests
		totalSucc += st.Succeeded
		totalFail += st.Failed
		totalCache += st.CacheHits
		totalFB += st.FallbackRecoveries
		totalSpend += st.SpendUSD
		totalSaved += st.SavedUSD
	}
	overallRate := 0.0
	if totalReq > 0 {
		overallRate = float64(int((float64(totalSucc)/float64(totalReq))*10000+0.5)) / 100
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"object": "list",
		"mode":   s.engine.Config().Mode,
		"summary": map[string]any{
			"requests":            totalReq,
			"succeeded":           totalSucc,
			"failed":              totalFail,
			"cache_hits":          totalCache,
			"success_rate_pct":    overallRate,
			"spend_usd":           totalSpend,
			"saved_usd":           totalSaved,
			"fallback_recoveries": totalFB,
		},
		"data": stats,
	})
}

func (s *Server) handleWebhookDeliveries(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit := 50
	if l, err := strconv.Atoi(q.Get("limit")); err == nil && l > 0 && l <= 200 {
		limit = l
	}
	project := projectFilter(r)
	deliveries := s.engine.Store().ListWebhookDeliveries(limit, q.Get("event"), q.Get("status"), project)
	writeJSON(w, http.StatusOK, map[string]any{
		"object": "list",
		"data":   deliveries,
		"total":  len(deliveries),
	})
}

func (s *Server) handleSSEEvents(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "sse_unsupported", "streaming unsupported by response writer")
		return
	}
	selectedProject := projectFilter(r)

	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	ch, cancel := s.engine.Events().Subscribe(selectedProject)
	defer cancel()

	// Send immediate connected frame
	hello, _ := json.Marshal(map[string]any{
		"version":    version.Version,
		"mode":       s.engine.Config().Mode,
		"project_id": selectedProject,
		"timestamp":  time.Now().UTC().Format(time.RFC3339),
	})
	fmt.Fprintf(w, "event: connected\ndata: %s\n\n", hello)
	flusher.Flush()

	keepalive := time.NewTicker(20 * time.Second)
	defer keepalive.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-keepalive.C:
			fmt.Fprint(w, ": keepalive\n\n")
			flusher.Flush()
		case ev, open := <-ch:
			if !open {
				return
			}
			payload, err := json.Marshal(ev)
			if err != nil {
				continue
			}
			fmt.Fprintf(w, "id: %s\nevent: %s\ndata: %s\n\n", ev.ID, ev.Type, payload)
			flusher.Flush()
		}
	}
}

const maxAssetBytes = 32 << 20
const maxUploadMetadataBytes = 1 << 20

func uploadTooLarge(w http.ResponseWriter) {
	writeError(w, http.StatusRequestEntityTooLarge, "asset_too_large", "file exceeds the 32 MiB upload limit")
}

func (s *Server) handleUploadAsset(w http.ResponseWriter, r *http.Request) {
	ct := strings.ToLower(r.Header.Get("Content-Type"))
	var (
		data        []byte
		contentType string
		filename    string
		modality    media.Modality
		prompt      string
		projectID   string
	)

	if strings.HasPrefix(ct, "multipart/form-data") {
		r.Body = http.MaxBytesReader(w, r.Body, maxAssetBytes+maxUploadMetadataBytes)
		err := r.ParseMultipartForm(1 << 20)
		if r.MultipartForm != nil {
			defer r.MultipartForm.RemoveAll()
		}
		if err != nil {
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) {
				uploadTooLarge(w)
				return
			}
			writeError(w, http.StatusBadRequest, "invalid_multipart", err.Error())
			return
		}
		file, hdr, err := r.FormFile("file")
		if err != nil {
			writeError(w, http.StatusBadRequest, "missing_file", "multipart field 'file' is required")
			return
		}
		defer file.Close()
		if hdr.Size > maxAssetBytes {
			uploadTooLarge(w)
			return
		}
		raw, err := io.ReadAll(io.LimitReader(file, maxAssetBytes+1))
		if err != nil {
			writeError(w, http.StatusBadRequest, "read_error", err.Error())
			return
		}
		data = raw
		filename = hdr.Filename
		contentType = hdr.Header.Get("Content-Type")
		if contentType == "" || contentType == "application/octet-stream" {
			contentType = http.DetectContentType(data)
		}
		modality = media.Modality(strings.ToLower(strings.TrimSpace(r.FormValue("modality"))))
		prompt = strings.TrimSpace(r.FormValue("prompt"))
		projectID = strings.TrimSpace(r.FormValue("project_id"))
	} else {
		var body struct {
			DataBase64  string         `json:"data_base64"`
			ContentType string         `json:"content_type"`
			Filename    string         `json:"filename"`
			Modality    media.Modality `json:"modality"`
			Prompt      string         `json:"prompt"`
			ProjectID   string         `json:"project_id"`
		}
		r.Body = http.MaxBytesReader(w, r.Body, int64(base64.StdEncoding.EncodedLen(maxAssetBytes)+maxUploadMetadataBytes))
		decoder := json.NewDecoder(r.Body)
		err := decoder.Decode(&body)
		if err == nil {
			if err = decoder.Decode(new(any)); err == io.EOF {
				err = nil
			} else if err == nil {
				err = errors.New("expected a single JSON object")
			}
		}
		if err != nil {
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) {
				uploadTooLarge(w)
				return
			}
			writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
			return
		}
		b64 := strings.TrimSpace(body.DataBase64)
		// Strip optional data URI prefix (e.g. data:image/png;base64,...)
		if idx := strings.Index(b64, ","); strings.HasPrefix(b64, "data:") && idx > 0 {
			if body.ContentType == "" {
				meta := b64[len("data:"):idx]
				if semi := strings.IndexByte(meta, ';'); semi > 0 {
					body.ContentType = meta[:semi]
				}
			}
			b64 = b64[idx+1:]
		}
		if b64 == "" {
			writeError(w, http.StatusBadRequest, "missing_data", "data_base64 is required")
			return
		}
		raw, err := base64.StdEncoding.DecodeString(b64)
		if err != nil {
			raw, err = base64.RawStdEncoding.DecodeString(b64)
			if err != nil {
				writeError(w, http.StatusBadRequest, "invalid_base64", err.Error())
				return
			}
		}
		data = raw
		contentType = body.ContentType
		filename = body.Filename
		modality = body.Modality
		prompt = body.Prompt
		projectID = body.ProjectID
	}

	if len(data) > maxAssetBytes {
		uploadTooLarge(w)
		return
	}
	projectID = s.requestProjectID(r, projectID)
	if !s.canAccessProject(r, projectID) {
		writeError(w, http.StatusUnauthorized, "unauthorized", "project API key required")
		return
	}
	asset, dedup, err := s.engine.UploadAsset(r.Context(), data, modality, contentType, filename, projectID, prompt)
	if err != nil {
		writeError(w, http.StatusBadRequest, "upload_failed", err.Error())
		return
	}
	status := http.StatusCreated
	if dedup {
		status = http.StatusOK
	}
	writeJSON(w, status, map[string]any{
		"asset":        asset,
		"id":           asset.ID,
		"sha256":       asset.SHA256,
		"url":          asset.URL,
		"deduplicated": dedup,
	})
}

func (s *Server) handleListAssets(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit := 50
	if l, err := strconv.Atoi(q.Get("limit")); err == nil && l > 0 && l <= 200 {
		limit = l
	}
	project := projectFilter(r)
	assets := s.engine.Store().SearchAssetsFiltered(
		q.Get("q"),
		media.Modality(strings.ToLower(q.Get("modality"))),
		q.Get("model"),
		project,
		q.Get("source"),
		limit,
	)
	writeJSON(w, http.StatusOK, map[string]any{
		"object": "list",
		"data":   assets,
		"total":  len(assets),
	})
}

func (s *Server) handleDeleteAsset(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if a, ok := s.engine.Store().GetAsset(id); !ok || !s.canAccessProject(r, a.ProjectID) {
		writeError(w, http.StatusNotFound, "asset_not_found", "asset not found")
		return
	}
	if err := s.engine.DeleteAsset(id); err != nil {
		writeError(w, http.StatusNotFound, "asset_not_found", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"deleted": true,
		"id":      id,
	})
}

func (s *Server) handleServeAsset(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var fullPath string
	var metaCT string
	if meta, ok := s.engine.Store().GetAsset(id); ok {
		metaCT = meta.ContentType
		if meta.LocalPath != "" {
			if _, err := os.Stat(meta.LocalPath); err == nil {
				fullPath = meta.LocalPath
			}
		}
	}
	if fullPath == "" {
		p, err := s.engine.Vault().ResolvePath(id)
		if err != nil {
			writeError(w, http.StatusNotFound, "asset_not_found", "asset not found")
			return
		}
		fullPath = p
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
	if metaCT != "" {
		w.Header().Set("Content-Type", metaCT)
	}
	if strings.HasPrefix(r.URL.Path, "/v1/") {
		w.Header().Set("Cache-Control", "private, no-store")
	} else {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	}
	w.Header().Set("ETag", `"`+id+`"`)
	http.ServeContent(w, r, fullPath, info.ModTime(), f)
}

func (s *Server) handleModels(w http.ResponseWriter, r *http.Request) {
	mod := media.Modality(strings.ToLower(r.URL.Query().Get("modality")))
	statusFilter := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("status")))
	licenseFilter := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("license_tier")))
	specs := s.engine.Catalog().List(mod)
	type modelObj struct {
		ID                string             `json:"id"`
		Object            string             `json:"object"`
		OwnedBy           string             `json:"owned_by"`
		DisplayName       string             `json:"display_name"`
		Modality          media.Modality     `json:"modality"`
		Unit              string             `json:"unit"`
		UnitPriceUSD      float64            `json:"unit_price_usd"`
		DefaultDuration   float64            `json:"default_duration_sec,omitempty"`
		MaxDuration       float64            `json:"max_duration_sec,omitempty"`
		SupportsAudio     bool               `json:"supports_audio,omitempty"`
		Local             bool               `json:"local,omitempty"`
		Configured        bool               `json:"configured"`
		InputReference    bool               `json:"input_reference"`
		UpstreamModel     string             `json:"upstream_model"`
		Status            string             `json:"status,omitempty"`
		LicenseTier       string             `json:"license_tier,omitempty"`
		Replacement       string             `json:"replacement,omitempty"`
		DeprecationNote   string             `json:"deprecation_note,omitempty"`
		AsOf              string             `json:"as_of,omitempty"`
		ResolutionPricing map[string]float64 `json:"resolution_multipliers,omitempty"`
		Aliases           []string           `json:"aliases,omitempty"`
	}
	items := make([]modelObj, 0, len(specs))
	for _, sp := range specs {
		if statusFilter != "" && strings.ToLower(sp.Status) != statusFilter {
			continue
		}
		if licenseFilter != "" && strings.ToLower(sp.LicenseTier) != licenseFilter {
			continue
		}
		items = append(items, modelObj{
			ID:                sp.ID,
			Object:            "model",
			OwnedBy:           sp.Provider,
			DisplayName:       sp.DisplayName,
			Modality:          sp.Modality,
			Unit:              sp.Unit,
			UnitPriceUSD:      sp.UnitPriceUSD,
			DefaultDuration:   sp.DefaultDurationSec,
			MaxDuration:       sp.MaxDurationSec,
			SupportsAudio:     sp.SupportsAudio,
			Local:             sp.Local,
			Configured:        s.engine.ModelConfigured(sp.Provider, sp.Modality),
			InputReference:    sp.Modality == media.ModalityVideo && engine.SupportsFirstFrame(sp.Provider),
			UpstreamModel:     sp.UpstreamModel,
			Status:            sp.Status,
			LicenseTier:       sp.LicenseTier,
			Replacement:       sp.Replacement,
			DeprecationNote:   sp.DeprecationNote,
			AsOf:              sp.AsOf,
			ResolutionPricing: sp.ResolutionMultipliers,
			Aliases:           sp.Aliases,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"object":          "list",
		"catalog_version": s.engine.Catalog().Version,
		"data":            items,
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
		ProjectID:      s.requestProjectID(r, ""),
		IdempotencyKey: strings.TrimSpace(r.Header.Get("Idempotency-Key")),
		Wait:           wait,
	})
	if err != nil {
		s.writeEngineError(w, err)
		return
	}
	setJobHeaders(w, job)
	if job.ErrorCode == "budget_exceeded" {
		writeError(w, s.budgetRejectionStatus(), "budget_exceeded", job.Error)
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
		"created":    job.CreatedAt.Unix(),
		"job_id":     job.ID,
		"project_id": job.ProjectID,
		"status":     job.Status,
		"model":      job.Model,
		"provider":   job.Provider,
		"cache_hit":  job.CacheHit,
		"cost_usd":   job.CostUSD,
		"saved_usd":  job.SavedUSD,
		"data":       data,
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
		ProjectID:      s.requestProjectID(r, ""),
		IdempotencyKey: strings.TrimSpace(r.Header.Get("Idempotency-Key")),
		Wait:           true,
	})
	if err != nil {
		s.writeEngineError(w, err)
		return
	}
	setJobHeaders(w, job)
	if job.ErrorCode == "budget_exceeded" {
		writeError(w, s.budgetRejectionStatus(), "budget_exceeded", job.Error)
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
	w.Header().Set("X-MuxGate-Project", job.ProjectID)
	w.Header().Set("X-MuxGate-Cache", cacheHeader(job.CacheHit))
	w.Header().Set("X-MuxGate-Cost-USD", strconv.FormatFloat(job.CostUSD, 'f', 4, 64))
	w.Header().Set("X-MuxGate-Saved-USD", strconv.FormatFloat(job.SavedUSD, 'f', 4, 64))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(raw)
}

func (s *Server) budgetRejectionStatus() int {
	if s.engine.Config().Budget.RejectHTTP429 {
		return http.StatusTooManyRequests
	}
	return http.StatusPaymentRequired
}

func (s *Server) writeEngineError(w http.ResponseWriter, err error) {
	if errors.Is(err, store.ErrFrozen) {
		frozenError(w)
		return
	}
	if errors.Is(err, engine.ErrIdempotencyConflict) || errors.Is(err, store.ErrDuplicateKey) {
		writeError(w, http.StatusConflict, "idempotency_conflict", err.Error())
		return
	}
	var be *budget.ExceededError
	if errors.As(err, &be) {
		writeJSON(w, s.budgetRejectionStatus(), map[string]any{
			"error": map[string]any{
				"type":                  "insufficient_quota",
				"code":                  "budget_exceeded",
				"param":                 nil,
				"project_id":            be.ProjectID,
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

func extractBearerToken(r *http.Request) string {
	auth := strings.TrimSpace(r.Header.Get("Authorization"))
	if strings.HasPrefix(strings.ToLower(auth), "bearer ") {
		return strings.TrimSpace(auth[7:])
	}
	if k := strings.TrimSpace(r.Header.Get("X-API-Key")); k != "" {
		return k
	}
	return ""
}

// Project tokens always scope reads as well as writes. Global callers can
// explicitly filter the dashboard without changing their credentials.
func projectFilter(r *http.Request) string {
	if scoped, ok := r.Context().Value(ctxProjectKey).(string); ok {
		return scoped
	}
	if h := strings.TrimSpace(r.Header.Get("X-MuxGate-Project")); h != "" {
		return h
	}
	return strings.TrimSpace(r.URL.Query().Get("project"))
}

func (s *Server) canAccessProject(r *http.Request, project string) bool {
	project = store.NormalizeProjectID(project)
	if scoped, ok := r.Context().Value(ctxProjectKey).(string); ok {
		return scoped == project
	}
	if selected := projectFilter(r); selected != "" && selected != project {
		return false
	}
	if s.admin(r) {
		return true
	}
	p, ok := s.engine.Store().GetProject(project)
	return !ok || !p.HasKey()
}

func (s *Server) authMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/v1/") && r.URL.Path != "/metrics" {
			next.ServeHTTP(w, r)
			return
		}

		w.Header().Set("Cache-Control", "private, no-store")
		guard := s.engine.Config().Server.RequiresKey()
		reqProjHeader := strings.TrimSpace(r.Header.Get("X-MuxGate-Project"))
		token := extractBearerToken(r)

		// Global admin key grants full access to all projects
		if s.admin(r) {
			next.ServeHTTP(w, r)
			return
		}

		// Per-project key check
		if token != "" {
			if proj, ok := s.engine.Store().GetProjectByAPIKey(token); ok {
				selected := strings.TrimSpace(r.URL.Query().Get("project"))
				if (reqProjHeader != "" && reqProjHeader != proj.ID) ||
					(selected != "" && selected != proj.ID) ||
					(r.Method == http.MethodPost && r.URL.Path == "/v1/projects") || r.URL.Path == "/metrics" || strings.HasPrefix(r.URL.Path, "/v1/admin/") {
					writeError(w, http.StatusForbidden, "project_key_mismatch", "this project key cannot access the requested resource")
					return
				}
				ctx := context.WithValue(r.Context(), ctxProjectKey, proj.ID)
				next.ServeHTTP(w, r.WithContext(ctx))
				return
			}
		}

		// If global API key is set, reject missing/invalid token
		if guard || (r.URL.Path == "/metrics" && s.engine.Store().HasProjectKeys()) {
			writeError(w, http.StatusUnauthorized, "unauthorized", "missing or invalid Authorization Bearer key")
			return
		}

		// If target project explicitly requires its own API key, enforce it
		if selected := projectFilter(r); selected != "" {
			if proj, ok := s.engine.Store().GetProject(selected); ok && proj.HasKey() {
				writeError(w, http.StatusUnauthorized, "unauthorized", "missing or invalid project Bearer key")
				return
			}
		}

		next.ServeHTTP(w, r)
	})
}

func (s *Server) corsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("X-MuxGate-Mode", string(s.engine.Config().Mode))
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, X-API-Key, X-MuxGate-Project, Idempotency-Key")
		w.Header().Set("Access-Control-Expose-Headers", "Allow, X-MuxGate-Mode, X-MuxGate-Cache, X-MuxGate-Job-Id, X-MuxGate-Asset-Id, X-MuxGate-Project, X-MuxGate-Model, X-MuxGate-Provider, X-MuxGate-Cost-USD, X-MuxGate-Saved-USD")
		if r.Method == http.MethodOptions {
			// Ask the same method-aware mux used by real requests. Never report
			// an arbitrary path as a working generation endpoint.
			var allowed []string
			probe := new(http.Request)
			*probe = *r
			for _, method := range []string{"GET", "HEAD", "POST", "DELETE"} {
				probe.Method = method
				_, pattern := s.mux.Handler(probe)
				if pattern == "" || (pattern == "GET /v1/videos/{id}" && r.URL.Path == "/v1/videos/generations") {
					continue
				}
				allowed = append(allowed, method)
			}
			if len(allowed) == 0 {
				http.NotFound(w, r)
				return
			}
			methods := strings.Join(append(allowed, "OPTIONS"), ", ")
			w.Header().Set("Allow", methods)
			w.Header().Set("Access-Control-Allow-Methods", methods)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func decodeJSON(r *http.Request, dst any) error {
	return decodeJSONLimit(r, dst, 4*1024*1024)
}

func decodeJSONLimit(r *http.Request, dst any, maxBytes int64) error {
	defer r.Body.Close()
	dec := json.NewDecoder(io.LimitReader(r.Body, maxBytes))
	return dec.Decode(dst)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	var buf bytes.Buffer
	_ = json.NewEncoder(&buf).Encode(v)
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(buf.Bytes())
}

func writeError(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]any{
		"error": map[string]any{
			"type":    openAIErrorTypeForStatus(status),
			"code":    code,
			"param":   nil,
			"message": msg,
		},
	})
}

func openAIErrorTypeForStatus(status int) string {
	switch status {
	case http.StatusUnauthorized:
		return "authentication_error"
	case http.StatusForbidden:
		return "permission_error"
	case http.StatusNotFound:
		return "not_found_error"
	case http.StatusPaymentRequired, http.StatusTooManyRequests:
		return "insufficient_quota"
	case http.StatusBadGateway, http.StatusServiceUnavailable:
		return "upstream_error"
	case http.StatusGatewayTimeout:
		return "timeout_error"
	default:
		if status >= 500 {
			return "api_error"
		}
		return "invalid_request_error"
	}
}

func cacheHeader(hit bool) string {
	if hit {
		return "HIT"
	}
	return "MISS"
}
