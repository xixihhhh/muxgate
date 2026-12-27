package server

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/xixihhhh/muxgate/internal/engine"
	"github.com/xixihhhh/muxgate/internal/media"
)

// Capabilities describe the gateway protocol. They do not assert that a
// particular provider has credentials or that a paid request will succeed.
func (s *Server) handleCapabilities(w http.ResponseWriter, r *http.Request) {
	project, _ := r.Context().Value(ctxProjectKey).(string)
	writeJSON(w, http.StatusOK, map[string]any{
		"metrics": s.admin(r) || (!s.engine.Config().Server.RequiresKey() && !s.engine.Store().HasProjectKeys()),
		"admin":   s.admin(r), "frozen": s.engine.Store().Frozen(), "ledger_export": s.admin(r) || project != "",
		"object": "muxgate.capabilities", "mode": s.engine.Config().Mode, "project_id": project,
		"video": map[string]any{
			"create": "/v1/videos", "retrieve": "/v1/videos/{id}", "content": "/v1/videos/{id}/content",
			"cancel": "/v1/media/jobs/{id}", "input_reference": true, "max_input_references": 1,
			"formats": []string{"application/json", "multipart/form-data"}, "variants": []string{"video"},
		},
		"image": map[string]any{"create": "/v1/images/generations", "response_formats": []string{"url", "b64_json"}},
	})
}

func setJobHeaders(w http.ResponseWriter, job *media.Job) {
	w.Header().Set("X-MuxGate-Mode", string(job.Mode))
	w.Header().Set("X-MuxGate-Job-Id", job.ID)
	w.Header().Set("X-MuxGate-Project", job.ProjectID)
	w.Header().Set("X-MuxGate-Model", job.Model)
	w.Header().Set("X-MuxGate-Provider", job.Provider)
	w.Header().Set("X-MuxGate-Cache", cacheHeader(job.CacheHit))
	w.Header().Set("X-MuxGate-Cost-USD", strconv.FormatFloat(job.CostUSD, 'f', 4, 64))
	w.Header().Set("X-MuxGate-Saved-USD", strconv.FormatFloat(job.SavedUSD, 'f', 4, 64))
	if len(job.Assets) != 0 {
		w.Header().Set("X-MuxGate-Asset-Id", job.Assets[0].ID)
	}
}

type videoInput struct {
	Model          string            `json:"model"`
	Prompt         string            `json:"prompt"`
	Seconds        json.Number       `json:"seconds"`
	Size           string            `json:"size"`
	InputReference string            `json:"input_reference"`
	ProjectID      string            `json:"project_id"`
	MaxCostUSD     *float64          `json:"max_cost_usd"`
	Seed           *int64            `json:"seed"`
	Audio          bool              `json:"audio"`
	Cache          media.CachePolicy `json:"cache"`
}

func decodeVideoInput(w http.ResponseWriter, r *http.Request, body *videoInput) ([]byte, error) {
	kind, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil && r.Header.Get("Content-Type") != "" {
		return nil, err
	}
	var raw []byte
	var input io.Reader
	switch kind {
	case "application/json", "":
		input = http.MaxBytesReader(w, r.Body, int64(base64.StdEncoding.EncodedLen(maxAssetBytes)+maxUploadMetadataBytes))
	case "multipart/form-data":
		r.Body = http.MaxBytesReader(w, r.Body, maxAssetBytes+maxUploadMetadataBytes)
		err := r.ParseMultipartForm(1 << 20)
		if r.MultipartForm != nil {
			defer r.MultipartForm.RemoveAll()
		}
		if err != nil {
			return nil, err
		}
		fields := make(map[string]any)
		for name, values := range r.MultipartForm.Value {
			if len(values) != 1 {
				return nil, fmt.Errorf("expected a single %s", name)
			}
			switch name {
			case "max_cost_usd", "seed", "audio":
				fields[name] = json.RawMessage(values[0])
			default:
				fields[name] = values[0]
			}
		}
		for name, files := range r.MultipartForm.File {
			if name != "input_reference" || len(files) != 1 || fields[name] != nil {
				return nil, errors.New("only one input_reference file is supported")
			}
			if files[0].Size > maxAssetBytes {
				return nil, &http.MaxBytesError{Limit: maxAssetBytes}
			}
			file, err := files[0].Open()
			if err != nil {
				return nil, err
			}
			defer file.Close()
			raw, err = io.ReadAll(io.LimitReader(file, maxAssetBytes+1))
			if err != nil {
				return nil, err
			}
			if len(raw) == 0 {
				return nil, errors.New("empty input_reference")
			}
		}
		buf, err := json.Marshal(fields)
		if err != nil {
			return nil, errors.New("invalid numeric or boolean field")
		}
		input = bytes.NewReader(buf)
	default:
		return nil, errors.New("use application/json or multipart/form-data")
	}
	dec := json.NewDecoder(input)
	dec.DisallowUnknownFields()
	if err := dec.Decode(body); err != nil {
		return nil, err
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return nil, err
		}
		return nil, errors.New("expected one video request")
	}
	if strings.HasPrefix(body.InputReference, "data:") {
		meta, payload, ok := strings.Cut(body.InputReference, ",")
		if !ok || !strings.HasSuffix(meta, ";base64") {
			return nil, errors.New("invalid input_reference data URI")
		}
		raw, err = base64.StdEncoding.DecodeString(payload)
		if err != nil || len(raw) == 0 {
			return nil, errors.New("invalid base64 input_reference")
		}
		body.InputReference = ""
	}
	if len(raw) > maxAssetBytes {
		return nil, &http.MaxBytesError{Limit: maxAssetBytes}
	}
	return raw, nil
}

