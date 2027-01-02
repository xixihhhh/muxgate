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
	st, err := store.Open(cfg.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	v, _ := vault.New(cfg.Storage.AssetsDir, "", cfg.Storage.S3)
	rec, _ := vcr.NewRecorder(cfg.VCR.Dir, true)
	reg := provider.NewRegistry(cfg, nil)
	eng := engine.New(cfg, cat, st, v, rec, reg)

	// Pre-seed one uploaded reference asset so list_vault_assets sees both uploaded & generated assets
	refBytes, ct, _ := media.GenerateSyntheticMedia(media.ModalityImage, "mcp-ref", "gpt-image-1", "product")
	if _, _, err := eng.UploadAsset(context.Background(), refBytes, media.ModalityImage, ct, "ref.png", "default", "product reference"); err != nil {
		t.Fatal(err)
	}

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
		`{"jsonrpc":"2.0","id":10,"method":"tools/call","params":{"name":"submit_media_batch","arguments":{"items":[{"id":"x","request":{"model":"seedance-2.5","prompt":"missing batch cap"}}]}}}`,
		`{"jsonrpc":"2.0","id":11,"method":"tools/call","params":{"name":"submit_media_batch","arguments":{"max_cost_usd":5.0,"concurrency":2,"default_model":"seedance-2.5","resolution":"1080p","manifest":{"schema_version":"1.0","title":"MCP Spot","fps":30,"aspect_ratio":"16:9","shots":[{"id":"shot-1","title":"Open","source_uri":"","source_in_s":0,"source_out_s":5,"timeline_in_s":0,"timeline_out_s":5,"prompt":"cyberpunk neon street"},{"id":"shot-2","title":"Close","source_uri":"","source_in_s":0,"source_out_s":5,"timeline_in_s":5,"timeline_out_s":10,"prompt":"glacier sunrise drone shot"}]}}}}`,
		`{"jsonrpc":"2.0","id":12,"method":"tools/call","params":{"name":"list_provider_telemetry","arguments":{"only_active":true}}}`,
		`{"jsonrpc":"2.0","id":13,"method":"tools/call","params":{"name":"list_vault_assets","arguments":{"source":"upload"}}}`,
	}

	var out bytes.Buffer
	if err := srv.ServeStdio(context.Background(), strings.NewReader(strings.Join(requests, "\n")+"\n"), &out); err != nil {
		t.Fatalf("ServeStdio error: %v", err)
	}

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 13 { // 14 requests minus 1 notification
		t.Fatalf("expected 13 JSON-RPC responses, got %d:\n%s", len(lines), out.String())
	}

	// Verify tools/list exposes all 10 guarded MCP tools with full MCP 2026 annotations
	var rawListResp struct {
		Result struct {
			Tools []struct {
				Name        string         `json:"name"`
				Annotations map[string]any `json:"annotations"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(lines[1]), &rawListResp); err != nil {
		t.Fatalf("unmarshal tools/list response: %v", err)
	}
	if len(rawListResp.Result.Tools) != 10 {
		t.Fatalf("expected 10 MCP tools, got %d", len(rawListResp.Result.Tools))
	}
	toolSet := map[string]bool{}
	for _, td := range rawListResp.Result.Tools {
		toolSet[td.Name] = true
		if td.Annotations == nil {
			t.Fatalf("tool %q missing annotations", td.Name)
		}
		if title, ok := td.Annotations["title"].(string); !ok || strings.TrimSpace(title) == "" {
			t.Fatalf("tool %q missing non-empty annotations.title: %+v", td.Name, td.Annotations)
		}
		for _, hint := range []string{"readOnlyHint", "destructiveHint", "idempotentHint", "openWorldHint"} {
			v, exists := td.Annotations[hint]
			if !exists {
				t.Fatalf("tool %q missing annotations.%s", td.Name, hint)
			}
			if _, isBool := v.(bool); !isBool {
				t.Fatalf("tool %q annotations.%s must be bool, got %T (%v)", td.Name, hint, v, v)
			}
		}
	}
	for _, required := range []string{
		"estimate_media_cost", "list_media_models", "generate_media", "get_media_job",
		"get_budget_status", "search_cached_assets", "submit_media_batch",
		"get_batch_status", "list_provider_telemetry", "list_vault_assets",
	} {
		if !toolSet[required] {
			t.Fatalf("missing expected MCP tool %q", required)
		}
	}

	// Verify id=4 (missing max_cost_usd on generate_media) returned isError=true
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

	// Verify id=10 (submit_media_batch without max_cost_usd) returned isError=true
	var batchGuardResp struct {
		Result struct {
			IsError bool `json:"isError"`
		} `json:"result"`
	}
	_ = json.Unmarshal([]byte(lines[9]), &batchGuardResp)
	if !batchGuardResp.Result.IsError {
		t.Fatalf("expected submit_media_batch without max_cost_usd to return isError=true")
	}

	// Verify id=11 (submit_media_batch with shot-manifest.json) succeeded & resolved URIs
	var batchResp struct {
		Result struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
			IsError bool `json:"isError"`
		} `json:"result"`
	}
	_ = json.Unmarshal([]byte(lines[10]), &batchResp)
	if batchResp.Result.IsError || len(batchResp.Result.Content) == 0 {
		t.Fatalf("submit_media_batch failed: %s", lines[10])
	}
	var batch media.Batch
	if err := json.Unmarshal([]byte(batchResp.Result.Content[0].Text), &batch); err != nil {
		t.Fatalf("decode batch json: %v", err)
	}
	if batch.Status != media.BatchStatusCompleted || batch.Total != 2 || batch.ResolvedManifest == nil {
		t.Fatalf("unexpected batch result: %+v", batch)
	}

	// Now call get_batch_status AND get_media_job via ServeStdio to cover all 10 tools end-to-end!
	var out2 bytes.Buffer
	followUps := []string{
		`{"jsonrpc":"2.0","id":14,"method":"tools/call","params":{"name":"get_batch_status","arguments":{"batch_id":"` + batch.ID + `","include_manifest":true}}}`,
		`{"jsonrpc":"2.0","id":15,"method":"tools/call","params":{"name":"get_media_job","arguments":{"job_id":"` + job.ID + `"}}}`,
	}
	if err := srv.ServeStdio(context.Background(), strings.NewReader(strings.Join(followUps, "\n")+"\n"), &out2); err != nil {
		t.Fatalf("follow-up ServeStdio error: %v", err)
	}
	if !strings.Contains(out2.String(), batch.ID) || !strings.Contains(out2.String(), job.ID) {
		t.Fatalf("expected get_batch_status and get_media_job outputs, got:\n%s", out2.String())
	}

	// Verify id=12 list_provider_telemetry returned seedance stats
	var telResp struct {
		Result struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
			IsError bool `json:"isError"`
		} `json:"result"`
	}
	_ = json.Unmarshal([]byte(lines[11]), &telResp)
	if telResp.Result.IsError || len(telResp.Result.Content) == 0 ||
		!strings.Contains(telResp.Result.Content[0].Text, `"provider": "seedance"`) ||
		!strings.Contains(telResp.Result.Content[0].Text, `"success_rate_pct"`) {
		t.Fatalf("unexpected list_provider_telemetry output: %s", lines[11])
	}

	// Verify id=13 list_vault_assets returned uploaded asset_<sha256>
	var vaultResp struct {
		Result struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
			IsError bool `json:"isError"`
		} `json:"result"`
	}
	_ = json.Unmarshal([]byte(lines[12]), &vaultResp)
	if vaultResp.Result.IsError || len(vaultResp.Result.Content) == 0 ||
		!strings.Contains(vaultResp.Result.Content[0].Text, `"asset_`) ||
		!strings.Contains(vaultResp.Result.Content[0].Text, `"source": "upload"`) {
		t.Fatalf("unexpected list_vault_assets output: %s", lines[12])
	}

	// Verify lifecycle metadata, license_tier & 2027-01-02 models via MCP tools (sora-2 deprecation, ltx-2.5, happywan)
	var out3 bytes.Buffer
	lifecycleReqs := []string{
		`{"jsonrpc":"2.0","id":16,"method":"tools/call","params":{"name":"estimate_media_cost","arguments":{"model":"sora-2","duration_sec":4,"compare":true}}}`,
		`{"jsonrpc":"2.0","id":17,"method":"tools/call","params":{"name":"estimate_media_cost","arguments":{"model":"magi-2.5","duration_sec":5,"resolution":"1080p","audio":true}}}`,
		`{"jsonrpc":"2.0","id":18,"method":"tools/call","params":{"name":"list_media_models","arguments":{"modality":"video","status":"deprecated"}}}`,
		`{"jsonrpc":"2.0","id":19,"method":"tools/call","params":{"name":"list_media_models","arguments":{"modality":"video","status":"active"}}}`,
		`{"jsonrpc":"2.0","id":20,"method":"tools/call","params":{"name":"estimate_media_cost","arguments":{"model":"wan-4.0","duration_sec":45,"resolution":"1080p","audio":true}}}`,
		`{"jsonrpc":"2.0","id":21,"method":"tools/call","params":{"name":"estimate_media_cost","arguments":{"model":"ltx-2.5-fast","duration_sec":10,"resolution":"1440p","audio":true}}}`,
		`{"jsonrpc":"2.0","id":22,"method":"tools/call","params":{"name":"list_media_models","arguments":{"modality":"video","license_tier":"open-weights-community"}}}`,
	}
	if err := srv.ServeStdio(context.Background(), strings.NewReader(strings.Join(lifecycleReqs, "\n")+"\n"), &out3); err != nil {
		t.Fatalf("lifecycle ServeStdio error: %v", err)
	}
	lcLines := strings.Split(strings.TrimSpace(out3.String()), "\n")
	if len(lcLines) != 7 {
		t.Fatalf("expected 7 lifecycle responses, got %d", len(lcLines))
	}
	decodeText := func(line string) string {
		var r struct {
			Result struct {
				Content []struct {
					Text string `json:"text"`
				} `json:"content"`
				IsError bool `json:"isError"`
			} `json:"result"`
		}
		if err := json.Unmarshal([]byte(line), &r); err != nil || r.Result.IsError || len(r.Result.Content) == 0 {
			t.Fatalf("unexpected MCP response: %s", line)
		}
		return r.Result.Content[0].Text
	}
	soraText := decodeText(lcLines[0])
	if !strings.Contains(soraText, `"status": "deprecated"`) || !strings.Contains(soraText, `2026-09-24`) || !strings.Contains(soraText, `seedance-2.6`) {
		t.Fatalf("expected sora-2 deprecation warning in MCP estimate: %s", soraText)
	}
	magiText := decodeText(lcLines[1])
	if !strings.Contains(magiText, `"model": "magi-2.5"`) || !strings.Contains(magiText, `"status": "active"`) || !strings.Contains(magiText, `"license_tier": "commercial-api"`) {
		t.Fatalf("expected magi-2.5 estimate with license_tier in MCP: %s", magiText)
	}
	depListText := decodeText(lcLines[2])
	if !strings.Contains(depListText, `"sora-2"`) || !strings.Contains(depListText, `"deprecated"`) {
		t.Fatalf("expected deprecated filter in list_media_models: %s", depListText)
	}
	actListText := decodeText(lcLines[3])
	if !strings.Contains(actListText, `"wan3.0-video"`) || !strings.Contains(actListText, `"muse-video-2"`) || !strings.Contains(actListText, `"magi-2.5"`) || !strings.Contains(actListText, `"happywan"`) || !strings.Contains(actListText, `"ltx-2.5-fast"`) || !strings.Contains(actListText, `"ltx-2.5-pro"`) || !strings.Contains(actListText, `"comfyui/ltx-2.5"`) {
		t.Fatalf("expected 2027-01-02 active models including happywan & ltx-2.5 in list_media_models: %s", actListText)
	}
	hwText := decodeText(lcLines[4])
	if !strings.Contains(hwText, `"model": "happywan"`) || !strings.Contains(hwText, `4.8938`) || !strings.Contains(hwText, `"license_tier": "commercial-api"`) {
		t.Fatalf("expected happywan 45s estimate in MCP: %s", hwText)
	}
	ltxText := decodeText(lcLines[5])
	if !strings.Contains(ltxText, `"model": "ltx-2.5-fast"`) || !strings.Contains(ltxText, `0.66`) || !strings.Contains(ltxText, `"license_tier": "open-weights-community"`) {
		t.Fatalf("expected ltx-2.5-fast 1440p estimate with license_tier in MCP: %s", ltxText)
	}
	commListText := decodeText(lcLines[6])
	if !strings.Contains(commListText, `"ltx-2.5-fast"`) || !strings.Contains(commListText, `"ltx-2.5-pro"`) || !strings.Contains(commListText, `"comfyui/ltx-2.5"`) || strings.Contains(commListText, `"happywan"`) {
		t.Fatalf("expected open-weights-community filter in list_media_models: %s", commListText)
	}
}
