package provider

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/xixihhhh/muxgate/internal/catalog"
	"github.com/xixihhhh/muxgate/internal/config"
	"github.com/xixihhhh/muxgate/internal/media"
)

func TestAllTenProviderAdapters(t *testing.T) {
	ctx := context.Background()

	t.Run("seedance", func(t *testing.T) {
		polls := 0
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer ark-key" {
				http.Error(w, "unauthorized", 401)
				return
			}
			if r.Method == http.MethodPost && r.URL.Path == "/api/v3/contents/generations/tasks" {
				_ = json.NewEncoder(w).Encode(map[string]any{"id": "cgt-123"})
				return
			}
			if r.Method == http.MethodGet && r.URL.Path == "/api/v3/contents/generations/tasks/cgt-123" {
				polls++
				if polls == 1 {
					_ = json.NewEncoder(w).Encode(map[string]any{"id": "cgt-123", "status": "running"})
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]any{
					"id": "cgt-123", "status": "succeeded",
					"content": map[string]any{"video_url": "https://cdn.ark.example/v.mp4"},
				})
				return
			}
			http.NotFound(w, r)
		}))
		defer srv.Close()

		a := NewSeedance(config.ProviderEntry{APIKey: "ark-key", BaseURL: srv.URL}, srv.Client())
		req := &ProviderRequest{Model: catalog.ModelSpec{UpstreamModel: "doubao-seedance-2-5", Modality: media.ModalityVideo}, Request: media.JobRequest{Prompt: "tokyo rain", DurationSec: 5, Audio: true}}
		sub, err := a.Submit(ctx, req)
		if err != nil || sub.TaskID != "cgt-123" {
			t.Fatalf("submit: %v %+v", err, sub)
		}
		p1, err := a.Poll(ctx, sub, req)
		if err != nil || p1.State != media.StatusRunning {
			t.Fatalf("poll1: %v %+v", err, p1)
		}
		p2, err := a.Poll(ctx, sub, req)
		if err != nil || p2.State != media.StatusSucceeded || len(p2.MediaURLs) != 1 {
			t.Fatalf("poll2: %v %+v", err, p2)
		}
	})

	t.Run("kling_jwt", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			auth := r.Header.Get("Authorization")
			if !strings.HasPrefix(auth, "Bearer ") || strings.Count(auth, ".") != 2 {
				http.Error(w, "invalid jwt", 401)
				return
			}
			if r.Method == http.MethodPost {
				_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": map[string]any{"task_id": "kling-99"}})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0,
				"data": map[string]any{
					"task_status": "succeed",
					"task_result": map[string]any{"videos": []map[string]any{{"url": "https://cdn.kling.example/1.mp4"}}},
				},
			})
		}))
		defer srv.Close()

		a := NewKling(config.ProviderEntry{APIKey: "ak", SecretKey: "sk", BaseURL: srv.URL}, srv.Client())
		req := &ProviderRequest{Model: catalog.ModelSpec{UpstreamModel: "kling-v3", Modality: media.ModalityVideo}, Request: media.JobRequest{Prompt: "drone flyover"}}
		sub, err := a.Submit(ctx, req)
		if err != nil || sub.TaskID != "kling-99" {
			t.Fatalf("kling submit: %v %+v", err, sub)
		}
		pr, err := a.Poll(ctx, sub, req)
		if err != nil || pr.State != media.StatusSucceeded {
			t.Fatalf("kling poll: %v %+v", err, pr)
		}
	})

	t.Run("wan", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPost {
				if r.Header.Get("X-DashScope-Async") != "enable" {
					http.Error(w, "missing async header", 400)
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"output": map[string]any{"task_id": "wan-1"}})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"output": map[string]any{"task_status": "SUCCEEDED", "video_url": "https://cdn.wan.example/out.mp4"}})
		}))
		defer srv.Close()
		a := NewWan(config.ProviderEntry{APIKey: "ds-key", BaseURL: srv.URL}, srv.Client())
		req := &ProviderRequest{Model: catalog.ModelSpec{UpstreamModel: "wanx3.0-t2v-plus", Modality: media.ModalityVideo}, Request: media.JobRequest{Prompt: "ocean waves"}}
		sub, err := a.Submit(ctx, req)
		if err != nil || sub.TaskID != "wan-1" {
			t.Fatalf("wan submit: %v", err)
		}
		pr, err := a.Poll(ctx, sub, req)
		if err != nil || pr.State != media.StatusSucceeded {
			t.Fatalf("wan poll: %v %+v", err, pr)
		}
	})

	t.Run("minimax_video_and_speech", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/v1/video_generation":
				_ = json.NewEncoder(w).Encode(map[string]any{"task_id": "mm-vid-1", "base_resp": map[string]any{"status_code": 0}})
			case "/v1/query/video_generation":
				_ = json.NewEncoder(w).Encode(map[string]any{"status": "Success", "file_id": "file-77"})
			case "/v1/files/retrieve":
				_ = json.NewEncoder(w).Encode(map[string]any{"file": map[string]any{"download_url": "https://cdn.minimax.example/77.mp4"}})
			case "/v1/t2a_v2":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"data":      map[string]any{"audio": hex.EncodeToString([]byte("ID3-fake-mp3"))},
					"base_resp": map[string]any{"status_code": 0},
				})
			}
		}))
		defer srv.Close()
		a := NewMiniMax(config.ProviderEntry{APIKey: "mm-key", BaseURL: srv.URL}, srv.Client())
		sub, err := a.Submit(ctx, &ProviderRequest{Model: catalog.ModelSpec{UpstreamModel: "MiniMax-Hailuo-02", Modality: media.ModalityVideo}, Request: media.JobRequest{Prompt: "cat surfing"}})
		if err != nil {
			t.Fatalf("minimax video submit: %v", err)
		}
		pr, err := a.Poll(ctx, sub, nil)
		if err != nil || pr.State != media.StatusSucceeded {
			t.Fatalf("minimax video poll: %v %+v", err, pr)
		}
		sp, err := a.Submit(ctx, &ProviderRequest{Model: catalog.ModelSpec{UpstreamModel: "speech-2.5-hd-preview", Modality: media.ModalityAudio}, Request: media.JobRequest{Prompt: "hello muxgate"}})
		if err != nil || !sp.Done || string(sp.MediaBytes) != "ID3-fake-mp3" {
			t.Fatalf("minimax speech: %v %+v", err, sp)
		}
	})

	t.Run("veo", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("x-goog-api-key") != "gem-key" {
				http.Error(w, "unauthorized", 401)
				return
			}
			if r.Method == http.MethodPost {
				_ = json.NewEncoder(w).Encode(map[string]any{"name": "models/veo-3.1/operations/op-1"})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"done": true,
				"response": map[string]any{
					"generateVideoResponse": map[string]any{
						"generatedSamples": []map[string]any{{"video": map[string]any{"uri": "https://gem.example/v.mp4"}}},
					},
				},
			})
		}))
		defer srv.Close()
		a := NewVeo(config.ProviderEntry{APIKey: "gem-key", BaseURL: srv.URL}, srv.Client())
		sub, err := a.Submit(ctx, &ProviderRequest{Model: catalog.ModelSpec{UpstreamModel: "veo-3.1-generate-preview", Modality: media.ModalityVideo}, Request: media.JobRequest{Prompt: "sunrise"}})
		if err != nil {
			t.Fatalf("veo submit: %v", err)
		}
		pr, err := a.Poll(ctx, sub, nil)
		if err != nil || pr.State != media.StatusSucceeded || pr.DownloadHeaders["x-goog-api-key"] != "gem-key" {
			t.Fatalf("veo poll: %v %+v", err, pr)
		}
	})

	t.Run("fal", func(t *testing.T) {
		var srv *httptest.Server
		srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Key fal-key" {
				http.Error(w, "unauthorized", 401)
				return
			}
			switch {
			case r.Method == http.MethodPost:
				_ = json.NewEncoder(w).Encode(map[string]any{
					"request_id":   "fal-1",
					"status_url":   srv.URL + "/status",
					"response_url": srv.URL + "/result",
				})
			case r.URL.Path == "/status":
				_ = json.NewEncoder(w).Encode(map[string]any{"status": "COMPLETED"})
			case r.URL.Path == "/result":
				_ = json.NewEncoder(w).Encode(map[string]any{"video": map[string]any{"url": "https://fal.media/out.mp4"}})
			}
		}))
		defer srv.Close()
		a := NewFal(config.ProviderEntry{APIKey: "fal-key", BaseURL: srv.URL}, srv.Client())
		req := &ProviderRequest{Model: catalog.ModelSpec{UpstreamModel: "fal-ai/kling-video/v3", Modality: media.ModalityVideo}, Request: media.JobRequest{Prompt: "sunset"}}
		sub, err := a.Submit(ctx, req)
		if err != nil {
			t.Fatalf("fal submit: %v", err)
		}
		pr, err := a.Poll(ctx, sub, req)
		if err != nil || pr.State != media.StatusSucceeded {
			t.Fatalf("fal poll: %v %+v", err, pr)
		}
	})

	t.Run("replicate", func(t *testing.T) {
		var srv *httptest.Server
		srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPost {
				_ = json.NewEncoder(w).Encode(map[string]any{"id": "rep-1", "urls": map[string]any{"get": srv.URL + "/get"}})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"status": "succeeded", "output": []string{"https://replicate.delivery/v.mp4"}})
		}))
		defer srv.Close()
		a := NewReplicate(config.ProviderEntry{APIKey: "r8-key", BaseURL: srv.URL}, srv.Client())
		req := &ProviderRequest{Model: catalog.ModelSpec{UpstreamModel: "wan-video/wan-2.5-t2v", Modality: media.ModalityVideo}, Request: media.JobRequest{Prompt: "forest"}}
		sub, err := a.Submit(ctx, req)
		if err != nil {
			t.Fatalf("replicate submit: %v", err)
		}
		pr, err := a.Poll(ctx, sub, req)
		if err != nil || pr.State != media.StatusSucceeded {
			t.Fatalf("replicate poll: %v %+v", err, pr)
		}
	})

	t.Run("openai_image_and_tts", func(t *testing.T) {
		var gotQuality, gotStyle string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/v1/images/generations":
				var reqBody map[string]any
				_ = json.NewDecoder(r.Body).Decode(&reqBody)
				gotQuality, _ = reqBody["quality"].(string)
				gotStyle, _ = reqBody["style"].(string)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"data": []map[string]any{
						{"b64_json": base64.StdEncoding.EncodeToString([]byte("PNG-DATA-1"))},
						{"b64_json": base64.StdEncoding.EncodeToString([]byte("PNG-DATA-2"))},
					},
				})
			case "/v1/audio/speech":
				w.Header().Set("Content-Type", "audio/mpeg")
				_, _ = w.Write([]byte("MP3-BYTES"))
			}
		}))
		defer srv.Close()
		a := NewOpenAI(config.ProviderEntry{APIKey: "sk-test", BaseURL: srv.URL}, srv.Client())
		imgRes, err := a.Submit(ctx, &ProviderRequest{
			Model: catalog.ModelSpec{UpstreamModel: "gpt-image-1", Modality: media.ModalityImage},
			Request: media.JobRequest{
				Prompt:      "studio lamp",
				Count:       2,
				Resolution:  "1024x1024",
				ExtraParams: map[string]any{"quality": "hd", "style": "vivid"},
			},
		})
		if err != nil || !imgRes.Done || string(imgRes.MediaBytes) != "PNG-DATA-1" || len(imgRes.MediaBlobs) != 2 || string(imgRes.MediaBlobs[1].Bytes) != "PNG-DATA-2" {
			t.Fatalf("openai image: %v %+v", err, imgRes)
		}
		if gotQuality != "hd" || gotStyle != "vivid" {
			t.Fatalf("expected quality=hd style=vivid forwarded, got quality=%q style=%q", gotQuality, gotStyle)
		}
		audRes, err := a.Submit(ctx, &ProviderRequest{Model: catalog.ModelSpec{UpstreamModel: "tts-1", Modality: media.ModalityAudio}, Request: media.JobRequest{Prompt: "hello"}})
		if err != nil || !audRes.Done || string(audRes.MediaBytes) != "MP3-BYTES" {
			t.Fatalf("openai speech: %v %+v", err, audRes)
		}
	})

	t.Run("comfyui", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/prompt" {
				_ = json.NewEncoder(w).Encode(map[string]any{"prompt_id": "cf-42"})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"cf-42": map[string]any{
					"status": map[string]any{"status_str": "success", "completed": true},
					"outputs": map[string]any{
						"9": map[string]any{
							"videos": []map[string]any{{"filename": "wan_001.mp4", "subfolder": "clips", "type": "output"}},
						},
					},
				},
			})
		}))
		defer srv.Close()
		a := NewComfyUI(config.ProviderEntry{BaseURL: srv.URL}, srv.Client())
		req := &ProviderRequest{JobID: "j1", Model: catalog.ModelSpec{UpstreamModel: "wan2.1", Modality: media.ModalityVideo}, Request: media.JobRequest{Prompt: "local render"}}
		sub, err := a.Submit(ctx, req)
		if err != nil || sub.TaskID != "cf-42" {
			t.Fatalf("comfyui submit: %v", err)
		}
		pr, err := a.Poll(ctx, sub, req)
		if err != nil || pr.State != media.StatusSucceeded || !strings.Contains(pr.MediaURLs[0], "wan_001.mp4") {
			t.Fatalf("comfyui poll: %v %+v", err, pr)
		}
	})

	t.Run("mock", func(t *testing.T) {
		a := NewMock(2 * time.Millisecond)
		res, err := a.Submit(ctx, &ProviderRequest{JobID: "jm1", CacheKey: "k1", Model: catalog.ModelSpec{ID: "mock-video", Modality: media.ModalityVideo}, Request: media.JobRequest{Prompt: "demo"}})
		if err != nil || !res.Done || len(res.MediaBytes) == 0 {
			t.Fatalf("mock submit: %v %+v", err, res)
		}
	})
}
