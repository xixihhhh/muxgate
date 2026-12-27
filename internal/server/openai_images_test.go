package server

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/xixihhhh/muxgate/internal/config"
	"github.com/xixihhhh/muxgate/internal/media"
)

type openAIImageHTTPResp struct {
	Created   int64              `json:"created"`
	Data      []openAIImageDatum `json:"data"`
	JobID     string             `json:"job_id"`
	ProjectID string             `json:"project_id"`
	Model     string             `json:"model"`
	Provider  string             `json:"provider"`
	CacheHit  bool               `json:"cache_hit"`
	CostUSD   float64            `json:"cost_usd"`
	SavedUSD  float64            `json:"saved_usd"`
}

type openAIErrorHTTPResp struct {
	Error struct {
		Message string `json:"message"`
		Type    string `json:"type"`
		Param   any    `json:"param"`
		Code    string `json:"code"`
	} `json:"error"`
}

func TestParseImageSize(t *testing.T) {
	validCases := []struct {
		raw        string
		wantNorm   string
		wantW      int
		wantH      int
		wantAspect string
	}{
		{"", "", 0, 0, ""},
		{"auto", "", 0, 0, ""},
		{"  AUTO  ", "", 0, 0, ""},
		{"1024x1024", "1024x1024", 1024, 1024, "1:1"},
		{"1024X1024", "1024x1024", 1024, 1024, "1:1"},
		{"1792x1024", "1792x1024", 1792, 1024, "7:4"},
		{"1024x1792", "1024x1792", 1024, 1792, "4:7"},
		{"1536x1024", "1536x1024", 1536, 1024, "3:2"},
		{"512x512", "512x512", 512, 512, "1:1"},
		{"256x256", "256x256", 256, 256, "1:1"},
		{"1080p", "1080p", 1920, 1080, "16:9"},
		{"720p", "720p", 1280, 720, "16:9"},
		{"2k", "2k", 2048, 2048, "1:1"},
		{"4k", "4k", 4096, 4096, "1:1"},
	}
	for _, tc := range validCases {
		norm, w, h, aspect, err := parseImageSize(tc.raw)
		if err != nil {
			t.Errorf("parseImageSize(%q) unexpected error: %v", tc.raw, err)
			continue
		}
		if norm != tc.wantNorm || w != tc.wantW || h != tc.wantH || aspect != tc.wantAspect {
			t.Errorf("parseImageSize(%q) = (%q, %d, %d, %q), want (%q, %d, %d, %q)",
				tc.raw, norm, w, h, aspect, tc.wantNorm, tc.wantW, tc.wantH, tc.wantAspect)
		}
	}

	invalidCases := []string{
		"invalid",
		"1024",
		"1024x",
		"x1024",
		"0x1024",
		"-512x512",
		"32x32",
		"99999x1024",
		"1024xabc",
		"1024x1024x1024",
	}
	for _, raw := range invalidCases {
		if _, _, _, _, err := parseImageSize(raw); err == nil {
			t.Errorf("parseImageSize(%q) expected error, got nil", raw)
		}
	}
}

