package provider

import (
	"context"
	"time"

	"github.com/xixihhhh/muxgate/internal/media"
)

// MockAdapter is a zero-key built-in provider that simulates async media generation
// and returns valid deterministic PNG / WAV / MP4 artifacts.
type MockAdapter struct {
	latency time.Duration
}

func NewMock(latency time.Duration) *MockAdapter {
	if latency <= 0 {
		latency = 10 * time.Millisecond
	}
	return &MockAdapter{latency: latency}
}

func (a *MockAdapter) Name() string     { return "mock" }
func (a *MockAdapter) Configured() bool { return true }
func (a *MockAdapter) Health() HealthInfo {
	return HealthInfo{Name: a.Name(), Configured: true, Local: true, BaseURL: "local://mock", AuthMode: "Built-in (zero-key)"}
}

func (a *MockAdapter) Submit(ctx context.Context, req *ProviderRequest) (*SubmitResult, error) {
	select {
	case <-time.After(a.latency):
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	data, ct, ext := media.GenerateSyntheticMedia(req.Model.Modality, req.CacheKey, req.Model.ID, req.Request.Prompt)
	return &SubmitResult{
		TaskID:      "mock_" + req.JobID,
		Done:        true,
		MediaBytes:  data,
		ContentType: ct,
		Extension:   ext,
	}, nil
}

func (a *MockAdapter) Poll(_ context.Context, _ *SubmitResult, _ *ProviderRequest) (*PollResult, error) {
	return &PollResult{State: media.StatusSucceeded}, nil
}

func (a *MockAdapter) Cancel(_ context.Context, _ *SubmitResult) error { return nil }
