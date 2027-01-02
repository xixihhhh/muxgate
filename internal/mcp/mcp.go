package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/xixihhhh/muxgate/internal/engine"
	"github.com/xixihhhh/muxgate/internal/media"
	"github.com/xixihhhh/muxgate/internal/version"
)

// Server implements a native JSON-RPC 2.0 stdio Model Context Protocol (MCP) server
// exposing 10 budget-guarded multimodal tools directly inside the single muxgate binary.
type Server struct {
	engine *engine.Engine
}

func NewServer(eng *engine.Engine) *Server {
	return &Server{engine: eng}
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type toolAnnotations struct {
	Title           string `json:"title"`
	ReadOnlyHint    bool   `json:"readOnlyHint"`
	DestructiveHint bool   `json:"destructiveHint"`
	IdempotentHint  bool   `json:"idempotentHint"`
	OpenWorldHint   bool   `json:"openWorldHint"`
}

type toolDefinition struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Annotations toolAnnotations `json:"annotations"`
	InputSchema map[string]any  `json:"inputSchema"`
}

// ServeStdio reads newline-delimited JSON-RPC 2.0 requests from in and writes responses to out.
func (s *Server) ServeStdio(ctx context.Context, in io.Reader, out io.Writer) error {
	scanner := bufio.NewScanner(in)
	scanner.Buffer(make([]byte, 0, 64*1024), 8*1024*1024)
	enc := json.NewEncoder(out)

	for scanner.Scan() {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var req rpcRequest
		if err := json.Unmarshal([]byte(line), &req); err != nil {
			_ = enc.Encode(rpcResponse{
				JSONRPC: "2.0",
				Error:   &rpcError{Code: -32700, Message: "parse error: " + err.Error()},
			})
			continue
		}
		resp := s.handleRequest(ctx, req)
		if resp != nil {
			if err := enc.Encode(resp); err != nil {
				return err
			}
		}
	}
	return scanner.Err()
}

func (s *Server) handleRequest(ctx context.Context, req rpcRequest) *rpcResponse {
	// Notifications have no ID and receive no response.
	isNotification := len(req.ID) == 0 || string(req.ID) == "null"

	switch req.Method {
	case "initialize":
		return &rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"protocolVersion": "2024-11-05",
				"capabilities": map[string]any{
					"tools": map[string]any{},
				},
				"serverInfo": map[string]any{
					"name":    "muxgate",
					"version": version.Version,
				},
			},
		}
	case "notifications/initialized":
		if isNotification {
			return nil
		}
		return &rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{}}
	case "ping":
		return &rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{}}
	case "tools/list":
		return &rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"tools": s.toolDefinitions(),
			},
		}
	case "tools/call":
		var params struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &params); err != nil {
			return &rpcResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Error:   &rpcError{Code: -32602, Message: "invalid params: " + err.Error()},
			}
		}
		result, isErr := s.callTool(ctx, params.Name, params.Arguments)
		b, _ := json.MarshalIndent(result, "", "  ")
		return &rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"content": []map[string]any{
					{"type": "text", "text": string(b)},
				},
				"isError": isErr,
			},
		}
	default:
		if isNotification {
			return nil
		}
		return &rpcResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &rpcError{Code: -32601, Message: "method not found: " + req.Method},
		}
	}
}