func TestOpenAIImagesURLAndB64AndCacheAndVault(t *testing.T) {
	ts, eng := newTestServerWithConfig(t, media.ModeDryRun, nil)
	defer ts.Close()

	postImg := func(payload string, hdrs map[string]string) (*http.Response, []byte) {
		req, err := http.NewRequest(http.MethodPost, ts.URL+"/v1/images/generations", strings.NewReader(payload))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		for k, v := range hdrs {
			req.Header.Set(k, v)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		return resp, raw
	}

	// 1. First request (response_format=url default) -> Cache MISS, absolute URL, valid PNG in Vault
	prompt := "Minimalist brushed titanium espresso machine on obsidian plinth"
	r1, b1 := postImg(`{"model":"gpt-image-1","prompt":"`+prompt+`","size":"1024x1024","quality":"hd","style":"natural"}`, nil)
	if r1.StatusCode != http.StatusOK {
		t.Fatalf("req1 status=%d body=%s", r1.StatusCode, string(b1))
	}
	if r1.Header.Get("X-MuxGate-Cache") != "MISS" {
		t.Fatalf("expected X-MuxGate-Cache=MISS, got %q", r1.Header.Get("X-MuxGate-Cache"))
	}
	if r1.Header.Get("X-MuxGate-Job-Id") == "" || r1.Header.Get("X-MuxGate-Cost-USD") != "0.0000" {
		t.Fatalf("missing telemetry headers: job=%q cost=%q", r1.Header.Get("X-MuxGate-Job-Id"), r1.Header.Get("X-MuxGate-Cost-USD"))
	}

	var p1 openAIImageHTTPResp
	if err := json.Unmarshal(b1, &p1); err != nil {
		t.Fatalf("decode req1: %v", err)
	}
	if p1.Created <= 0 || len(p1.Data) != 1 || p1.CacheHit {
		t.Fatalf("unexpected req1 body: %+v", p1)
	}
	if !strings.HasPrefix(p1.Data[0].URL, ts.URL+"/assets/") || p1.Data[0].B64JSON != "" || p1.Data[0].RevisedPrompt != prompt {
		t.Fatalf("unexpected req1 datum: %+v", p1.Data[0])
	}

	// Fetch vaulted image bytes via returned URL and verify valid PNG
	imgGet, err := http.Get(p1.Data[0].URL)
	if err != nil {
		t.Fatalf("GET %s: %v", p1.Data[0].URL, err)
	}
	vaultPNG, _ := io.ReadAll(imgGet.Body)
	imgGet.Body.Close()
	if imgGet.StatusCode != http.StatusOK || imgGet.Header.Get("Content-Type") != "image/png" {
		t.Fatalf("GET vault asset unexpected: status=%d ct=%s", imgGet.StatusCode, imgGet.Header.Get("Content-Type"))
	}
	if _, err := png.Decode(bytes.NewReader(vaultPNG)); err != nil {
		t.Fatalf("vault asset is not valid PNG: %v", err)
	}
	if _, ok := eng.Store().GetAsset(p1.Data[0].AssetID); !ok {
		t.Fatalf("expected asset %s indexed in store", p1.Data[0].AssetID)
	}

	// 2. Identical request with response_format=url -> Cache HIT
	r2, b2 := postImg(`{"model":"gpt-image-1","prompt":"`+prompt+`","size":"1024X1024","quality":"hd","style":"natural","response_format":"url"}`, nil)
	if r2.StatusCode != http.StatusOK || r2.Header.Get("X-MuxGate-Cache") != "HIT" {
		t.Fatalf("req2 expected 200 HIT, got status=%d cache=%q body=%s", r2.StatusCode, r2.Header.Get("X-MuxGate-Cache"), string(b2))
	}
	var p2 openAIImageHTTPResp
	_ = json.Unmarshal(b2, &p2)
	if !p2.CacheHit || p2.SavedUSD != 0.042 || p2.Data[0].AssetID != p1.Data[0].AssetID {
		t.Fatalf("unexpected req2 cache hit payload: %+v", p2)
	}

	// 3. Same semantic request but response_format=b64_json -> STILL Cache HIT using vaulted PNG bytes!
	r3, b3 := postImg(`{"model":"dall-e-3","prompt":"`+prompt+`","size":"1024x1024","quality":"hd","style":"natural","response_format":"b64_json"}`, nil)
	if r3.StatusCode != http.StatusOK || r3.Header.Get("X-MuxGate-Cache") != "HIT" {
		t.Fatalf("req3 (b64_json alias hit) expected 200 HIT, got status=%d cache=%q body=%s", r3.StatusCode, r3.Header.Get("X-MuxGate-Cache"), string(b3))
	}
	var p3 openAIImageHTTPResp
	_ = json.Unmarshal(b3, &p3)
	if len(p3.Data) != 1 || p3.Data[0].URL != "" || p3.Data[0].B64JSON == "" {
		t.Fatalf("expected b64_json without url, got %+v", p3.Data)
	}
	decoded, err := base64.StdEncoding.DecodeString(p3.Data[0].B64JSON)
	if err != nil {
		t.Fatalf("decode b64_json: %v", err)
	}
	if !bytes.Equal(decoded, vaultPNG) {
		t.Fatalf("decoded b64_json bytes do not match vaulted PNG bytes")
	}
	if _, err := png.Decode(bytes.NewReader(decoded)); err != nil {
		t.Fatalf("decoded b64_json is not valid PNG: %v", err)
	}

	// 4. Changing quality ("standard" vs "hd") produces a distinct cache key (MISS)
	r4, b4 := postImg(`{"model":"gpt-image-1","prompt":"`+prompt+`","size":"1024x1024","quality":"standard","style":"natural","response_format":"b64_json"}`, nil)
	if r4.StatusCode != http.StatusOK || r4.Header.Get("X-MuxGate-Cache") != "MISS" {
		t.Fatalf("req4 expected MISS when quality changes, got status=%d cache=%q body=%s", r4.StatusCode, r4.Header.Get("X-MuxGate-Cache"), string(b4))
	}
	var p4 openAIImageHTTPResp
	_ = json.Unmarshal(b4, &p4)
	if p4.Data[0].SHA256 == p1.Data[0].SHA256 {
		t.Fatalf("expected distinct PNG SHA-256 for different quality")
	}

	// 5. cache="only" on uncached prompt returns 404 OpenAI error
	r5, b5 := postImg(`{"model":"gpt-image-1","prompt":"never generated before","cache":"only"}`, nil)
	if r5.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 for cache=only miss, got %d body=%s", r5.StatusCode, string(b5))
	}
	var err5 openAIErrorHTTPResp
	_ = json.Unmarshal(b5, &err5)
	if err5.Error.Code != "cache_miss" || err5.Error.Type != "not_found_error" {
		t.Fatalf("unexpected 404 OpenAI error: %+v", err5)
	}
}

