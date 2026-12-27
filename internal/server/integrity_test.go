package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/xixihhhh/muxgate/internal/media"
)

// Stream across the 32 MiB limit with no Content-Length. Verify both the
// multipart spool and the content-addressed asset index after rejection.
func TestUploadLimitNoTruncation(t *testing.T) {
	temp := t.TempDir()
	for _, env := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(env, temp)
	}
	eng := newHTTPTestEngine(t, media.ModeDryRun, nil)
	h := New(eng).Handler()
	for _, extra := range []int{1, 2 << 20, 0} {
		reader, writer := io.Pipe()
		form := multipart.NewWriter(writer)
		req := httptest.NewRequest("POST", "/v1/assets/upload", reader)
		req.Header.Set("Content-Type", form.FormDataContentType())
		done := make(chan struct{})
		go func() {
			defer close(done)
			defer writer.Close()
			part, err := form.CreateFormFile("file", "source.mp4")
			if err != nil {
				return
			}
			block := make([]byte, 64<<10)
			for left := maxAssetBytes + extra; left > 0; left -= len(block) {
				if _, err := part.Write(block[:min(len(block), left)]); err != nil {
					return
				}
			}
			_ = form.Close()
		}()
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, req)
		reader.Close()
		<-done
		if extra > 0 {
			if rr.Code != http.StatusRequestEntityTooLarge || len(eng.Store().SearchAssets("", "", "", 1)) != 0 {
				t.Fatalf("extra=%d status=%d: %s", extra, rr.Code, rr.Body.String())
			}
		} else {
			assets := eng.Store().SearchAssets("", "", "", 1)
			if rr.Code != http.StatusCreated || len(assets) != 1 || assets[0].SizeBytes != maxAssetBytes {
				t.Fatalf("exact limit: %d %s", rr.Code, rr.Body.String())
			}
		}
		files, err := os.ReadDir(temp)
		if err != nil || len(files) != 0 {
			t.Fatalf("temporary spool leaked %v: %v", files, err)
		}
	}
}

func TestSSEWhileJobsTransition(t *testing.T) {
	eng := newHTTPTestEngine(t, media.ModeLive, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	rr := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		defer close(done)
		New(eng).Handler().ServeHTTP(rr, httptest.NewRequest("GET", "/v1/events", nil).WithContext(ctx))
	}()
	for eng.Events().SubscriberCount() == 0 {
		if ctx.Err() != nil {
			t.Fatal("SSE did not subscribe")
		}
		time.Sleep(time.Millisecond)
	}
	for i := 0; i < 10; i++ {
		j, err := eng.Submit(ctx, media.JobRequest{Model: "mock-image", Prompt: fmt.Sprint("freeze-", i), Wait: true})
		if err != nil || j.Status != media.StatusSucceeded {
			t.Fatalf("job %v: %v", j, err)
		}
	}
	cancel()
	<-done
	created := 0
	for _, line := range strings.Split(rr.Body.String(), "\n") {
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		var ev struct {
			Type string    `json:"type"`
			Data media.Job `json:"data"`
		}
		if err := json.Unmarshal([]byte(line[6:]), &ev); err != nil {
			t.Fatal(err)
		}
		if ev.Type == "job.created" {
			created++
			if ev.Data.Status != media.StatusQueued || len(ev.Data.Assets) > 0 {
				t.Fatalf("created event mutated: %+v", ev.Data)
			}
		}
	}
	if created != 10 {
		t.Fatalf("received %d created events", created)
	}
}

func TestAsyncBatchHTTPResponseIsolatedFromWorker(t *testing.T) {
	eng := newHTTPTestEngine(t, media.ModeDryRun, nil)
	h := New(eng).Handler()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var req media.BatchRequest
	req.Concurrency = 8
	for i := 0; i < 24; i++ {
		req.Items = append(req.Items, media.BatchItemRequest{Request: media.JobRequest{Model: "mock-image", Prompt: fmt.Sprint("test-", i)}})
	}
	raw, _ := json.Marshal(req)
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest("POST", "/v1/media/batches", bytes.NewReader(raw)))
	var b media.Batch
	if rr.Code != http.StatusAccepted || json.Unmarshal(rr.Body.Bytes(), &b) != nil || b.Total != 24 {
		t.Fatalf("async response: %s", rr.Body.String())
	}
	final, err := eng.WaitBatch(ctx, b.ID)
	if err != nil || final.Completed != 24 || final.Succeeded != 24 {
		t.Fatalf("final batch %v, error %v", final, err)
	}
	for _, it := range b.Items {
		if it.Status != media.StatusQueued || it.JobID != "" {
			t.Fatalf("response changed: %+v", it)
		}
	}
}
