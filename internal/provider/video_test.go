package provider

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/xixihhhh/muxgate/internal/catalog"
	"github.com/xixihhhh/muxgate/internal/config"
	"github.com/xixihhhh/muxgate/internal/media"
)

func TestVideoContractFixtures(t *testing.T) {
	cat, err := catalog.LoadDefault()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile("testdata/video-contracts.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Provider, Model, Create, Image, Task string
		Waiting, Failed, Ready               json.RawMessage
		Cost                                 float64
	}
	if err := json.Unmarshal(raw, &cases); err != nil || len(cases) != 3 {
		t.Fatal(err)
	}
	for _, tc := range cases {
		t.Run(tc.Provider, func(t *testing.T) {
			spec, ok := cat.Resolve(tc.Model)
			if !ok {
				t.Fatal(tc.Model)
			}
			cost, err := cat.Estimate(media.EstimateRequest{Model: tc.Model}, nil)
			if err != nil || cost.Primary.EstimatedUSD != tc.Cost {
				t.Fatal(cost, err)
			}
			var count, polls, deletes atomic.Int32
			const img = "https://example.invalid/first.png"
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != "Bearer offline-test" {
					t.Error("missing bearer")
				}
				if tc.Provider == "runway" && r.Header.Get("X-Runway-Version") != "2024-11-06" {
					t.Error("version missing")
				}
				switch r.Method {
				case "POST":
					num := count.Add(1)
					if num == 3 {
						http.Error(w, "slow down offline-test", 429)
						return
					}
					target := tc.Create
					if num == 2 {
						target = tc.Image
					}
					if r.URL.Path != target {
						t.Errorf("bad POST %s", r.URL.Path)
					}
					if tc.Provider == "openai" {
						if err := r.ParseMultipartForm(1 << 20); err != nil {
							t.Error(err)
							return
						}
						defer r.MultipartForm.RemoveAll()
						if r.FormValue("prompt") != "test" || r.FormValue("seconds") != "4" || r.FormValue("size") != "720x1280" || r.FormValue("model") != "sora-2" {
							t.Error(r.Form)
						}
						if num == 2 && r.FormValue("input_reference[image_url]") != img {
							t.Error("missing first frame")
						}
					} else {
						var obj map[string]any
						if err := json.NewDecoder(r.Body).Decode(&obj); err != nil {
							t.Error(err)
							return
						}
						if obj["model"] != spec.UpstreamModel {
							t.Error(obj)
						}
						if tc.Provider == "luma" {
							if obj["prompt"] != "test" || obj["aspect_ratio"] != "9:16" || obj["duration"] != "5s" || obj["resolution"] != "720p" {
								t.Error(obj)
							}
							if (num == 2) != strings.Contains(fmt.Sprint(obj["keyframes"]), img) {
								t.Error(obj)
							}
						} else {
							if obj["promptText"] != "test" || obj["ratio"] != "720:1280" || obj["duration"] != float64(5) {
								t.Error(obj)
							}
							if (num == 2) != (obj["promptImage"] == img) {
								t.Error(obj)
							}
						}
					}
					fmt.Fprint(w, `{"id":"job-001"}`)
				case "GET":
					if r.URL.Path != tc.Task {
						t.Error("bad GET", r.URL.Path)
					}
					switch polls.Add(1) {
					case 1:
						w.WriteHeader(429)
					case 2:
						w.Write(tc.Waiting)
					case 3:
						w.Write(tc.Ready)
					case 4:
						w.Write(tc.Failed)
					default:
						fmt.Fprint(w, `{"status":"CANCELLED","state":"cancelled"}`)
					}
				case "DELETE":
					if r.URL.Path != tc.Task {
						t.Error("bad DELETE", r.URL.Path)
					}
					deletes.Add(1)
					w.WriteHeader(204)
				default:
					t.Error("unexpected request")
				}
			}))
			defer server.Close()
			cfg := config.Default()
			cfg.Providers[tc.Provider] = config.ProviderEntry{APIKey: "offline-test", BaseURL: server.URL}
			p, ok := NewRegistry(cfg, server.Client()).Get(tc.Provider)
			if !ok || !p.Configured() || p.Health().Name != tc.Provider {
				t.Fatal("not registered")
			}
			ctx := context.Background()
			r := &ProviderRequest{Model: spec, Request: media.JobRequest{Prompt: "test", AspectRatio: "9:16", DurationSec: spec.DefaultDurationSec}}
			first, err := p.Submit(ctx, r)
			if err != nil || first.Done || first.TaskID != "job-001" {
				t.Fatal(first, err)
			}
			r.Request.InputImageURL = img
			second, err := p.Submit(ctx, r)
			if err != nil || second.TaskID != first.TaskID {
				t.Fatal(err)
			}
			var upstream *HTTPError
			if _, err := p.Submit(ctx, r); !errors.As(err, &upstream) || !upstream.Retryable() || strings.Contains(err.Error(), "offline-test") {
				t.Fatalf("429 not redacted: %v", err)
			}
			if _, err := p.Poll(ctx, first, r); !errors.As(err, &upstream) || !upstream.Retryable() {
				t.Fatal(err)
			}
			for _, state := range []media.JobStatus{media.StatusRunning, media.StatusSucceeded, media.StatusFailed, media.StatusCancelled} {
				result, err := p.Poll(ctx, first, r)
				if err != nil || result.State != state {
					t.Fatal(result, err)
				}
				if state == media.StatusFailed && result.Error != "rejected" {
					t.Fatal(result)
				}
				if state == media.StatusSucceeded {
					expected := "https://example.invalid/result.mp4"
					if tc.Provider == "openai" {
						expected = server.URL + tc.Task + "/content"
						if result.DownloadHeaders["Authorization"] != "Bearer offline-test" {
							t.Fatal("authenticated content download required")
						}
					} else if len(result.DownloadHeaders) > 0 {
						t.Fatal("no upstream credentials on CDN requests")
					}
					if len(result.MediaURLs) != 1 || result.MediaURLs[0] != expected {
						t.Fatal(result)
					}
				}
			}
			if err := p.Cancel(ctx, second); err != nil || deletes.Load() != 1 {
				t.Fatal("cancel", err)
			}
			if err := p.Cancel(ctx, &SubmitResult{TaskID: "../other"}); err == nil {
				t.Fatal("untrusted id")
			}
		})
	}
}