func TestOpenAIImagesMultiNAndCacheAndLiveMock(t *testing.T) {
	// Dry-run n=3 with 1792x1024
	tsDry, _ := newTestServerWithConfig(t, media.ModeDryRun, nil)
	defer tsDry.Close()

	bodyN3 := `{"model":"gpt-image-1","prompt":"cyberpunk glass conservatory","size":"1792x1024","n":3,"response_format":"url"}`
	r1, err := http.Post(tsDry.URL+"/v1/images/generations", "application/json", strings.NewReader(bodyN3))
	if err != nil {
		t.Fatal(err)
	}
	var p1 openAIImageHTTPResp
	_ = json.NewDecoder(r1.Body).Decode(&p1)
	r1.Body.Close()

	if r1.StatusCode != http.StatusOK || r1.Header.Get("X-MuxGate-Cache") != "MISS" || len(p1.Data) != 3 {
		t.Fatalf("n=3 MISS unexpected: status=%d cache=%q len=%d", r1.StatusCode, r1.Header.Get("X-MuxGate-Cache"), len(p1.Data))
	}
	seenSHA := map[string]bool{}
	for i, d := range p1.Data {
		if d.SHA256 == "" || seenSHA[d.SHA256] {
			t.Fatalf("item %d expected unique SHA256, got %q (seen=%v)", i, d.SHA256, seenSHA)
		}
		seenSHA[d.SHA256] = true
		g, err := http.Get(d.URL)
		if err != nil || g.StatusCode != 200 {
			t.Fatalf("GET item %d URL %s failed: %v %d", i, d.URL, err, g.StatusCode)
		}
		raw, _ := io.ReadAll(g.Body)
		g.Body.Close()
		if _, err := png.Decode(bytes.NewReader(raw)); err != nil {
			t.Fatalf("item %d invalid PNG: %v", i, err)
		}
	}

	// Repeat with response_format=b64_json -> Cache HIT with all 3 valid distinct PNGs & saved_usd = 3 * 0.042 * 1.5 = 0.189
	bodyN3B64 := `{"model":"gpt-image-1","prompt":"cyberpunk glass conservatory","size":"1792x1024","n":3,"response_format":"b64_json"}`
	r2, err := http.Post(tsDry.URL+"/v1/images/generations", "application/json", strings.NewReader(bodyN3B64))
	if err != nil {
		t.Fatal(err)
	}
	var p2 openAIImageHTTPResp
	_ = json.NewDecoder(r2.Body).Decode(&p2)
	r2.Body.Close()

	if r2.StatusCode != http.StatusOK || r2.Header.Get("X-MuxGate-Cache") != "HIT" || len(p2.Data) != 3 || p2.SavedUSD != 0.189 {
		t.Fatalf("n=3 HIT unexpected: status=%d cache=%q len=%d saved=%.4f", r2.StatusCode, r2.Header.Get("X-MuxGate-Cache"), len(p2.Data), p2.SavedUSD)
	}
	for i, d := range p2.Data {
		raw, err := base64.StdEncoding.DecodeString(d.B64JSON)
		if err != nil {
			t.Fatalf("item %d base64 decode: %v", i, err)
		}
		if _, err := png.Decode(bytes.NewReader(raw)); err != nil {
			t.Fatalf("item %d b64 PNG decode: %v", i, err)
		}
		if d.SHA256 != p1.Data[i].SHA256 {
			t.Fatalf("item %d SHA mismatch between url MISS and b64 HIT: %s vs %s", i, d.SHA256, p1.Data[i].SHA256)
		}
	}

	// Live mode with built-in zero-key mock-image (n=2 -> $0.03 * 2 = $0.06 spent, then HIT saves $0.06)
	tsLive, _ := newTestServerWithConfig(t, media.ModeLive, nil)
	defer tsLive.Close()

	livePayload := `{"model":"mock-image","prompt":"architectural bronze lamp","size":"1024x1024","n":2,"response_format":"b64_json"}`
	lr1, err := http.Post(tsLive.URL+"/v1/images/generations", "application/json", strings.NewReader(livePayload))
	if err != nil {
		t.Fatal(err)
	}
	var lp1 openAIImageHTTPResp
	_ = json.NewDecoder(lr1.Body).Decode(&lp1)
	lr1.Body.Close()
	if lr1.StatusCode != http.StatusOK || lr1.Header.Get("X-MuxGate-Cache") != "MISS" || lr1.Header.Get("X-MuxGate-Cost-USD") != "0.0600" || len(lp1.Data) != 2 {
		t.Fatalf("live mock n=2 MISS unexpected: status=%d cache=%q cost=%q len=%d", lr1.StatusCode, lr1.Header.Get("X-MuxGate-Cache"), lr1.Header.Get("X-MuxGate-Cost-USD"), len(lp1.Data))
	}

	lr2, err := http.Post(tsLive.URL+"/v1/images/generations", "application/json", strings.NewReader(livePayload))
	if err != nil {
		t.Fatal(err)
	}
	var lp2 openAIImageHTTPResp
	_ = json.NewDecoder(lr2.Body).Decode(&lp2)
	lr2.Body.Close()
	if lr2.StatusCode != http.StatusOK || lr2.Header.Get("X-MuxGate-Cache") != "HIT" || lr2.Header.Get("X-MuxGate-Saved-USD") != "0.0600" || len(lp2.Data) != 2 {
		t.Fatalf("live mock n=2 HIT unexpected: status=%d cache=%q saved=%q len=%d", lr2.StatusCode, lr2.Header.Get("X-MuxGate-Cache"), lr2.Header.Get("X-MuxGate-Saved-USD"), len(lp2.Data))
	}
}