func (s *Server) toolDefinitions() []toolDefinition {
	return []toolDefinition{
		{
			Name:        "estimate_media_cost",
			Description: "Pre-flight USD cost estimation for AI video, image, or audio generation with optional cross-provider price comparison, commercial license_tier metadata, and lifecycle/deprecation warnings.",
			Annotations: toolAnnotations{
				Title:           "Estimate Media Cost",
				ReadOnlyHint:    true,
				DestructiveHint: false,
				IdempotentHint:  true,
				OpenWorldHint:   false,
			},
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"model":        map[string]any{"type": "string", "description": "Model ID or alias (e.g. ltx-2.5-fast, ltx-2.5-pro, comfyui/ltx-2.5, happywan, happywan-prime, seedance-2.6, muse-video-2, magi-2.5, magi-2, wan-3.0, kling-4.5, minimax-h3, gpt-image-2, seedream-5.5, openai-tts-1)"},
					"duration_sec": map[string]any{"type": "number", "description": "Video duration in seconds"},
					"resolution":   map[string]any{"type": "string", "description": "Target resolution (e.g. 720p, 1080p, 1440p, 4k, 1024x1024)"},
					"audio":        map[string]any{"type": "boolean", "description": "Whether synchronized audio generation is enabled"},
					"prompt":       map[string]any{"type": "string", "description": "Optional text prompt (used for TTS character pricing)"},
					"compare":      map[string]any{"type": "boolean", "description": "Include sorted cross-provider price comparison"},
				},
				"required": []string{"model"},
			},
		},
		{
			Name:        "list_media_models",
			Description: "List available AI video, image, and audio models in MuxGate with unit pricing, upstream model ID, lifecycle status (active/legacy/deprecated), commercial license_tier (commercial-api/open-weights-apache2/open-weights-community/local-demo), replacement guidance, audio support, and local/configured status.",
			Annotations: toolAnnotations{
				Title:           "List Media Models",
				ReadOnlyHint:    true,
				DestructiveHint: false,
				IdempotentHint:  true,
				OpenWorldHint:   false,
			},
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"modality":     map[string]any{"type": "string", "enum": []string{"video", "image", "audio"}, "description": "Optional modality filter"},
					"status":       map[string]any{"type": "string", "enum": []string{"active", "legacy", "deprecated"}, "description": "Optional lifecycle status filter"},
					"license_tier": map[string]any{"type": "string", "enum": []string{"commercial-api", "open-weights-apache2", "open-weights-community", "local-demo"}, "description": "Optional commercial license tier filter"},
				},
			},
		},
		{
			Name:        "generate_media",
			Description: "Submit a budget-guarded multimodal generation job (video, image, or audio) with automatic deduplication cache, auto-mirror vault, and provider fallback. REQUIRES max_cost_usd guard.",
			Annotations: toolAnnotations{
				Title:           "Generate Media",
				ReadOnlyHint:    false,
				DestructiveHint: false,
				IdempotentHint:  false,
				OpenWorldHint:   true,
			},
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"model":               map[string]any{"type": "string", "description": "Target model ID (e.g. ltx-2.5-fast, ltx-2.5-pro, happywan, happywan-prime, seedance-2.6, muse-video-2, magi-2.5, wan-3.0, kling-4.5, gpt-image-2, openai-tts-1)"},
					"prompt":              map[string]any{"type": "string", "description": "Generation prompt or speech script"},
					"max_cost_usd":        map[string]any{"type": "number", "description": "REQUIRED hard USD cap for this single call; job is rejected before calling any vendor if estimated cost exceeds this cap"},
					"project_id":          map[string]any{"type": "string", "description": "Optional multi-tenant project ID for isolated budget quotas"},
					"duration_sec":        map[string]any{"type": "number", "description": "Duration in seconds (video)"},
					"resolution":          map[string]any{"type": "string", "description": "Resolution (e.g. 720p, 1080p, 1024x1024)"},
					"aspect_ratio":        map[string]any{"type": "string", "description": "Aspect ratio (e.g. 16:9, 9:16, 1:1)"},
					"audio":               map[string]any{"type": "boolean", "description": "Enable synchronized video audio"},
					"voice":               map[string]any{"type": "string", "description": "Voice ID for audio/TTS"},
					"seed":                map[string]any{"type": "integer", "description": "Optional deterministic seed"},
					"input_image_url":     map[string]any{"type": "string", "description": "Optional first-frame / reference image URL or asset_<sha256>"},
					"reference_asset_ids": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Optional uploaded Vault asset_<sha256> IDs for deterministic cross-provider cache keys"},
					"fallback_models":     map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Ordered fallback models if primary fails"},
					"webhook_url":         map[string]any{"type": "string", "description": "Optional async HMAC-signed webhook URL"},
					"cache":               map[string]any{"type": "string", "enum": []string{"default", "bypass", "refresh", "only"}},
					"wait":                map[string]any{"type": "boolean", "description": "Wait for job completion (default true)"},
				},
				"required": []string{"model", "prompt", "max_cost_usd"},
			},
		},
		{
			Name:        "get_media_job",
			Description: "Get current status, cost, cache hit info, and local mirrored asset paths/URLs for a media job ID.",
			Annotations: toolAnnotations{
				Title:           "Get Media Job",
				ReadOnlyHint:    true,
				DestructiveHint: false,
				IdempotentHint:  true,
				OpenWorldHint:   false,
			},
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"job_id": map[string]any{"type": "string", "description": "MuxGate job ID (e.g. mgj_...)"},
				},
				"required": []string{"job_id"},
			},
		},
		{
			Name:        "get_budget_status",
			Description: "Inspect daily/monthly USD spend, remaining budget caps, cumulative saved_usd from cache hits & VCR replays, and cache hit rate (global or per project_id).",
			Annotations: toolAnnotations{
				Title:           "Get Budget Status",
				ReadOnlyHint:    true,
				DestructiveHint: false,
				IdempotentHint:  true,
				OpenWorldHint:   false,
			},
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"project_id": map[string]any{"type": "string", "description": "Optional project tenant ID; omit for global gateway ledger"},
				},
			},
		},
		{
			Name:        "search_cached_assets",
			Description: "Search locally mirrored and content-addressed cached media assets by prompt text, modality, or model.",
			Annotations: toolAnnotations{
				Title:           "Search Cached Assets",
				ReadOnlyHint:    true,
				DestructiveHint: false,
				IdempotentHint:  true,
				OpenWorldHint:   false,
			},
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"query":      map[string]any{"type": "string", "description": "Substring to match in prompt, model, or asset ID"},
					"modality":   map[string]any{"type": "string", "enum": []string{"video", "image", "audio"}},
					"model":      map[string]any{"type": "string"},
					"project_id": map[string]any{"type": "string"},
					"limit":      map[string]any{"type": "integer"},
				},
			},
		},
		{
			Name:        "submit_media_batch",
			Description: "Submit a bounded-concurrency media batch from either an items array or a shot-manifest.json v1.0 object, enforcing a REQUIRED hard per-batch max_cost_usd breaker and producing a resolved shot-manifest.json pointing to /assets/... URIs.",
			Annotations: toolAnnotations{
				Title:           "Submit Media Batch",
				ReadOnlyHint:    false,
				DestructiveHint: false,
				IdempotentHint:  false,
				OpenWorldHint:   true,
			},
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"name":            map[string]any{"type": "string", "description": "Optional batch name"},
					"project_id":      map[string]any{"type": "string", "description": "Optional project tenant ID"},
					"max_cost_usd":    map[string]any{"type": "number", "description": "REQUIRED hard per-batch USD circuit breaker cap"},
					"concurrency":     map[string]any{"type": "integer", "minimum": 1, "maximum": 16, "description": "Bounded worker concurrency (1..16, default 4)"},
					"default_model":   map[string]any{"type": "string", "description": "Default model for items/shots that omit one"},
					"resolution":      map[string]any{"type": "string", "description": "Default resolution for shot-manifest shots (e.g. 1080p)"},
					"audio":           map[string]any{"type": "boolean", "description": "Default synchronized audio setting for shot-manifest shots"},
					"fallback_models": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"items":           map[string]any{"type": "array", "description": "Array of {id, title, request: JobRequest} batch items"},
					"manifest":        map[string]any{"type": "object", "description": "Optional shot-manifest.json v1.0 object (alternative to items)"},
					"wait":            map[string]any{"type": "boolean", "description": "Wait for batch completion (default true)"},
				},
				"required": []string{"max_cost_usd"},
			},
		},
		{
			Name:        "get_batch_status",
			Description: "Inspect batch execution counters (completed/failed/cached/saved_usd), per-item statuses, and optional resolved shot-manifest.json pointing to mirrored /assets/... URIs.",
			Annotations: toolAnnotations{
				Title:           "Get Batch Status",
				ReadOnlyHint:    true,
				DestructiveHint: false,
				IdempotentHint:  true,
				OpenWorldHint:   false,
			},
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"batch_id":         map[string]any{"type": "string", "description": "MuxGate batch ID (e.g. mgb_...)"},
					"include_manifest": map[string]any{"type": "boolean", "description": "Include full resolved shot-manifest.json (default true)"},
				},
				"required": []string{"batch_id"},
			},
		},
		{
			Name:        "list_provider_telemetry",
			Description: "List per-provider runtime telemetry: request count, success rate %, P50/P95 latency (ms), USD spend, cache savings, and fallback recoveries.",
			Annotations: toolAnnotations{
				Title:           "List Provider Telemetry",
				ReadOnlyHint:    true,
				DestructiveHint: false,
				IdempotentHint:  true,
				OpenWorldHint:   false,
			},
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"only_active": map[string]any{"type": "boolean", "description": "If true, only return providers with at least 1 recorded request"},
				},
			},
		},
		{
			Name:        "list_vault_assets",
			Description: "List content-addressed assets in the MuxGate Asset Vault (both uploaded asset_<sha256> reference assets and generated mirrored media) with SHA-256 hashes, sizes, and local URLs.",
			Annotations: toolAnnotations{
				Title:           "List Vault Assets",
				ReadOnlyHint:    true,
				DestructiveHint: false,
				IdempotentHint:  true,
				OpenWorldHint:   false,
			},
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"query":      map[string]any{"type": "string", "description": "Optional substring filter over prompt, filename, model, or SHA-256"},
					"modality":   map[string]any{"type": "string", "enum": []string{"video", "image", "audio"}},
					"source":     map[string]any{"type": "string", "enum": []string{"upload", "generated"}, "description": "Filter by asset origin"},
					"project_id": map[string]any{"type": "string"},
					"limit":      map[string]any{"type": "integer"},
				},
			},
		},
	}
}

