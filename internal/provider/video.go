package provider

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync/atomic"

	"github.com/xixihhhh/muxgate/internal/config"
	"github.com/xixihhhh/muxgate/internal/media"
)

// A key slot is private process state. Keep every request for one remote job
// on the credential that created it. Never retry an ambiguous POST on another key.
type keyPool struct {
	Provider
	keys []Provider
	next atomic.Uint64
}

func withKeys[T Provider](create func(config.ProviderEntry, *http.Client) T, cfg config.ProviderEntry, client *http.Client) Provider {
	var keys []Provider
	seen := make(map[string]bool)
	for _, key := range append([]string{cfg.APIKey}, cfg.APIKeys...) {
		key = strings.TrimSpace(key)
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		cfg.APIKey = key
		keys = append(keys, create(cfg, client))
	}
	if len(keys) == 0 {
		return create(cfg, client)
	}
	if len(keys) == 1 {
		return keys[0]
	}
	return &keyPool{Provider: keys[0], keys: keys}
}

func (p *keyPool) Submit(ctx context.Context, req *ProviderRequest) (*SubmitResult, error) {
	slot := (p.next.Add(1) - 1) % uint64(len(p.keys))
	result, err := p.keys[slot].Submit(ctx, req)
	if result != nil {
		result.keySlot = slot
	}
	return result, err
}
func (p *keyPool) Poll(ctx context.Context, sub *SubmitResult, req *ProviderRequest) (*PollResult, error) {
	return p.keys[sub.keySlot].Poll(ctx, sub, req)
}
func (p *keyPool) Cancel(ctx context.Context, sub *SubmitResult) error {
	return p.keys[sub.keySlot].Cancel(ctx, sub)
}

var safeTaskID = regexp.MustCompile("^[A-Za-z0-9_-]{1,256}$")
var ErrRetiredVideo = errors.New("the OpenAI Videos service has retired. Select a compatible endpoint or use dry-run")
var ErrInvalidVideoInput = errors.New("invalid video input")

func invalidVideo(msg string) error {
	return fmt.Errorf("%w: %s", ErrInvalidVideoInput, msg)
}

func videoTask(name, id string) (*SubmitResult, error) {
	if !safeTaskID.MatchString(id) {
		return nil, fmt.Errorf("%s returned an invalid video task ID", name)
	}
	return &SubmitResult{TaskID: id}, nil
}

func videoURL(value string) bool {
	u, err := url.Parse(value)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Hostname() != "" && u.User == nil
}

func firstFrame(r media.JobRequest, dataAllowed bool) (string, error) {
	image := strings.TrimSpace(r.InputImageURL)
	if len(r.ReferenceURLs) == 1 && image == "" {
		image = strings.TrimSpace(r.ReferenceURLs[0])
	} else if len(r.ReferenceURLs) > 0 {
		return "", invalidVideo("choose a single first frame")
	}
	if image == "" || videoURL(image) {
		return image, nil
	}
	if dataAllowed && (strings.HasPrefix(image, "data:image/png;base64,") || strings.HasPrefix(image, "data:image/jpeg;base64,") || strings.HasPrefix(image, "data:image/webp;base64,")) {
		return image, nil
	}
	return "", invalidVideo("use one HTTP(S) image URL accepted by this provider")
}

func videoStatus(providerName, state, message, output string) (*PollResult, error) {
	switch strings.ToLower(strings.TrimSpace(state)) {
	case "queued", "pending", "throttled", "starting", "dreaming", "running", "in_progress", "processing":
		return &PollResult{State: media.StatusRunning}, nil
	case "succeeded", "completed":
		if !videoURL(output) {
			return nil, fmt.Errorf("%s completed without a usable video URL", providerName)
		}
		return &PollResult{State: media.StatusSucceeded, MediaURLs: []string{output}, ContentType: "video/mp4", Extension: ".mp4"}, nil
	case "failed", "error", "rejected":
		if strings.TrimSpace(message) == "" {
			message = providerName + " video failed"
		}
		return &PollResult{State: media.StatusFailed, Error: message}, nil
	case "cancelled", "canceled", "aborted", "deleted":
		return &PollResult{State: media.StatusCancelled}, nil
	default:
		return nil, fmt.Errorf("%s returned an unknown video status %q", providerName, state)
	}
}

// Retry only safe GETs. A 429 on a submission is surfaced to the caller.
func (e *HTTPError) Retryable() bool {
	return e.StatusCode == http.StatusTooManyRequests || e.StatusCode == http.StatusRequestTimeout || e.StatusCode >= 500
}