func TestOpenAIImagesProjectRoutingAndBudgetGuard402And429(t *testing.T) {
	t.Run("live_project_daily_budget_402_and_cache_hit_bypass", func(t *testing.T) {
		ts, eng := newTestServerWithConfig(t, media.ModeLive, nil)
		defer ts.Close()

		// Create project with $0.05 daily cap and its own Bearer key
		if _, err := eng.UpsertProject(media.Project{
			ID:              "proj-402",
			Name:            "Budget 402 Studio",
			DailyLimitUSD:   0.05,
			MonthlyLimitUSD: 1.00,
			PerJobLimitUSD:  0.05,
			APIKey:          "mg_proj_402",
		}); err != nil {
			t.Fatal(err)
		}

		do := func(payload string, auth string) (*http.Response, []byte) {
			req, _ := http.NewRequest(http.MethodPost, ts.URL+"/v1/images/generations", strings.NewReader(payload))
			req.Header.Set("Content-Type", "application/json")
			if auth != "" {
				req.Header.Set("Authorization", "Bearer "+auth)
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			raw, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			return resp, raw
		}

		// Request 1 ($0.03 <= $0.05) via Bearer project key -> 200 MISS
		r1, b1 := do(`{"model":"mock-image","prompt":"obsidian camera body"}`, "mg_proj_402")
		if r1.StatusCode != http.StatusOK || r1.Header.Get("X-MuxGate-Project") != "proj-402" || r1.Header.Get("X-MuxGate-Cache") != "MISS" {
			t.Fatalf("req1 unexpected: status=%d proj=%q cache=%q body=%s", r1.StatusCode, r1.Header.Get("X-MuxGate-Project"), r1.Header.Get("X-MuxGate-Cache"), string(b1))
		}

		// Request 2 (same prompt -> cache HIT at $0.00, succeeds even with only $0.02 remaining!)
		r2, b2 := do(`{"model":"mock-image","prompt":"obsidian camera body"}`, "mg_proj_402")
		if r2.StatusCode != http.StatusOK || r2.Header.Get("X-MuxGate-Cache") != "HIT" {
			t.Fatalf("req2 cache hit should succeed despite low remaining budget: status=%d body=%s", r2.StatusCode, string(b2))
		}

		// Request 3 (new prompt -> $0.03 > $0.02 remaining) -> 402 Payment Required with OpenAI error JSON
		r3, b3 := do(`{"model":"mock-image","prompt":"second uncached shot"}`, "mg_proj_402")
		if r3.StatusCode != http.StatusPaymentRequired {
			t.Fatalf("expected 402 Payment Required, got %d body=%s", r3.StatusCode, string(b3))
		}
		var errResp openAIErrorHTTPResp
		_ = json.Unmarshal(b3, &errResp)
		if errResp.Error.Type != "insufficient_quota" || errResp.Error.Code != "budget_exceeded" || errResp.Error.Message == "" {
			t.Fatalf("expected OpenAI insufficient_quota error, got %+v", errResp)
		}

		// Unauthorized attempt to target key-protected project via `user` fallback -> 401
		r4, b4 := do(`{"model":"mock-image","prompt":"unauthorized probe","user":"proj-402"}`, "")
		if r4.StatusCode != http.StatusUnauthorized {
			t.Fatalf("expected 401 when targeting key-protected project via user field without key, got %d body=%s", r4.StatusCode, string(b4))
		}
		var errAuth openAIErrorHTTPResp
		_ = json.Unmarshal(b4, &errAuth)
		if errAuth.Error.Type != "authentication_error" {
			t.Fatalf("expected authentication_error type, got %+v", errAuth)
		}
	})

	t.Run("dry_run_project_budget_429_and_user_fallback", func(t *testing.T) {
		ts, eng := newTestServerWithConfig(t, media.ModeDryRun, func(c *config.Config) {
			c.Budget.RejectHTTP429 = true
		})
		defer ts.Close()

		if _, err := eng.UpsertProject(media.Project{
			ID:              "proj-429",
			Name:            "Tight 429 Project",
			DailyLimitUSD:   0.02,
			MonthlyLimitUSD: 1.00,
			PerJobLimitUSD:  0.02,
		}); err != nil {
			t.Fatal(err)
		}

		// Target proj-429 via OpenAI `user` field fallback -> gpt-image-1 ($0.042 > $0.02) rejected with 429
		r1, err := http.Post(ts.URL+"/v1/images/generations", "application/json", strings.NewReader(`{"model":"gpt-image-1","prompt":"over budget via user","user":"proj-429"}`))
		if err != nil {
			t.Fatal(err)
		}
		b1, _ := io.ReadAll(r1.Body)
		r1.Body.Close()
		if r1.StatusCode != http.StatusTooManyRequests {
			t.Fatalf("expected 429 Too Many Requests, got %d body=%s", r1.StatusCode, string(b1))
		}
		var errResp openAIErrorHTTPResp
		_ = json.Unmarshal(b1, &errResp)
		if errResp.Error.Type != "insufficient_quota" || errResp.Error.Code != "budget_exceeded" {
			t.Fatalf("unexpected 429 OpenAI error JSON: %+v", errResp)
		}

		// Target via X-MuxGate-Project header with a cheaper project -> succeeds and attributes to header project
		req, _ := http.NewRequest(http.MethodPost, ts.URL+"/v1/images/generations", strings.NewReader(`{"model":"gpt-image-1","prompt":"within header project","user":"ignored-user"}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-MuxGate-Project", "header-studio")
		r2, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		r2.Body.Close()
		if r2.StatusCode != http.StatusOK || r2.Header.Get("X-MuxGate-Project") != "header-studio" {
			t.Fatalf("expected header-studio project precedence, got status=%d proj=%q", r2.StatusCode, r2.Header.Get("X-MuxGate-Project"))
		}
	})
}

func TestOpenAIImagesUpstreamAutoMirrorAndFailure502(t *testing.T) {
	realPNG, _, _ := media.GenerateSyntheticMedia(media.ModalityImage, "upstream-live-key", "gpt-image-1", "upstream")

	// Fake expiring vendor CDN server
	cdnSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(realPNG)
	}))

	var failUpstream atomic.Bool
	var upstreamHits atomic.Int32
	upstreamSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamHits.Add(1)
		if failUpstream.Load() {
			http.Error(w, `{"error":{"message":"upstream exploded"}}`, http.StatusInternalServerError)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"created": 1700000000,
			"data": []map[string]any{
				{"url": cdnSrv.URL + "/expiring-signed-link.png"},
			},
		})
	}))

	ts, _ := newTestServerWithConfig(t, media.ModeLive, func(c *config.Config) {
		c.Providers["openai"] = config.ProviderEntry{APIKey: "sk-live-test", BaseURL: upstreamSrv.URL}
		c.Routes.Image.FallbackModels = nil // Disable fallback so failure returns 502 cleanly
	})
	defer ts.Close()

	// 1. Live MISS downloads expiring CDN link into Vault and returns valid b64_json
	r1, err := http.Post(ts.URL+"/v1/images/generations", "application/json", strings.NewReader(`{"model":"gpt-image-1","prompt":"live mirrored image","size":"1024x1024","response_format":"b64_json"}`))
	if err != nil {
		t.Fatal(err)
	}
	var p1 openAIImageHTTPResp
	_ = json.NewDecoder(r1.Body).Decode(&p1)
	r1.Body.Close()
	if r1.StatusCode != http.StatusOK || r1.Header.Get("X-MuxGate-Cache") != "MISS" || len(p1.Data) != 1 {
		t.Fatalf("live upstream MISS failed: status=%d cache=%q body=%+v", r1.StatusCode, r1.Header.Get("X-MuxGate-Cache"), p1)
	}
	dec, err := base64.StdEncoding.DecodeString(p1.Data[0].B64JSON)
	if err != nil || !bytes.Equal(dec, realPNG) {
		t.Fatalf("mirrored b64_json mismatch: err=%v len=%d", err, len(dec))
	}

	// Shut down expiring vendor CDN completely -> cached HIT + Vault URL MUST still serve PNG!
	cdnSrv.Close()

	r2, err := http.Post(ts.URL+"/v1/images/generations", "application/json", strings.NewReader(`{"model":"gpt-image-1","prompt":"live mirrored image","size":"1024x1024","response_format":"url"}`))
	if err != nil {
		t.Fatal(err)
	}
	var p2 openAIImageHTTPResp
	_ = json.NewDecoder(r2.Body).Decode(&p2)
	r2.Body.Close()
	if r2.StatusCode != http.StatusOK || r2.Header.Get("X-MuxGate-Cache") != "HIT" || upstreamHits.Load() != 1 {
		t.Fatalf("expected cache HIT without calling upstream again: status=%d cache=%q hits=%d", r2.StatusCode, r2.Header.Get("X-MuxGate-Cache"), upstreamHits.Load())
	}
	vaultGet, err := http.Get(p2.Data[0].URL)
	if err != nil || vaultGet.StatusCode != http.StatusOK {
		t.Fatalf("vault URL should survive expired CDN: err=%v status=%d", err, vaultGet.StatusCode)
	}
	gotBytes, _ := io.ReadAll(vaultGet.Body)
	vaultGet.Body.Close()
	if !bytes.Equal(gotBytes, realPNG) {
		t.Fatalf("vault mirrored bytes mismatch")
	}

	// 2. Upstream failure -> 502 Bad Gateway with OpenAI error JSON
	failUpstream.Store(true)
	r3, err := http.Post(ts.URL+"/v1/images/generations", "application/json", strings.NewReader(`{"model":"gpt-image-1","prompt":"triggers upstream 500"}`))
	if err != nil {
		t.Fatal(err)
	}
	b3, _ := io.ReadAll(r3.Body)
	r3.Body.Close()
	upstreamSrv.Close()

	if r3.StatusCode != http.StatusBadGateway {
		t.Fatalf("expected 502 Bad Gateway on upstream error, got %d body=%s", r3.StatusCode, string(b3))
	}
	var err3 openAIErrorHTTPResp
	_ = json.Unmarshal(b3, &err3)
	if err3.Error.Type != "upstream_error" || err3.Error.Code != "generation_failed" || err3.Error.Message == "" {
		t.Fatalf("unexpected 502 OpenAI error: %+v", err3)
	}
}

func TestOpenAIImagesValidationErrors(t *testing.T) {
	ts, _ := newTestServerWithConfig(t, media.ModeDryRun, nil)
	defer ts.Close()

	cases := []struct {
		name     string
		body     string
		wantCode string
	}{
		{"malformed_json", `{not-valid-json`, "invalid_json"},
		{"empty_prompt", `{"model":"gpt-image-1","prompt":"   "}`, "missing_prompt"},
		{"n_zero", `{"model":"gpt-image-1","prompt":"ok","n":0}`, "invalid_n"},
		{"n_negative", `{"model":"gpt-image-1","prompt":"ok","n":-2}`, "invalid_n"},
		{"n_too_large", `{"model":"gpt-image-1","prompt":"ok","n":11}`, "invalid_n"},
		{"bad_response_format", `{"model":"gpt-image-1","prompt":"ok","response_format":"webp"}`, "invalid_response_format"},
		{"bad_size_text", `{"model":"gpt-image-1","prompt":"ok","size":"banana"}`, "invalid_size"},
		{"bad_size_zero", `{"model":"gpt-image-1","prompt":"ok","size":"0x1024"}`, "invalid_size"},
		{"bad_size_huge", `{"model":"gpt-image-1","prompt":"ok","size":"99999x1024"}`, "invalid_size"},
		{"bad_quality", `{"model":"gpt-image-1","prompt":"ok","quality":"ultra"}`, "invalid_quality"},
		{"bad_style", `{"model":"gpt-image-1","prompt":"ok","style":"anime"}`, "invalid_style"},
		{"bad_cache", `{"model":"gpt-image-1","prompt":"ok","cache":"forever"}`, "invalid_cache_policy"},
		{"negative_max_cost", `{"model":"gpt-image-1","prompt":"ok","max_cost_usd":-0.5}`, "invalid_max_cost_usd"},
		{"unknown_model", `{"model":"no-such-model","prompt":"ok"}`, "model_not_found"},
		{"wrong_modality_video", `{"model":"seedance-2.5","prompt":"ok"}`, "invalid_model"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp, err := http.Post(ts.URL+"/v1/images/generations", "application/json", strings.NewReader(tc.body))
			if err != nil {
				t.Fatal(err)
			}
			raw, _ := io.ReadAll(resp.Body)
			resp.Body.Close()

			if resp.StatusCode != http.StatusBadRequest {
				t.Fatalf("expected 400, got %d body=%s", resp.StatusCode, string(raw))
			}
			var er openAIErrorHTTPResp
			if err := json.Unmarshal(raw, &er); err != nil {
				t.Fatalf("decode error JSON: %v (raw=%s)", err, string(raw))
			}
			if er.Error.Type != "invalid_request_error" || er.Error.Code != tc.wantCode || er.Error.Message == "" {
				t.Fatalf("expected type=invalid_request_error code=%q, got %+v", tc.wantCode, er)
			}
		})
	}
}

func TestOpenAIImagesPrometheusMetrics(t *testing.T) {
	ts, _ := newTestServerWithConfig(t, media.ModeDryRun, nil)
	defer ts.Close()

	// 1. MISS
	r1, _ := http.Post(ts.URL+"/v1/images/generations", "application/json", strings.NewReader(`{"model":"gpt-image-1","prompt":"metrics test","size":"1024x1024"}`))
	r1.Body.Close()
	// 2. HIT
	r2, _ := http.Post(ts.URL+"/v1/images/generations", "application/json", strings.NewReader(`{"model":"gpt-image-1","prompt":"metrics test","size":"1024x1024","response_format":"b64_json"}`))
	r2.Body.Close()
	// 3. Validation error (400)
	r3, _ := http.Post(ts.URL+"/v1/images/generations", "application/json", strings.NewReader(`{"model":"gpt-image-1","prompt":""}`))
	r3.Body.Close()
	// 4. Budget rejection (402)
	r4, _ := http.Post(ts.URL+"/v1/images/generations", "application/json", strings.NewReader(`{"model":"gpt-image-1","prompt":"over budget","max_cost_usd":0.01}`))
	r4.Body.Close()

	mResp, err := http.Get(ts.URL + "/metrics")
	if err != nil || mResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /metrics failed: %v %d", err, mResp.StatusCode)
	}
	metricsRaw, _ := io.ReadAll(mResp.Body)
	mResp.Body.Close()
	metrics := string(metricsRaw)

	for _, expected := range []string{
		"muxgate_jobs_created_total 2",
		`muxgate_jobs_total{provider="openai",modality="image",status="succeeded"} 2`,
		`muxgate_cache_misses_total{modality="image"} 1`,
		`muxgate_cache_hits_total{modality="image"} 1`,
		"muxgate_saved_usd_total 0.0420",
		"muxgate_budget_rejections_total 1",
		"muxgate_dry_run_jobs_total 1",
		`muxgate_provider_requests_total{provider="openai"} 2`,
		`muxgate_openai_image_requests_total{outcome="miss"} 1`,
		`muxgate_openai_image_requests_total{outcome="hit"} 1`,
		`muxgate_openai_image_requests_total{outcome="error"} 2`,
	} {
		if !strings.Contains(metrics, expected) {
			t.Errorf("expected metric %q in /metrics output:\n%s", expected, metrics)
		}
	}
}

func TestOpenAIImagesConcurrentRace(t *testing.T) {
	ts, _ := newTestServerWithConfig(t, media.ModeDryRun, nil)
	defer ts.Close()

	const workers = 24
	var wg sync.WaitGroup
	errCh := make(chan error, workers)

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			// Mix shared prompts (concurrent cache + vault collisions) and unique prompts, url & b64_json, n=1 & n=2
			prompt := fmt.Sprintf("shared-prompt-%d", id%4)
			format := "url"
			if id%2 == 1 {
				format = "b64_json"
			}
			n := 1
			if id%3 == 0 {
				n = 2
			}
			payload := fmt.Sprintf(`{"model":"gpt-image-1","prompt":%q,"size":"512x512","n":%d,"response_format":%q,"user":"team-%d"}`, prompt, n, format, id%3)
			resp, err := http.Post(ts.URL+"/v1/images/generations", "application/json", strings.NewReader(payload))
			if err != nil {
				errCh <- fmt.Errorf("worker %d post: %w", id, err)
				return
			}
			raw, _ := io.ReadAll(resp.Body)
			resp.Body.Close()

			if resp.StatusCode != http.StatusOK {
				errCh <- fmt.Errorf("worker %d status=%d body=%s", id, resp.StatusCode, string(raw))
				return
			}
			cacheHdr := resp.Header.Get("X-MuxGate-Cache")
			if cacheHdr != "HIT" && cacheHdr != "MISS" {
				errCh <- fmt.Errorf("worker %d unexpected X-MuxGate-Cache=%q", id, cacheHdr)
				return
			}
			var parsed openAIImageHTTPResp
			if err := json.Unmarshal(raw, &parsed); err != nil {
				errCh <- fmt.Errorf("worker %d decode: %w", id, err)
				return
			}
			if len(parsed.Data) != n {
				errCh <- fmt.Errorf("worker %d expected %d images, got %d", id, n, len(parsed.Data))
				return
			}
			if format == "b64_json" {
				for j, item := range parsed.Data {
					dec, err := base64.StdEncoding.DecodeString(item.B64JSON)
					if err != nil {
						errCh <- fmt.Errorf("worker %d item %d b64: %w", id, j, err)
						return
					}
					if _, err := png.Decode(bytes.NewReader(dec)); err != nil {
						errCh <- fmt.Errorf("worker %d item %d png: %w", id, j, err)
						return
					}
				}
			} else {
				g, err := http.Get(parsed.Data[0].URL)
				if err != nil {
					errCh <- fmt.Errorf("worker %d get url: %w", id, err)
					return
				}
				g.Body.Close()
				if g.StatusCode != http.StatusOK {
					errCh <- fmt.Errorf("worker %d get url status=%d", id, g.StatusCode)
					return
				}
			}

			// Concurrent /metrics scrape while writes are in flight
			if id%4 == 0 {
				m, err := http.Get(ts.URL + "/metrics")
				if err != nil {
					errCh <- fmt.Errorf("worker %d metrics: %w", id, err)
					return
				}
				_, _ = io.Copy(io.Discard, m.Body)
				m.Body.Close()
			}
		}(i)
	}

	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Error(err)
	}
}