// Use the catalog resolution, not a raw WxH string, for budget pricing.
var videoSizes = map[string][2]string{
	"1280x720": {"720p", "16:9"}, "720x1280": {"720p", "9:16"},
	"1920x1080": {"1080p", "16:9"}, "1080x1920": {"1080p", "9:16"},
	"1792x1024": {"1080p", "7:4"}, "1024x1792": {"1080p", "4:7"},
}

func (s *Server) handleCreateVideo(w http.ResponseWriter, r *http.Request) {
	var in videoInput
	raw, err := decodeVideoInput(w, r, &in)
	if err != nil {
		var large *http.MaxBytesError
		if errors.As(err, &large) {
			uploadTooLarge(w)
			return
		}
		writeError(w, 400, "invalid_request", err.Error())
		return
	}
	project := s.requestProjectID(r, in.ProjectID)
	if !s.canAccessProject(r, project) {
		writeError(w, 401, "unauthorized", "project API key required")
		return
	}
	if in.Model == "" {
		in.Model = s.engine.Config().Routes.Video.DefaultModel
	}
	spec, ok := s.engine.Catalog().Resolve(in.Model)
	if !ok || spec.Modality != media.ModalityVideo {
		writeError(w, 400, "invalid_model", "choose a video model listed in /v1/models")
		return
	}
	seconds := spec.DefaultDurationSec
	if in.Seconds != "" {
		seconds, err = in.Seconds.Float64()
		if err != nil || seconds < 1 || math.Trunc(seconds) != seconds || (spec.MaxDurationSec > 0 && seconds > spec.MaxDurationSec) {
			writeError(w, 400, "invalid_seconds", "seconds must be a positive whole number within the model limit")
			return
		}
	}
	if strings.TrimSpace(in.Prompt) == "" || (in.MaxCostUSD != nil && *in.MaxCostUSD < 0) {
		writeError(w, 400, "invalid_request", "provide a prompt and a non-negative cost limit")
		return
	}
	size, ok := videoSizes[strings.ToLower(strings.TrimSpace(in.Size))]
	if in.Size != "" && !ok {
		writeError(w, 400, "invalid_size", "unsupported video size, use e.g. 1280x720 or 720x1280")
		return
	}
	switch in.Cache {
	case "", media.CacheDefault, media.CacheRefresh, media.CacheBypass, media.CacheOnly:
	default:
		writeError(w, 400, "invalid_cache_policy", "unsupported cache policy")
		return
	}
	ref := strings.TrimSpace(in.InputReference)
	if (len(raw) > 0 || ref != "") && !engine.SupportsFirstFrame(spec.Provider) {
		writeError(w, 400, "unsupported_reference", "this adapter cannot accept a first frame")
		return
	}
	if len(raw) > 0 {
		ct := http.DetectContentType(raw)
		if ct != "image/png" && ct != "image/jpeg" && ct != "image/webp" {
			writeError(w, 400, "invalid_reference", "provide a PNG, JPEG or WebP first frame")
			return
		}
		a, _, err := s.engine.UploadAsset(r.Context(), raw, media.ModalityImage, ct, "", project, "")
		if err != nil {
			writeError(w, 400, "upload_failed", err.Error())
			return
		}
		ref = a.ID
	} else if ref != "" {
		if strings.HasPrefix(ref, "asset_") || strings.HasPrefix(ref, "/assets/") {
			ref = strings.TrimPrefix(ref, "/assets/")
			if a, found := s.engine.Store().GetAsset(ref); !found || a.ProjectID != project || a.Modality != media.ModalityImage {
				writeError(w, 400, "invalid_reference", "image not found in this project")
				return
			}
		} else if u, err := url.Parse(ref); err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil {
			writeError(w, 400, "invalid_reference", "provide an image URL or a project asset")
			return
		}
	}
	job, err := s.engine.Submit(r.Context(), media.JobRequest{
		Model: spec.ID, Modality: media.ModalityVideo, Prompt: in.Prompt, DurationSec: seconds,
		Resolution: size[0], AspectRatio: size[1], InputImageURL: ref, ProjectID: project, MaxCostUSD: in.MaxCostUSD,
		Seed: in.Seed, Audio: in.Audio, Cache: in.Cache, IdempotencyKey: strings.TrimSpace(r.Header.Get("Idempotency-Key")),
	})
	if err != nil {
		s.writeOpenAIEngineError(w, err)
		return
	}
	setJobHeaders(w, job)
	if job.ErrorCode == "budget_exceeded" {
		writeError(w, s.budgetRejectionStatus(), job.ErrorCode, job.Error)
		return
	}
	writeVideo(w, job)
}

