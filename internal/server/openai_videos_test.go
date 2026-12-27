package server

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/xixihhhh/muxgate/internal/config"
	"github.com/xixihhhh/muxgate/internal/media"
)

func apiRequest(h http.Handler, method, path, key, order, contentType string, body []byte) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, bytes.NewReader(body))
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	req.Header.Set("Idempotency-Key", order)
	req.Header.Set("Content-Type", contentType)
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	return rr
}

func TestCapabilitiesAndRealPreflight(t *testing.T) {
	e := newHTTPTestEngine(t, media.ModeDryRun, func(c *config.Config) { c.Server.APIKey = "test" })
	h := New(e).Handler()
	for path, methods := range map[string]string{
		"/v1/videos":                  "POST, OPTIONS",
		"/v1/videos/generations":      "POST, OPTIONS",
		"/v1/videos/mgj_test/content": "GET, HEAD, OPTIONS",
		"/v1/videos/mgj_test":         "GET, HEAD, OPTIONS",
		"/v1/media/jobs/mgj_test":     "GET, HEAD, DELETE, OPTIONS",
		"/v1/media/jobs":              "GET, HEAD, POST, OPTIONS",
		"/v1/images/edits":            "", "/v1/video/generations": "", "/api/v1/model/generateVideo": "", "/missing": "",
	} {
		rr := apiRequest(h, "OPTIONS", path, "", "", "", nil)
		if rr.Header().Get("Allow") != methods || rr.Header().Get("Access-Control-Allow-Methods") != methods || (rr.Code == 204) != (methods != "") {
			t.Errorf("OPTIONS %s = %d, %v", path, rr.Code, rr.Header())
		}
	}
	for _, path := range []string{"/v1/events?api_key=test", "/v1/budget?api_key=test", "/v1/capabilities", "/v1/videos/test/content"} {
		if rr := apiRequest(h, "GET", path, "", "", "", nil); rr.Code != 401 {
			t.Fatalf("unexpected access %s: %d", path, rr.Code)
		}
	}
	rr := apiRequest(h, "GET", "/v1/capabilities", "test", "", "", nil)
	if rr.Code != 200 || !strings.Contains(rr.Body.String(), "/v1/videos/{id}/content") || !strings.Contains(rr.Body.String(), "b64_json") || rr.Header().Get("X-MuxGate-Mode") != "dry-run" || len(e.Store().ListJobs(100, "", "")) != 0 {
		t.Fatal(rr)
	}
}

func TestOpenAIVideoLifecycle(t *testing.T) {
	e := newHTTPTestEngine(t, media.ModeDryRun, func(c *config.Config) { c.Server.APIKey = "admin" })
	for _, id := range []string{"first", "other"} {
		if _, err := e.UpsertProject(media.Project{ID: id, APIKey: id}); err != nil {
			t.Fatal(err)
		}
	}
	h := New(e).Handler()
	var buf bytes.Buffer
	form := multipart.NewWriter(&buf)
	for k, v := range map[string]string{"model": "mock-video", "prompt": "test", "seconds": "4", "size": "1280x720", "max_cost_usd": "0.30"} {
		if err := form.WriteField(k, v); err != nil {
			t.Fatal(err)
		}
	}
	part, err := form.CreateFormFile("input_reference", "photo.png")
	if err != nil {
		t.Fatal(err)
	}
	ref, _, _ := media.GenerateSyntheticMedia(media.ModalityImage, "name", "", "")
	if _, err := part.Write(ref); err != nil {
		t.Fatal(err)
	}
	if err := form.Close(); err != nil {
		t.Fatal(err)
	}
	r := apiRequest(h, "POST", "/v1/videos", "first", "order", form.FormDataContentType(), buf.Bytes())
	var video struct {
		ID, Status, Object, Seconds, Size, Mode string
		Progress                                int
	}
	if r.Code != 200 || json.Unmarshal(r.Body.Bytes(), &video) != nil || video.Status != "completed" || video.Progress != 100 || video.Object != "video" || video.Seconds != "4" || video.Size != "1280x720" || video.Mode != "dry-run" {
		t.Fatal(r)
	}
	job, ok := e.Store().GetJob(video.ID)
	if !ok || job.ProjectID != "first" || job.Request.InputImageURL != "asset_"+media.HashBytes(ref) || len(job.Assets) != 1 {
		t.Fatal(job)
	}
	body := fmt.Sprintf(`{"prompt":"test","model":"mock-video","seconds":4,"input_reference":"%s","size":"1280x720"}`, job.Request.InputImageURL)
	replay := apiRequest(h, "POST", "/v1/videos", "first", "order", "application/json", []byte(body))
	if replay.Code != 200 || replay.Header().Get("X-MuxGate-Job-Id") != video.ID {
		t.Fatal(replay)
	}
	other := apiRequest(h, "POST", "/v1/videos", "first", "order", "application/json", []byte(strings.Replace(body, "test", "change", 1)))
	if other.Code != 409 {
		t.Fatal(other)
	}
	path := "/v1/videos/" + video.ID
	get := apiRequest(h, "GET", path, "first", "", "", nil)
	if get.Code != 200 || get.Body.String() != r.Body.String() {
		t.Fatal(get)
	}
	for _, p := range []string{path, path + "/content", "/v1/media/jobs/" + video.ID} {
		if r := apiRequest(h, "GET", p, "other", "", "", nil); r.Code != 404 {
			t.Fatal(r)
		}
	}
	if r := apiRequest(h, "GET", "/v1/media/jobs?project=first", "other", "", "", nil); r.Code != 403 {
		t.Fatal(r)
	}
	content := apiRequest(h, "GET", path+"/content", "first", "", "", nil)
	if content.Code != 200 || content.Header().Get("Content-Type") != "video/mp4" || content.Header().Get("Cache-Control") != "private, no-store" || media.HashBytes(content.Body.Bytes()) != job.Assets[0].SHA256 {
		t.Fatal("invalid video content")
	}
	req := httptest.NewRequest("GET", path+"/content?variant=video", nil)
	req.Header.Set("Range", "bytes=4-7")
	req.Header.Set("Authorization", "Bearer first")
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != 206 || rr.Body.String() != "ftyp" {
		t.Fatalf("range %d %s", rr.Code, rr.Body.String())
	}
	if len(e.Store().ListJobs(10, "", "")) != 1 || e.Budget().Status().TotalSpentUSD != 0 {
		t.Fatal("duplicate jobs or billing")
	}
}

