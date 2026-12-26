package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xixihhhh/muxgate/internal/catalog"
	"github.com/xixihhhh/muxgate/internal/config"
	"github.com/xixihhhh/muxgate/internal/engine"
	"github.com/xixihhhh/muxgate/internal/media"
	"github.com/xixihhhh/muxgate/internal/provider"
	"github.com/xixihhhh/muxgate/internal/store"
	"github.com/xixihhhh/muxgate/internal/vault"
	"github.com/xixihhhh/muxgate/internal/vcr"
)

func TestMCPStdioJSONRPCIntegration(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Default()
	cfg.Mode = media.ModeDryRun
	cfg.DataDir = dir
	cfg.Storage.AssetsDir = filepath.Join(dir, "assets")
	cfg.VCR.Dir = filepath.Join(dir, "cassettes")

	cat, _ := catalog.LoadDefault()
	st, _ := store.Open(cfg.DataDir)
	v, _ := vault.New(cfg.Storage.AssetsDir, "", cfg.Storage.S3)
	rec, _ := vcr.NewRecorder(cfg.VCR.Dir, true)
	reg := provider.NewRegistry(cfg, nil)
	eng := engine.New(cfg, cat, st, v, rec, reg)

	srv := NewServer(eng)

	requests := []string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05","capabilities":{},"clientInfo":{"name":"test","version":"1.0"}}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"estimate_media_cost","arguments":{"model":"seedance-2.5","duration_sec":5,"resolution":"1080p","audio":true,"compare":true}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"generate_media","arguments":{"model":"seedance-2.5","prompt":"missing cap should fail"}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"generate_media","arguments":{"model":"seedance-2.5","prompt":"cyberpunk neon street","duration_sec":5,"resolution":"1080p","max_cost_usd":2.0}}}`,
		`{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"generate_media","arguments":{"model":"seedance-2.5","prompt":"cyberpunk neon street","duration_sec":5,"resolution":"1080p","max_cost_usd":2.0}}}`,
		`{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"get_budget_status","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":8,"method":"tools/call","params":{"name":"search_cached_assets","arguments":{"query":"cyberpunk"}}}`,
		`{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"list_media_models","arguments":{"modality":"video"}}}`,
	}

	var out bytes.Buffer
	if err := srv.ServeStdio(context.Background(), strings.NewReader(strings.Join(requests, "\n")+"\n"), &out); err != nil {
		t.Fatalf("ServeStdio error: %v", err)
	}

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 9 { // notification produces no response
		t.Fatalf("expected 9 JSON-RPC responses, got %d:\n%s", len(lines), out.String())
	}

	// Verify tools/list has all 6 tools
	var listResp struct {
		Result struct {
			Tools []toolDefinition `json:"tools"`
		} `json:"result"`
	}
	_ = json.Unmarshal([]byte(lines[1]), &listResp)
	if len(listResp.Result.Tools) != 6 {
		t.Fatalf("expected 6 MCP tools, got %d", len(listResp.Result.Tools))
	}

	// Verify id=4 (missing max_cost_usd) returned isError=true
	var guardResp struct {
		Result struct {
			IsError bool `json:"isError"`
		} `json:"result"`
	}
	_ = json.Unmarshal([]byte(lines[3]), &guardResp)
	if !guardResp.Result.IsError {
		t.Fatalf("expected missing max_cost_usd to return isError=true")
	}

	// Verify id=6 (second identical call) hit cache
	var callResp struct {
		Result struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
			IsError bool `json:"isError"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(lines[5]), &callResp); err != nil || callResp.Result.IsError || len(callResp.Result.Content) == 0 {
		t.Fatalf("unexpected second generate_media response: %s", lines[5])
	}
	var job media.Job
	if err := json.Unmarshal([]byte(callResp.Result.Content[0].Text), &job); err != nil {
		t.Fatalf("decode tool text json: %v", err)
	}
	if !job.CacheHit || job.SavedUSD != 0.6 {
		t.Fatalf("expected cache_hit=true and saved_usd=0.6, got %+v", job)
	}

	// Verify id=8 search_cached_assets found cyberpunk asset
	var searchResp struct {
		Result struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"result"`
	}
	_ = json.Unmarshal([]byte(lines[7]), &searchResp)
	if len(searchResp.Result.Content) == 0 || !strings.Contains(searchResp.Result.Content[0].Text, `"total": 1`) {
		t.Fatalf("expected search_cached_assets to return 1 asset, got: %s", lines[7])
	}
}
