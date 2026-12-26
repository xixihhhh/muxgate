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
// exposing 6 budget-guarded multimodal tools directly inside the single muxgate binary.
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

type toolDefinition struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

// ServeStdio reads newline-delimited JSON-RPC 2.0 requests from in and writes responses to out.
func (s *Server) ServeStdio(ctx context.Context, in io.Reader, out io.Writer) error {
	scanner := bufio.NewScanner(in)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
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
			Description: "Pre-flight USD cost estimation for AI video, image, or audio generation with optional cross-provider price comparison.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"model":        map[string]any{"type": "string", "description": "Model ID or alias (e.g. seedance-2.5, kling-3.0, wan-3.0, veo-3.1, gpt-image-1, openai-tts-1)"},
					"duration_sec": map[string]any{"type": "number", "description": "Video duration in seconds"},
					"resolution":   map[string]any{"type": "string", "description": "Target resolution (e.g. 720p, 1080p, 1024x1024)"},
					"audio":        map[string]any{"type": "boolean", "description": "Whether synchronized audio generation is enabled"},
					"prompt":       map[string]any{"type": "string", "description": "Optional text prompt (used for TTS character pricing)"},
					"compare":      map[string]any{"type": "boolean", "description": "Include sorted cross-provider price comparison"},
				},
				"required": []string{"model"},
			},
		},
		{
			Name:        "list_media_models",
			Description: "List available AI video, image, and audio models in MuxGate with unit pricing, audio support, and local/configured status.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"modality": map[string]any{"type": "string", "enum": []string{"video", "image", "audio"}, "description": "Optional modality filter"},
				},
			},
		},
		{
			Name:        "generate_media",
			Description: "Submit a budget-guarded multimodal generation job (video, image, or audio) with automatic deduplication cache, auto-mirror vault, and provider fallback. REQUIRES max_cost_usd guard.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"model":           map[string]any{"type": "string", "description": "Target model ID (e.g. seedance-2.5, kling-3.0, gpt-image-1, openai-tts-1)"},
					"prompt":          map[string]any{"type": "string", "description": "Generation prompt or speech script"},
					"max_cost_usd":    map[string]any{"type": "number", "description": "REQUIRED hard USD cap for this single call; job is rejected before calling any vendor if estimated cost exceeds this cap"},
					"duration_sec":    map[string]any{"type": "number", "description": "Duration in seconds (video)"},
					"resolution":      map[string]any{"type": "string", "description": "Resolution (e.g. 720p, 1080p, 1024x1024)"},
					"aspect_ratio":    map[string]any{"type": "string", "description": "Aspect ratio (e.g. 16:9, 9:16, 1:1)"},
					"audio":           map[string]any{"type": "boolean", "description": "Enable synchronized video audio"},
					"voice":           map[string]any{"type": "string", "description": "Voice ID for audio/TTS"},
					"seed":            map[string]any{"type": "integer", "description": "Optional deterministic seed"},
					"input_image_url": map[string]any{"type": "string", "description": "Optional first-frame / reference image URL"},
					"fallback_models": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Ordered fallback models if primary fails"},
					"cache":           map[string]any{"type": "string", "enum": []string{"default", "bypass", "refresh", "only"}},
					"wait":            map[string]any{"type": "boolean", "description": "Wait for job completion (default true)"},
				},
				"required": []string{"model", "prompt", "max_cost_usd"},
			},
		},
		{
			Name:        "get_media_job",
			Description: "Get current status, cost, cache hit info, and local mirrored asset paths/URLs for a media job ID.",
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
			Description: "Inspect daily/monthly USD spend, remaining budget caps, cumulative saved_usd from cache hits & VCR replays, and cache hit rate.",
			InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{},
			},
		},
		{
			Name:        "search_cached_assets",
			Description: "Search locally mirrored and content-addressed cached media assets by prompt text, modality, or model.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"query":    map[string]any{"type": "string", "description": "Substring to match in prompt, model, or asset ID"},
					"modality": map[string]any{"type": "string", "enum": []string{"video", "image", "audio"}},
					"model":    map[string]any{"type": "string"},
					"limit":    map[string]any{"type": "integer"},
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
			Modality media.Modality `json:"modality"`
		}
		_ = json.Unmarshal(rawArgs, &args)
		specs := s.engine.Catalog().List(args.Modality)
		out := make([]map[string]any, 0, len(specs))
		for _, sp := range specs {
			out = append(out, map[string]any{
				"id":             sp.ID,
				"provider":       sp.Provider,
				"display_name":   sp.DisplayName,
				"modality":       sp.Modality,
				"unit":           sp.Unit,
				"unit_price_usd": sp.UnitPriceUSD,
				"supports_audio": sp.SupportsAudio,
				"local":          sp.Local,
				"configured":     s.engine.Registry().IsConfigured(sp.Provider),
			})
		}
		return map[string]any{"mode": s.engine.Config().Mode, "models": out}, false

	case "generate_media":
		var args struct {
			Model          string           `json:"model"`
			Prompt         string           `json:"prompt"`
			MaxCostUSD     *float64         `json:"max_cost_usd"`
			DurationSec    float64          `json:"duration_sec"`
			Resolution     string           `json:"resolution"`
			AspectRatio    string           `json:"aspect_ratio"`
			Audio          bool             `json:"audio"`
			Voice          string           `json:"voice"`
			Seed           *int64           `json:"seed"`
			InputImageURL  string           `json:"input_image_url"`
			FallbackModels []string         `json:"fallback_models"`
			Cache          media.CachePolicy `json:"cache"`
			Wait           *bool            `json:"wait"`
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
			Model:          args.Model,
			Prompt:         args.Prompt,
			DurationSec:    args.DurationSec,
			Resolution:     args.Resolution,
			AspectRatio:    args.AspectRatio,
			Audio:          args.Audio,
			Voice:          args.Voice,
			Seed:           args.Seed,
			InputImageURL:  args.InputImageURL,
			FallbackModels: args.FallbackModels,
			Cache:          args.Cache,
			MaxCostUSD:     args.MaxCostUSD,
			Wait:           wait,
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
		return map[string]any{
			"mode":   s.engine.Config().Mode,
			"budget": s.engine.Budget().Status(),
		}, false

	case "search_cached_assets":
		var args struct {
			Query    string         `json:"query"`
			Modality media.Modality `json:"modality"`
			Model    string         `json:"model"`
			Limit    int            `json:"limit"`
		}
		_ = json.Unmarshal(rawArgs, &args)
		if args.Limit <= 0 {
			args.Limit = 20
		}
		assets := s.engine.Store().SearchAssets(args.Query, args.Modality, args.Model, args.Limit)
		return map[string]any{"total": len(assets), "assets": assets}, false

	default:
		return map[string]any{"error": "unknown tool: " + name}, true
	}
}