func TestSharedVideoAdmissionAndBudget(t *testing.T) {
	e := newHTTPTestEngine(t, media.ModeLive, nil)
	v := countVendor(e, "seedance")
	h := New(e).Handler()
	body := []byte(`{"model":"seedance-2.5","prompt":"motion","seconds":"5","size":"1280x720"}`)
	r := apiRequest(h, "POST", "/v1/videos", "", "order", "application/json", body)
	id := r.Header().Get("X-MuxGate-Job-Id")
	if r.Code != 200 || id == "" || r.Header().Get("X-MuxGate-Mode") != "live" {
		t.Fatal(r)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if _, err := e.WaitJob(ctx, id); err != nil {
		t.Fatal(err)
	}
	j := postJob(h, media.JobRequest{Model: "seedance-2.5", Prompt: "motion", DurationSec: 5, Resolution: "720p", AspectRatio: "16:9", IdempotencyKey: "order", Wait: true})
	if j.Code != 200 || j.Header().Get("X-MuxGate-Job-Id") != id || v.calls.Load() != 1 || e.Budget().Status().TotalSpentUSD != .40 {
		t.Fatal(j)
	}
	limited := apiRequest(h, "POST", "/v1/videos", "", "expensive", "application/json", []byte(`{"prompt":"new","model":"seedance-2.5","size":"1920x1080","seconds":5,"max_cost_usd":0.41}`))
	if limited.Code != 402 || v.calls.Load() != 1 {
		t.Fatal(limited)
	}
	for _, bad := range []string{`{"prompt":"test","seconds":0}`, `{"prompt":"test","seconds":-1}`, `{"prompt":"test","size":"bad"}`, `{"prompt":"test","model":"mock-image"}`, `{"prompt":"test","input_reference":"file:///bad"}`, `{"prompt":"test","last_frame":"unsafe"}`, `{"prompt":"test"}{}`} {
		if rr := apiRequest(h, "POST", "/v1/videos", "", "", "application/json", []byte(bad)); rr.Code != 400 {
			t.Fatal(rr)
		}
	}
	if v.calls.Load() != 1 {
		t.Fatal("invalid request reached upstream")
	}
}

func TestImageReceiptModeAndFormat(t *testing.T) {
	for _, mode := range []media.Mode{media.ModeDryRun, media.ModeLive} {
		e := newHTTPTestEngine(t, mode, nil)
		h := New(e).Handler()
		var order string
		for _, format := range []string{"url", "b64_json"} {
			body := fmt.Sprintf(`{"model":"mock-image","prompt":"smoke","response_format":"%s"}`, format)
			r := apiRequest(h, "POST", "/v1/images/generations", "", "image", "application/json", []byte(body))
			var resp struct {
				Data []openAIImageDatum
				Mode string
			}
			if r.Code != 200 || json.Unmarshal(r.Body.Bytes(), &resp) != nil || len(resp.Data) != 1 || r.Header().Get("X-MuxGate-Mode") != string(mode) || resp.Mode != string(mode) {
				t.Fatal(r.Code, r.Header())
			}
			if format == "url" {
				order = r.Header().Get("X-MuxGate-Job-Id")
				if order == "" || !strings.Contains(resp.Data[0].URL, "/assets/") {
					t.Fatal(resp)
				}
			} else {
				raw, err := base64.StdEncoding.DecodeString(resp.Data[0].B64JSON)
				if err != nil || http.DetectContentType(raw) != "image/png" || r.Header().Get("X-MuxGate-Job-Id") != order {
					t.Fatal("image not reused")
				}
			}
		}
	}
}

func TestQueueAndReservationGauges(t *testing.T) {
	e := newHTTPTestEngine(t, media.ModeDryRun, nil)
	for _, state := range []media.JobStatus{media.StatusQueued, media.StatusRunning, media.StatusMirroring, media.StatusSucceeded} {
		if err := e.Store().SaveJob(&media.Job{ID: string(state), Status: state}); err != nil {
			t.Fatal(err)
		}
	}
	res, err := e.Budget().Reserve("in-flight", .23, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Budget().Release(res)
	metrics := apiRequest(New(e).Handler(), "GET", "/metrics", "", "", "", nil).Body.String()
	for _, expected := range []string{"muxgate_jobs_queued 1\n", "muxgate_jobs_in_flight 2\n", "muxgate_jobs_active 3\n", "muxgate_reserved_usd 0.2300\n"} {
		if !strings.Contains(metrics, expected) {
			t.Fatal("missing " + expected)
		}
	}
}
