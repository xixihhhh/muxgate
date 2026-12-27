package server

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/xixihhhh/muxgate/internal/catalog"
	"github.com/xixihhhh/muxgate/internal/config"
	"github.com/xixihhhh/muxgate/internal/engine"
	"github.com/xixihhhh/muxgate/internal/media"
	"github.com/xixihhhh/muxgate/internal/provider"
	"github.com/xixihhhh/muxgate/internal/store"
	"github.com/xixihhhh/muxgate/internal/vault"
	"github.com/xixihhhh/muxgate/internal/vcr"
	"github.com/xixihhhh/muxgate/internal/webhook"
)

func newTestServerWithConfig(t *testing.T, mode media.Mode, mutate func(*config.Config)) (*httptest.Server, *engine.Engine) {
	t.Helper()
	eng := newHTTPTestEngine(t, mode, mutate)
	return httptest.NewServer(New(eng).Handler()), eng
}

func newHTTPTestEngine(t *testing.T, mode media.Mode, mutate func(*config.Config)) *engine.Engine {
	t.Helper()
	dir := t.TempDir()
	cfg := config.Default()
	cfg.Mode = mode
	cfg.DataDir = dir
	cfg.Storage.AssetsDir = filepath.Join(dir, "assets")
	cfg.VCR.Dir = filepath.Join(dir, "cassettes")
	cfg.Webhook.BaseBackoffMS = 5
	if mutate != nil {
		mutate(cfg)
	}
	cat, _ := catalog.LoadDefault()
	st, err := store.Open(cfg.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	v, _ := vault.New(cfg.Storage.AssetsDir, "", cfg.Storage.S3)
	rec, _ := vcr.NewRecorder(cfg.VCR.Dir, true)
	reg := provider.NewRegistry(cfg, nil)
	return engine.New(cfg, cat, st, v, rec, reg)
}

func TestOpenAPISpecServedAndInSync(t *testing.T) {
	docsBytes, err := os.ReadFile(filepath.Join("..", "..", "docs", "openapi.yaml"))
	if err != nil {
		t.Fatalf("read docs/openapi.yaml: %v", err)
	}
	if !bytes.Equal(docsBytes, openapiYAML) {
		t.Fatalf("internal/server/openapi.yaml is out of sync with docs/openapi.yaml")
	}

	ts, _ := newTestServerWithConfig(t, media.ModeDryRun, nil)
	defer ts.Close()

	resp, err := http.Get(ts.URL + "/openapi.yaml")
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("GET /openapi.yaml failed: %v %d", err, resp.StatusCode)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.Contains(string(body), "openapi: 3.1.0") || !strings.Contains(string(body), "/v1/media/batches/from-manifest") {
		t.Fatalf("unexpected openapi.yaml body")
	}
}

func TestV2EndpointsBatchesProjectsAssetsWebhooksSSETelemetry(t *testing.T) {
	whSecret := "whsec_server_e2e"
	whCh := make(chan string, 4)
	whSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		if !webhook.VerifySignature(whSecret, raw, r.Header.Get("X-MuxGate-Signature-256")) {
			http.Error(w, "bad sig", http.StatusUnauthorized)
			return
		}
		whCh <- r.Header.Get("X-MuxGate-Event")
		w.WriteHeader(http.StatusOK)
	}))
	defer whSrv.Close()

	ts, eng := newTestServerWithConfig(t, media.ModeDryRun, func(c *config.Config) {
		c.Server.APIKey = "mg_admin_key"
		c.Webhook.URL = whSrv.URL
		c.Webhook.Secret = whSecret
	})
	defer ts.Close()

	// 1. Auth guard: unauthenticated /v1/projects -> 401
	unauth, _ := http.Get(ts.URL + "/v1/projects")
	if unauth.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without Bearer token, got %d", unauth.StatusCode)
	}
	unauth.Body.Close()

	doReq := func(method, path string, headers map[string]string, body io.Reader) *http.Response {
		req, err := http.NewRequest(method, ts.URL+path, body)
		if err != nil {
			t.Fatal(err)
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}

	adminHdr := map[string]string{
		"Authorization": "Bearer mg_admin_key",
		"Content-Type":  "application/json",
	}

	// 2. Create project with its own API key & budget cap
	pResp := doReq(http.MethodPost, "/v1/projects", adminHdr, strings.NewReader(`{
		"id":"studio-tokyo",
		"name":"Tokyo Commercials",
		"daily_limit_usd":15.0,
		"monthly_limit_usd":200.0,
		"per_job_limit_usd":5.0,
		"api_key":"mg_proj_tokyo"
	}`))
	if pResp.StatusCode != http.StatusCreated {
		t.Fatalf("POST /v1/projects status=%d", pResp.StatusCode)
	}
	pResp.Body.Close()

	// Project key mismatch -> 403
	mismatch := doReq(http.MethodGet, "/v1/budget", map[string]string{
		"Authorization":     "Bearer mg_proj_tokyo",
		"X-MuxGate-Project": "other-project",
	}, nil)
	if mismatch.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 on project key mismatch, got %d", mismatch.StatusCode)
	}
	mismatch.Body.Close()

	// 3. Connect SSE /v1/events with project key
	sseReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/v1/events", nil)
	sseReq.Header.Set("Authorization", "Bearer mg_proj_tokyo")
	sseResp, err := http.DefaultClient.Do(sseReq)
	if err != nil || sseResp.StatusCode != 200 {
		t.Fatalf("GET /v1/events failed: %v %d", err, sseResp.StatusCode)
	}
	defer sseResp.Body.Close()

	sseEvents := make(chan string, 16)
	go func() {
		sc := bufio.NewScanner(sseResp.Body)
		for sc.Scan() {
			line := sc.Text()
			if strings.HasPrefix(line, "event: ") {
				sseEvents <- strings.TrimPrefix(line, "event: ")
			}
		}
	}()

	select {
	case ev := <-sseEvents:
		if ev != "connected" {
			t.Fatalf("expected initial connected SSE event, got %q", ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for SSE connected event")
	}

	// 4. Upload asset via multipart/form-data AND base64 JSON -> verify SHA-256 dedup
	imgBytes, _, _ := media.GenerateSyntheticMedia(media.ModalityImage, "ref-upload", "gpt-image-1", "ref")
	var mpBuf bytes.Buffer
	mw := multipart.NewWriter(&mpBuf)
	fw, _ := mw.CreateFormFile("file", "product.png")
	_, _ = fw.Write(imgBytes)
	_ = mw.WriteField("prompt", "product reference")
	mw.Close()

	up1 := doReq(http.MethodPost, "/v1/assets/upload", map[string]string{
		"Authorization": "Bearer mg_proj_tokyo",
		"Content-Type":  mw.FormDataContentType(),
	}, &mpBuf)
	var upRes1 struct {
		ID           string `json:"id"`
		SHA256       string `json:"sha256"`
		URL          string `json:"url"`
		Deduplicated bool   `json:"deduplicated"`
	}
	_ = json.NewDecoder(up1.Body).Decode(&upRes1)
	up1.Body.Close()
	if up1.StatusCode != http.StatusCreated || !strings.HasPrefix(upRes1.ID, "asset_") || upRes1.Deduplicated {
		t.Fatalf("multipart upload unexpected: status=%d res=%+v", up1.StatusCode, upRes1)
	}

	b64Body, _ := json.Marshal(map[string]any{
		"data_base64":  base64.StdEncoding.EncodeToString(imgBytes),
		"content_type": "image/png",
		"filename":     "dup.png",
	})
	up2 := doReq(http.MethodPost, "/v1/assets/upload", map[string]string{
		"Authorization": "Bearer mg_proj_tokyo",
		"Content-Type":  "application/json",
	}, bytes.NewReader(b64Body))
	var upRes2 struct {
		ID           string `json:"id"`
		Deduplicated bool   `json:"deduplicated"`
	}
	_ = json.NewDecoder(up2.Body).Decode(&upRes2)
	up2.Body.Close()
	if up2.StatusCode != http.StatusOK || !upRes2.Deduplicated || upRes2.ID != upRes1.ID {
		t.Fatalf("base64 dedup upload unexpected: status=%d res=%+v", up2.StatusCode, upRes2)
	}

	// Serve uploaded asset
	getAsset := doReq(http.MethodGet, upRes1.URL, nil, nil)
	if getAsset.StatusCode != 200 || getAsset.Header.Get("Content-Type") != "image/png" {
		t.Fatalf("GET %s unexpected: status=%d ct=%s", upRes1.URL, getAsset.StatusCode, getAsset.Header.Get("Content-Type"))
	}
	getAsset.Body.Close()

	// 5. Submit shot-manifest.json batch directly (raw manifest with query params!)
	rawManifest := `{
		"schema_version": "1.0",
		"source_tool": "dramake",
		"title": "EP01 Teaser",
		"fps": 30,
		"aspect_ratio": "16:9",
		"tracks": [{"id": "v1", "kind": "video", "name": "V1"}],
		"shots": [
			{"id": "s1", "title": "Intro", "source_uri": "", "source_in_s": 0, "source_out_s": 5, "timeline_in_s": 0, "timeline_out_s": 5, "speed": 1, "transition_in": "cut", "transition_out": "cut", "prompt": "Neon rain cyberpunk street", "hook": null, "score": null, "subtitles": []},
			{"id": "s2", "title": "Loop", "source_uri": "", "source_in_s": 0, "source_out_s": 5, "timeline_in_s": 5, "timeline_out_s": 10, "speed": 1, "transition_in": "cut", "transition_out": "cut", "prompt": "Neon rain cyberpunk street", "hook": null, "score": null, "subtitles": []}
		]
	}`
	bResp := doReq(http.MethodPost, "/v1/media/batches/from-manifest?model=seedance-2.5&resolution=1080p&audio=true&concurrency=2&max_cost_usd=5&wait=true", map[string]string{
		"Authorization": "Bearer mg_proj_tokyo",
		"Content-Type":  "application/json",
	}, strings.NewReader(rawManifest))
	var batch media.Batch
	_ = json.NewDecoder(bResp.Body).Decode(&batch)
	bResp.Body.Close()
	if bResp.StatusCode != 200 || batch.Status != media.BatchStatusCompleted || batch.Cached != 1 || batch.ProjectID != "studio-tokyo" {
		t.Fatalf("manifest batch unexpected: status=%d batch=%+v", bResp.StatusCode, batch)
	}

	// Export resolved manifest
	mResp := doReq(http.MethodGet, "/v1/media/batches/"+batch.ID+"/manifest", map[string]string{
		"Authorization": "Bearer mg_proj_tokyo",
	}, nil)
	var resolved media.ShotManifest
	_ = json.NewDecoder(mResp.Body).Decode(&resolved)
	mResp.Body.Close()
	if mResp.StatusCode != 200 || len(resolved.Shots) != 2 || !strings.HasPrefix(resolved.Shots[0].SourceURI, "/assets/") {
		t.Fatalf("resolved manifest unexpected: status=%d m=%+v", mResp.StatusCode, resolved)
	}

	// 6. Wait for async webhooks & verify /v1/webhooks/deliveries
	eng.Webhooks().Wait()
	select {
	case ev := <-whCh:
		if !strings.HasPrefix(ev, "media.") {
			t.Fatalf("unexpected webhook event %q", ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("expected verified HMAC webhook delivery")
	}

	dResp := doReq(http.MethodGet, "/v1/webhooks/deliveries", adminHdr, nil)
	var dList struct {
		Total int                     `json:"total"`
		Data  []media.WebhookDelivery `json:"data"`
	}
	_ = json.NewDecoder(dResp.Body).Decode(&dList)
	dResp.Body.Close()
	if dResp.StatusCode != 200 || dList.Total == 0 || dList.Data[0].Status != "delivered" || !dList.Data[0].Signed {
		t.Fatalf("unexpected webhook deliveries: %+v", dList)
	}

	// 7. Provider stats telemetry
	psResp := doReq(http.MethodGet, "/v1/providers/stats", adminHdr, nil)
	var psBody struct {
		Summary map[string]any        `json:"summary"`
		Data    []media.ProviderStats `json:"data"`
	}
	_ = json.NewDecoder(psResp.Body).Decode(&psBody)
	psResp.Body.Close()
	if psResp.StatusCode != 200 || len(psBody.Data) == 0 {
		t.Fatalf("provider stats failed: %d", psResp.StatusCode)
	}

	// 8. Delete uploaded asset -> verify 404 after delete
	delResp := doReq(http.MethodDelete, "/v1/assets/"+upRes1.ID, adminHdr, nil)
	if delResp.StatusCode != 200 {
		t.Fatalf("DELETE asset failed: %d", delResp.StatusCode)
	}
	delResp.Body.Close()

	afterDel := doReq(http.MethodGet, upRes1.URL, nil, nil)
	if afterDel.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 after delete, got %d", afterDel.StatusCode)
	}
	afterDel.Body.Close()

	// 9. List projects shows both default and studio-tokyo with isolated savings
	lpResp := doReq(http.MethodGet, "/v1/projects", adminHdr, nil)
	var lpList struct {
		Total int                    `json:"total"`
		Data  []media.ProjectSummary `json:"data"`
	}
	_ = json.NewDecoder(lpResp.Body).Decode(&lpList)
	lpResp.Body.Close()
	if lpResp.StatusCode != 200 || lpList.Total < 2 {
		t.Fatalf("expected >=2 projects, got %+v", lpList)
	}
}