func (s *Server) callTool(ctx context.Context, name string, rawArgs json.RawMessage) (any, bool) {
	switch name {
	case "estimate_media_cost":
		var req media.EstimateRequest
		if err := json.Unmarshal(rawArgs, &req); err != nil {
			return map[string]any{"error": err.Error()}, true
		}
		resp, err := s.engine.Estimate(req)
		if err != nil {
			return map[string]any{"error": err.Error()}, true
		}
		return resp, false

	case "list_media_models":
		var args struct {
			Modality    media.Modality `json:"modality"`
			Status      string         `json:"status"`
			LicenseTier string         `json:"license_tier"`
		}
		_ = json.Unmarshal(rawArgs, &args)
		statusFilter := strings.ToLower(strings.TrimSpace(args.Status))
		licenseFilter := strings.ToLower(strings.TrimSpace(args.LicenseTier))
		specs := s.engine.Catalog().List(args.Modality)
		out := make([]map[string]any, 0, len(specs))
		for _, sp := range specs {
			if statusFilter != "" && strings.ToLower(sp.Status) != statusFilter {
				continue
			}
			if licenseFilter != "" && strings.ToLower(sp.LicenseTier) != licenseFilter {
				continue
			}
			item := map[string]any{
				"id":             sp.ID,
				"provider":       sp.Provider,
				"upstream_model": sp.UpstreamModel,
				"display_name":   sp.DisplayName,
				"modality":       sp.Modality,
				"unit":           sp.Unit,
				"unit_price_usd": sp.UnitPriceUSD,
				"supports_audio": sp.SupportsAudio,
				"local":          sp.Local,
				"configured":     s.engine.ModelConfigured(sp.Provider, sp.Modality),
				"status":         sp.Status,
				"license_tier":   sp.LicenseTier,
				"as_of":          sp.AsOf,
			}
			if sp.Replacement != "" {
				item["replacement"] = sp.Replacement
			}
			if sp.DeprecationNote != "" {
				item["deprecation_note"] = sp.DeprecationNote
			}
			out = append(out, item)
		}
		return map[string]any{
			"mode":            s.engine.Config().Mode,
			"catalog_version": s.engine.Catalog().Version,
			"models":          out,
		}, false

	case "generate_media":
		var args struct {
			Model             string            `json:"model"`
			Prompt            string            `json:"prompt"`
			MaxCostUSD        *float64          `json:"max_cost_usd"`
			ProjectID         string            `json:"project_id"`
			DurationSec       float64           `json:"duration_sec"`
			Resolution        string            `json:"resolution"`
			AspectRatio       string            `json:"aspect_ratio"`
			Audio             bool              `json:"audio"`
			Voice             string            `json:"voice"`
			Seed              *int64            `json:"seed"`
			InputImageURL     string            `json:"input_image_url"`
			ReferenceAssetIDs []string          `json:"reference_asset_ids"`
			FallbackModels    []string          `json:"fallback_models"`
			WebhookURL        string            `json:"webhook_url"`
			Cache             media.CachePolicy `json:"cache"`
			Wait              *bool             `json:"wait"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return map[string]any{"error": err.Error()}, true
		}
		if args.MaxCostUSD == nil {
			return map[string]any{
				"error": "max_cost_usd is required on generate_media to prevent runaway agent spend (tip: call estimate_media_cost first)",
			}, true
		}
		wait := true
		if args.Wait != nil {
			wait = *args.Wait
		}
		job, err := s.engine.Submit(ctx, media.JobRequest{
			Model:             args.Model,
			Prompt:            args.Prompt,
			ProjectID:         args.ProjectID,
			DurationSec:       args.DurationSec,
			Resolution:        args.Resolution,
			AspectRatio:       args.AspectRatio,
			Audio:             args.Audio,
			Voice:             args.Voice,
			Seed:              args.Seed,
			InputImageURL:     args.InputImageURL,
			ReferenceAssetIDs: args.ReferenceAssetIDs,
			FallbackModels:    args.FallbackModels,
			WebhookURL:        args.WebhookURL,
			Cache:             args.Cache,
			MaxCostUSD:        args.MaxCostUSD,
			Wait:              wait,
		})
		if err != nil {
			return map[string]any{"error": err.Error()}, true
		}
		return job, job.Status == media.StatusFailed

	case "get_media_job":
		var args struct {
			JobID string `json:"job_id"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return map[string]any{"error": err.Error()}, true
		}
		job, ok := s.engine.Store().GetJob(args.JobID)
		if !ok {
			return map[string]any{"error": fmt.Sprintf("job %q not found", args.JobID)}, true
		}
		return job, false

	case "get_budget_status":
		var args struct {
			ProjectID string `json:"project_id"`
		}
		_ = json.Unmarshal(rawArgs, &args)
		return map[string]any{
			"mode":   s.engine.Config().Mode,
			"budget": s.engine.Budget().StatusForProject(args.ProjectID),
		}, false

	case "search_cached_assets":
		var args struct {
			Query     string         `json:"query"`
			Modality  media.Modality `json:"modality"`
			Model     string         `json:"model"`
			ProjectID string         `json:"project_id"`
			Limit     int            `json:"limit"`
		}
		_ = json.Unmarshal(rawArgs, &args)
		if args.Limit <= 0 {
			args.Limit = 20
		}
		assets := s.engine.Store().SearchAssetsFiltered(args.Query, args.Modality, args.Model, args.ProjectID, "", args.Limit)
		return map[string]any{"total": len(assets), "assets": assets}, false

	case "submit_media_batch":
		var args struct {
			Name           string                   `json:"name"`
			ProjectID      string                   `json:"project_id"`
			MaxCostUSD     *float64                 `json:"max_cost_usd"`
			Concurrency    int                      `json:"concurrency"`
			DefaultModel   string                   `json:"default_model"`
			Resolution     string                   `json:"resolution"`
			Audio          bool                     `json:"audio"`
			FallbackModels []string                 `json:"fallback_models"`
			Items          []media.BatchItemRequest `json:"items"`
			Manifest       *media.ShotManifest      `json:"manifest"`
			Wait           *bool                    `json:"wait"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return map[string]any{"error": err.Error()}, true
		}
		if args.MaxCostUSD == nil {
			return map[string]any{
				"error": "max_cost_usd is required on submit_media_batch to enforce a hard batch USD circuit breaker",
			}, true
		}
		wait := true
		if args.Wait != nil {
			wait = *args.Wait
		}
		var (
			batch *media.Batch
			err   error
		)
		if args.Manifest != nil {
			batch, err = s.engine.SubmitManifestBatch(ctx, media.ManifestBatchRequest{
				Manifest:       *args.Manifest,
				Name:           args.Name,
				ProjectID:      args.ProjectID,
				Model:          args.DefaultModel,
				Resolution:     args.Resolution,
				Audio:          args.Audio,
				Concurrency:    args.Concurrency,
				MaxCostUSD:     args.MaxCostUSD,
				FallbackModels: args.FallbackModels,
				Wait:           wait,
			})
		} else {
			batch, err = s.engine.SubmitBatch(ctx, media.BatchRequest{
				Name:           args.Name,
				ProjectID:      args.ProjectID,
				Concurrency:    args.Concurrency,
				MaxCostUSD:     args.MaxCostUSD,
				DefaultModel:   args.DefaultModel,
				FallbackModels: args.FallbackModels,
				Items:          args.Items,
				Wait:           wait,
			})
		}
		if err != nil {
			return map[string]any{"error": err.Error()}, true
		}
		return batch, batch.Status == media.BatchStatusFailed

	case "get_batch_status":
		var args struct {
			BatchID         string `json:"batch_id"`
			IncludeManifest *bool  `json:"include_manifest"`
		}
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return map[string]any{"error": err.Error()}, true
		}
		batch, ok := s.engine.Store().GetBatch(args.BatchID)
		if !ok {
			return map[string]any{"error": fmt.Sprintf("batch %q not found", args.BatchID)}, true
		}
		if args.IncludeManifest != nil && !*args.IncludeManifest {
			batch.ResolvedManifest = nil
			batch.SourceManifest = nil
		}
		return batch, false

	case "list_provider_telemetry":
		var args struct {
			OnlyActive bool `json:"only_active"`
		}
		_ = json.Unmarshal(rawArgs, &args)
		stats := s.engine.ProviderStats()
		if args.OnlyActive {
			filtered := make([]media.ProviderStats, 0, len(stats))
			for _, st := range stats {
				if st.Requests > 0 {
					filtered = append(filtered, st)
				}
			}
			stats = filtered
		}
		return map[string]any{
			"mode":      s.engine.Config().Mode,
			"total":     len(stats),
			"providers": stats,
		}, false

	case "list_vault_assets":
		var args struct {
			Query     string         `json:"query"`
			Modality  media.Modality `json:"modality"`
			Source    string         `json:"source"`
			ProjectID string         `json:"project_id"`
			Limit     int            `json:"limit"`
		}
		_ = json.Unmarshal(rawArgs, &args)
		if args.Limit <= 0 {
			args.Limit = 50
		}
		assets := s.engine.Store().SearchAssetsFiltered(args.Query, args.Modality, "", args.ProjectID, args.Source, args.Limit)
		return map[string]any{
			"total":  len(assets),
			"assets": assets,
		}, false

	default:
		return map[string]any{"error": "unknown tool: " + name}, true
	}
}
