package webhook

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/xixihhhh/muxgate/internal/config"
	"github.com/xixihhhh/muxgate/internal/events"
	"github.com/xixihhhh/muxgate/internal/media"
	"github.com/xixihhhh/muxgate/internal/store"
)

// DispatchRequest holds everything needed to sign, deliver, retry, and log a webhook event.
type DispatchRequest struct {
	Event      string
	TargetURL  string
	Secret     string
	JobID      string
	BatchID    string
	ProjectID  string
	Payload    any
	OnComplete func(delivered bool)
}

// Dispatcher handles HMAC-SHA256 signing, 3-attempt exponential retry, and persistent delivery logging.
type Dispatcher struct {
	cfg        config.WebhookConfig
	store      *store.Store
	hub        *events.Hub
	httpClient *http.Client
	wg         sync.WaitGroup
}

func NewDispatcher(cfg config.WebhookConfig, st *store.Store, hub *events.Hub) *Dispatcher {
	if cfg.MaxAttempts <= 0 {
		cfg.MaxAttempts = 3
	}
	if cfg.BaseBackoffMS <= 0 {
		cfg.BaseBackoffMS = 500
	}
	if cfg.TimeoutSec <= 0 {
		cfg.TimeoutSec = 10
	}
	return &Dispatcher{
		cfg:        cfg,
		store:      st,
		hub:        hub,
		httpClient: &http.Client{Timeout: time.Duration(cfg.TimeoutSec) * time.Second},
	}
}

// Sign computes the canonical `sha256=<hex>` HMAC-SHA256 header value for payload using secret.
func Sign(secret string, payload []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(payload)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

// VerifySignature validates an X-MuxGate-Signature-256 header in constant time.
func VerifySignature(secret string, payload []byte, signatureHeader string) bool {
	if secret == "" || !strings.HasPrefix(signatureHeader, "sha256=") {
		return false
	}
	expected := Sign(secret, payload)
	return hmac.Equal([]byte(expected), []byte(signatureHeader))
}

// DispatchAsync schedules webhook delivery in a background goroutine.
func (d *Dispatcher) DispatchAsync(req DispatchRequest) {
	if strings.TrimSpace(req.TargetURL) == "" {
		return
	}
	d.wg.Add(1)
	go func() {
		defer d.wg.Done()
		d.Dispatch(context.Background(), req)
	}()
}

// Wait blocks until all in-flight async webhook deliveries complete.
func (d *Dispatcher) Wait() {
	d.wg.Wait()
}

// Dispatch synchronously delivers req with up to MaxAttempts exponential retries and logs the ledger entry.
func (d *Dispatcher) Dispatch(ctx context.Context, req DispatchRequest) *media.WebhookDelivery {
	targetURL := strings.TrimSpace(req.TargetURL)
	if targetURL == "" {
		return nil
	}
	body, err := json.Marshal(req.Payload)
	if err != nil {
		return nil
	}

	now := time.Now().UTC()
	sig := ""
	if req.Secret != "" {
		sig = Sign(req.Secret, body)
	}
	delivery := &media.WebhookDelivery{
		ID:          newDeliveryID(),
		Event:       req.Event,
		TargetURL:   targetURL,
		JobID:       req.JobID,
		BatchID:     req.BatchID,
		ProjectID:   store.NormalizeProjectID(req.ProjectID),
		Signed:      sig != "",
		Signature:   sig,
		Status:      "pending",
		Attempts:    0,
		MaxAttempts: d.cfg.MaxAttempts,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	_ = d.store.SaveWebhookDelivery(delivery)

	start := time.Now()
	delivered := false
	backoff := time.Duration(d.cfg.BaseBackoffMS) * time.Millisecond

	for attempt := 1; attempt <= d.cfg.MaxAttempts; attempt++ {
		if attempt > 1 {
			delivery.Status = "retrying"
			delivery.UpdatedAt = time.Now().UTC()
			_ = d.store.SaveWebhookDelivery(delivery)
			timer := time.NewTimer(backoff)
			select {
			case <-ctx.Done():
				timer.Stop()
				delivery.Error = ctx.Err().Error()
				break
			case <-timer.C:
			}
			backoff *= 2
		}

		delivery.Attempts = attempt
		httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, bytes.NewReader(body))
		if err != nil {
			delivery.Error = err.Error()
			delivery.UpdatedAt = time.Now().UTC()
			_ = d.store.SaveWebhookDelivery(delivery)
			break
		}
		httpReq.Header.Set("Content-Type", "application/json")
		httpReq.Header.Set("User-Agent", "muxgate-webhook/0.2")
		httpReq.Header.Set("X-MuxGate-Event", req.Event)
		httpReq.Header.Set("X-MuxGate-Delivery", delivery.ID)
		httpReq.Header.Set("X-MuxGate-Timestamp", strconv.FormatInt(time.Now().UTC().Unix(), 10))
		if sig != "" {
			httpReq.Header.Set("X-MuxGate-Signature-256", sig)
		}

		resp, err := d.httpClient.Do(httpReq)
		delivery.LatencyMS = max(time.Since(start).Milliseconds(), 1)
		if err != nil {
			delivery.StatusCode = 0
			delivery.Error = err.Error()
			delivery.UpdatedAt = time.Now().UTC()
			_ = d.store.SaveWebhookDelivery(delivery)
			continue
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		resp.Body.Close()

		delivery.StatusCode = resp.StatusCode
		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			done := time.Now().UTC()
			delivery.Status = "delivered"
			delivery.Error = ""
			delivery.DeliveredAt = &done
			delivery.UpdatedAt = done
			delivered = true
			_ = d.store.SaveWebhookDelivery(delivery)
			break
		}
		delivery.Error = fmt.Sprintf("HTTP %d", resp.StatusCode)
		delivery.UpdatedAt = time.Now().UTC()
		_ = d.store.SaveWebhookDelivery(delivery)
	}

	if !delivered {
		delivery.Status = "failed"
		delivery.UpdatedAt = time.Now().UTC()
		_ = d.store.SaveWebhookDelivery(delivery)
		d.hub.Publish("webhook.failed", delivery.ProjectID, delivery)
	} else {
		d.hub.Publish("webhook.delivered", delivery.ProjectID, delivery)
	}

	if req.OnComplete != nil {
		req.OnComplete(delivered)
	}
	return delivery
}

func newDeliveryID() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return "whd_" + hex.EncodeToString(b[:])
}