func writeVideo(w http.ResponseWriter, job *media.Job) {
	status, progress := "queued", 0
	var problem any
	var completed any
	switch job.Status {
	case media.StatusRunning, media.StatusMirroring:
		status = "in_progress"
	case media.StatusSucceeded:
		status, progress = "completed", 100
		if job.CompletedAt != nil {
			completed = job.CompletedAt.Unix()
		}
	case media.StatusCancelled, media.StatusFailed:
		status = "failed"
		code := job.ErrorCode
		if job.Status == media.StatusCancelled {
			code = "cancelled"
		}
		problem = map[string]any{"message": job.Error, "code": code}
	}
	size := job.Request.Resolution
	for dims, pair := range videoSizes {
		if pair[0] == job.Request.Resolution && pair[1] == job.Request.AspectRatio {
			size = dims
			break
		}
	}
	writeJSON(w, 200, map[string]any{
		"id": job.ID, "object": "video", "status": status, "progress": progress, "error": problem,
		"created_at": job.CreatedAt.Unix(), "completed_at": completed, "expires_at": nil, "remixed_from_video_id": nil,
		"seconds": strconv.FormatFloat(job.Request.DurationSec, 'f', -1, 64), "size": size, "prompt": job.Request.Prompt,
		"model": job.Model, "provider": job.Provider, "mode": job.Mode, "cache_hit": job.CacheHit, "cost_usd": job.CostUSD,
	})
}

func (s *Server) videoJob(w http.ResponseWriter, r *http.Request) *media.Job {
	job, ok := s.engine.Store().GetJob(r.PathValue("id"))
	if !ok || job.Modality != media.ModalityVideo || !s.canAccessProject(r, job.ProjectID) {
		writeError(w, 404, "not_found", "video not found")
		return nil
	}
	setJobHeaders(w, job)
	return job
}

func (s *Server) handleGetVideo(w http.ResponseWriter, r *http.Request) {
	if job := s.videoJob(w, r); job != nil {
		writeVideo(w, job)
	}
}

func (s *Server) handleVideoContent(w http.ResponseWriter, r *http.Request) {
	job := s.videoJob(w, r)
	if job == nil {
		return
	}
	if variant := r.URL.Query().Get("variant"); variant != "" && variant != "video" {
		writeError(w, 400, "unsupported_variant", "only the video variant is available")
		return
	}
	if job.Status != media.StatusSucceeded || len(job.Assets) == 0 {
		writeError(w, 409, "video_not_ready", "video content unavailable, check the job status")
		return
	}
	r.SetPathValue("id", job.Assets[0].ID)
	s.handleServeAsset(w, r)
}