func TestSoraRetiredDefaultAndBinaryUpload(t *testing.T) {
	spec := catalog.ModelSpec{Modality: media.ModalityVideo, UpstreamModel: "sora-2-pro"}
	png := []byte("\x89PNG\r\n\x1a\nsample")
	req := &ProviderRequest{Model: spec, Request: media.JobRequest{Prompt: "studio", DurationSec: 12, Resolution: "1080p", InputImageURL: "data:image/png;base64," + base64.StdEncoding.EncodeToString(png)}}
	if _, err := NewOpenAI(config.ProviderEntry{}, nil).Submit(context.Background(), req); !errors.Is(err, ErrRetiredVideo) {
		t.Fatal(err)
	}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		file, meta, err := r.FormFile("input_reference")
		if err != nil {
			t.Error(err)
			return
		}
		defer file.Close()
		data, _ := io.ReadAll(file)
		if string(data) != string(png) || meta.Header.Get("Content-Type") != "image/png" || r.FormValue("size") != "1792x1024" {
			t.Error("invalid upload")
		}
		fmt.Fprint(w, `{"id":"video_1"}`)
	}))
	defer s.Close()
	a := NewOpenAI(config.ProviderEntry{BaseURL: s.URL + "/v1"}, s.Client())
	if _, err := a.Submit(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	req.Request.DurationSec = 6
	if _, err := a.Submit(context.Background(), req); err == nil {
		t.Fatal("invalid duration")
	}
}

func TestRunwayKeyPoolKeepsRemoteAffinity(t *testing.T) {
	var submits, reads atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if r.Method == "POST" {
			if !strings.HasSuffix(r.URL.Path, "/image_to_video") {
				t.Error("turbo requires a frame")
			}
			submits.Add(1)
			fmt.Fprintf(w, `{"id":"task-%s"}`, key)
			return
		}
		if r.URL.Path != "/v1/tasks/task-"+key {
			t.Error("switched credential during task")
		}
		reads.Add(1)
		fmt.Fprint(w, `{"status":"RUNNING"}`)
	}))
	defer s.Close()
	cfg := config.Default()
	cfg.Providers["runway"] = config.ProviderEntry{APIKeys: []string{"first", "next"}, BaseURL: s.URL}
	p, _ := NewRegistry(cfg, s.Client()).Get("runway")
	req := &ProviderRequest{Model: catalog.ModelSpec{UpstreamModel: "gen4_turbo"}, Request: media.JobRequest{Prompt: "test"}}
	ctx := context.Background()
	if _, err := p.Submit(ctx, req); err == nil {
		t.Fatal("text-only turbo")
	}
	req.Request.InputImageURL = "https://example.invalid/frame.jpg"
	first, err := p.Submit(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	second, err := p.Submit(ctx, req)
	if err != nil || first.TaskID == second.TaskID {
		t.Fatal("missing rotation")
	}
	if _, err = p.Poll(ctx, first, req); err != nil {
		t.Fatal(err)
	}
	if err = p.Cancel(ctx, second); err != nil {
		t.Fatal(err)
	}
	if submits.Load() != 2 || reads.Load() != 2 {
		t.Fatal("unexpected requests")
	}
}
