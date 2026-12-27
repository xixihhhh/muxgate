package webhook

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/xixihhhh/muxgate/internal/config"
	"github.com/xixihhhh/muxgate/internal/events"
	"github.com/xixihhhh/muxgate/internal/store"
)

func TestWebhookHMACSignatureAndExponentialRetry(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	hub := events.NewHub()
	secret := "whsec_muxgate_test_secret_123"

	var attempts atomic.Int32
	var gotEvent, gotSig string
	var gotBody []byte

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := attempts.Add(1)
		body, _ := io.ReadAll(r.Body)
		gotEvent = r.Header.Get("X-MuxGate-Event")
		gotSig = r.Header.Get("X-MuxGate-Signature-256")
		gotBody = body
		if n < 3 {
			http.Error(w, "temporary failure", http.StatusBadGateway)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	disp := NewDispatcher(config.WebhookConfig{
		MaxAttempts:   3,
		BaseBackoffMS: 10,
		TimeoutSec:    5,
	}, st, hub)

	del := disp.Dispatch(context.Background(), DispatchRequest{
		Event:     "media.job.succeeded",
		TargetURL: srv.URL,
		Secret:    secret,
		JobID:     "mgj_test1",
		ProjectID: "studio-a",
		Payload:   map[string]any{"event": "media.job.succeeded", "job_id": "mgj_test1"},
	})

	if del == nil || del.Status != "delivered" || del.Attempts != 3 || del.StatusCode != 200 || !del.Signed {
		t.Fatalf("unexpected delivery result: %+v", del)
	}
	if attempts.Load() != 3 {
		t.Fatalf("expected 3 HTTP attempts, got %d", attempts.Load())
	}
	if gotEvent != "media.job.succeeded" {
		t.Fatalf("expected X-MuxGate-Event header, got %q", gotEvent)
	}
	if !VerifySignature(secret, gotBody, gotSig) {
		t.Fatalf("HMAC-SHA256 signature verification failed for %q", gotSig)
	}
	if VerifySignature("wrong-secret", gotBody, gotSig) {
		t.Fatalf("signature should fail with wrong secret")
	}

	// Verify permanent failure logs cleanly after 3 attempts
	failSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "down", http.StatusInternalServerError)
	}))
	defer failSrv.Close()

	failed := disp.Dispatch(context.Background(), DispatchRequest{
		Event:     "media.batch.completed",
		TargetURL: failSrv.URL,
		Secret:    secret,
		BatchID:   "mgb_fail1",
		ProjectID: "studio-a",
		Payload:   map[string]any{"event": "media.batch.completed"},
	})
	if failed.Status != "failed" || failed.Attempts != 3 || failed.StatusCode != 500 {
		t.Fatalf("expected failed after 3 attempts, got %+v", failed)
	}

	// Query ledger from store
	list := st.ListWebhookDeliveries(10, "", "", "studio-a")
	if len(list) != 2 {
		t.Fatalf("expected 2 logged deliveries, got %d", len(list))
	}
}
