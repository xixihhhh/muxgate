package media

import "time"

// Project represents an isolated multi-tenant project with independent USD budget quotas and optional auth.
type Project struct {
	ID              string    `json:"id"`
	Name            string    `json:"name"`
	DailyLimitUSD   float64   `json:"daily_limit_usd"`
	MonthlyLimitUSD float64   `json:"monthly_limit_usd"`
	PerJobLimitUSD  float64   `json:"per_job_limit_usd"`
	APIKey          string    `json:"api_key,omitempty"`
	APIKeys         []string  `json:"api_keys,omitempty"`
	KeyDigests      []string  `json:"-"`
	WebhookURL      string    `json:"webhook_url,omitempty"`
	WebhookSecret   string    `json:"webhook_secret,omitempty"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
}

func (p *Project) HasKey() bool {
	return p.APIKey != "" || len(p.APIKeys) > 0 || len(p.KeyDigests) > 0
}

// ProjectSummary combines project configuration with its live isolated budget & savings telemetry.
type ProjectSummary struct {
	ID              string       `json:"id"`
	Name            string       `json:"name"`
	DailyLimitUSD   float64      `json:"daily_limit_usd"`
	MonthlyLimitUSD float64      `json:"monthly_limit_usd"`
	PerJobLimitUSD  float64      `json:"per_job_limit_usd"`
	HasAPIKey       bool         `json:"has_api_key"`
	WebhookURL      string       `json:"webhook_url,omitempty"`
	CreatedAt       time.Time    `json:"created_at"`
	UpdatedAt       time.Time    `json:"updated_at"`
	Budget          BudgetStatus `json:"budget"`
}

// WebhookDelivery records a single HMAC-signed async webhook dispatch with retry telemetry.
type WebhookDelivery struct {
	ID          string     `json:"id"`
	Event       string     `json:"event"`
	TargetURL   string     `json:"target_url"`
	JobID       string     `json:"job_id,omitempty"`
	BatchID     string     `json:"batch_id,omitempty"`
	ProjectID   string     `json:"project_id"`
	Signed      bool       `json:"signed"`
	Signature   string     `json:"signature,omitempty"`
	Status      string     `json:"status"` // "pending" | "retrying" | "delivered" | "failed"
	Attempts    int        `json:"attempts"`
	MaxAttempts int        `json:"max_attempts"`
	StatusCode  int        `json:"status_code,omitempty"`
	Error       string     `json:"error,omitempty"`
	LatencyMS   int64      `json:"latency_ms,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
	UpdatedAt   time.Time  `json:"updated_at"`
	DeliveredAt *time.Time `json:"delivered_at,omitempty"`
}

type BatchStatus string

const (
	BatchStatusQueued    BatchStatus = "queued"
	BatchStatusRunning   BatchStatus = "running"
	BatchStatusCompleted BatchStatus = "completed"
	BatchStatusPartial   BatchStatus = "partial"
	BatchStatusFailed    BatchStatus = "failed"
)

func (s BatchStatus) IsTerminal() bool {
	return s == BatchStatusCompleted || s == BatchStatusPartial || s == BatchStatusFailed
}

// BatchItemRequest describes a single item inside a media batch submission.
type BatchItemRequest struct {
	ID      string     `json:"id,omitempty"`
	Title   string     `json:"title,omitempty"`
	Request JobRequest `json:"request"`
}

// BatchRequest submits multiple jobs with bounded worker concurrency and a hard batch USD breaker.
type BatchRequest struct {
	Name           string             `json:"name,omitempty"`
	ProjectID      string             `json:"project_id,omitempty"`
	Concurrency    int                `json:"concurrency,omitempty"` // 1..16
	MaxCostUSD     *float64           `json:"max_cost_usd,omitempty"`
	DefaultModel   string             `json:"default_model,omitempty"`
	FallbackModels []string           `json:"fallback_models,omitempty"`
	WebhookURL     string             `json:"webhook_url,omitempty"`
	WebhookSecret  string             `json:"webhook_secret,omitempty"`
	Wait           bool               `json:"wait,omitempty"`
	Items          []BatchItemRequest `json:"items"`
}

// BatchItem tracks the runtime result of a single item in a Batch.
type BatchItem struct {
	DurationSec  float64   `json:"duration_sec,omitempty"`
	Modality     Modality  `json:"modality,omitempty"`
	Index        int       `json:"index"`
	ID           string    `json:"id"`
	Title        string    `json:"title,omitempty"`
	JobID        string    `json:"job_id,omitempty"`
	Status       JobStatus `json:"status"`
	Model        string    `json:"model,omitempty"`
	Provider     string    `json:"provider,omitempty"`
	CacheHit     bool      `json:"cache_hit,omitempty"`
	FallbackUsed bool      `json:"fallback_used,omitempty"`
	EstimatedUSD float64   `json:"estimated_usd"`
	CostUSD      float64   `json:"cost_usd"`
	SavedUSD     float64   `json:"saved_usd"`
	AssetURL     string    `json:"asset_url,omitempty"`
	AssetID      string    `json:"asset_id,omitempty"`
	SHA256       string    `json:"sha256,omitempty"`
	Error        string    `json:"error,omitempty"`
	LatencyMS    int64     `json:"latency_ms,omitempty"`
}

// Batch is the persistent state for a multi-item or shot-manifest.json batch execution.
type Batch struct {
	ID               string        `json:"id"`
	Name             string        `json:"name,omitempty"`
	ProjectID        string        `json:"project_id"`
	Source           string        `json:"source"` // "batch" | "shot-manifest"
	Status           BatchStatus   `json:"status"`
	Concurrency      int           `json:"concurrency"`
	MaxCostUSD       *float64      `json:"max_cost_usd,omitempty"`
	BudgetTripped    bool          `json:"budget_tripped,omitempty"`
	Total            int           `json:"total"`
	Completed        int           `json:"completed"`
	Succeeded        int           `json:"succeeded"`
	Failed           int           `json:"failed"`
	Cached           int           `json:"cached"`
	EstimatedUSD     float64       `json:"estimated_usd"`
	CostUSD          float64       `json:"cost_usd"`
	SavedUSD         float64       `json:"saved_usd"`
	Items            []BatchItem   `json:"items"`
	WebhookURL       string        `json:"webhook_url,omitempty"`
	WebhookSent      bool          `json:"webhook_sent,omitempty"`
	SourceManifest   *ShotManifest `json:"source_manifest,omitempty"`
	ResolvedManifest *ShotManifest `json:"resolved_manifest,omitempty"`
	CreatedAt        time.Time     `json:"created_at"`
	UpdatedAt        time.Time     `json:"updated_at"`
	CompletedAt      *time.Time    `json:"completed_at,omitempty"`
	LatencyMS        int64         `json:"latency_ms,omitempty"`
}

// ShotManifest represents the cross-repo Open AI Video Suite `shot-manifest.json` v1.0 schema
// shared with ClipForge, HotClip, Dramake, and CutBridge.
type ShotManifest struct {
	Source        any                 `json:"source,omitempty"`
	Extensions    map[string]any      `json:"extensions,omitempty"`
	Warnings      []any               `json:"warnings,omitempty"`
	SchemaVersion string              `json:"schema_version"`
	SourceTool    string              `json:"source_tool,omitempty"`
	GeneratedAt   string              `json:"generated_at,omitempty"`
	CreatedAt     string              `json:"created_at,omitempty"`
	ProjectID     string              `json:"project_id,omitempty"`
	Title         string              `json:"title,omitempty"`
	FPS           float64             `json:"fps,omitempty"`
	AspectRatio   string              `json:"aspect_ratio,omitempty"`
	Tracks        []ShotManifestTrack `json:"tracks,omitempty"`
	Shots         []ShotManifestShot  `json:"shots"`
	Metadata      map[string]any      `json:"metadata,omitempty"`
}

type ShotManifestTrack struct {
	ID       string         `json:"id"`
	Kind     string         `json:"kind"`
	Name     string         `json:"name,omitempty"`
	Label    string         `json:"label,omitempty"`
	Role     string         `json:"role,omitempty"`
	URI      string         `json:"uri,omitempty"`
	Volume   *float64       `json:"volume,omitempty"`
	Muted    bool           `json:"muted,omitempty"`
	Language string         `json:"language,omitempty"`
	Metadata map[string]any `json:"metadata,omitempty"`
}

type ShotManifestSubtitle struct {
	StartS   float64 `json:"start_s"`
	EndS     float64 `json:"end_s"`
	Text     string  `json:"text"`
	Speaker  string  `json:"speaker,omitempty"`
	Language string  `json:"language,omitempty"`
}

type ShotManifestShot struct {
	TrackID           string                 `json:"track_id,omitempty"`
	Kind              string                 `json:"kind,omitempty"`
	MediaKind         string                 `json:"media_kind,omitempty"`
	Extensions        map[string]any         `json:"extensions,omitempty"`
	ID                string                 `json:"id"`
	Title             string                 `json:"title,omitempty"`
	SourceURI         string                 `json:"source_uri"`
	SourceInS         float64                `json:"source_in_s"`
	SourceOutS        float64                `json:"source_out_s"`
	TimelineInS       float64                `json:"timeline_in_s"`
	TimelineOutS      float64                `json:"timeline_out_s"`
	Speed             float64                `json:"speed,omitempty"`
	TransitionIn      *string                `json:"transition_in"`
	TransitionOut     *string                `json:"transition_out"`
	Prompt            *string                `json:"prompt"`
	Hook              *string                `json:"hook"`
	Score             *float64               `json:"score"`
	Subtitles         []ShotManifestSubtitle `json:"subtitles,omitempty"`
	Model             string                 `json:"model,omitempty"`
	Resolution        string                 `json:"resolution,omitempty"`
	Audio             *bool                  `json:"audio,omitempty"`
	Seed              *int64                 `json:"seed,omitempty"`
	ReferenceAssetIDs []string               `json:"reference_asset_ids,omitempty"`
	Metadata          map[string]any         `json:"metadata,omitempty"`
}

// ManifestBatchRequest wraps a shot-manifest.json v1.0 with gateway execution controls.
type ManifestBatchRequest struct {
	Manifest       ShotManifest `json:"manifest"`
	Name           string       `json:"name,omitempty"`
	ProjectID      string       `json:"project_id,omitempty"`
	Model          string       `json:"model,omitempty"`
	Resolution     string       `json:"resolution,omitempty"`
	Audio          bool         `json:"audio,omitempty"`
	Concurrency    int          `json:"concurrency,omitempty"`
	MaxCostUSD     *float64     `json:"max_cost_usd,omitempty"`
	FallbackModels []string     `json:"fallback_models,omitempty"`
	WebhookURL     string       `json:"webhook_url,omitempty"`
	WebhookSecret  string       `json:"webhook_secret,omitempty"`
	Cache          CachePolicy  `json:"cache,omitempty"`
	Wait           bool         `json:"wait,omitempty"`
}

// ProviderStats captures per-provider runtime telemetry aggregated from persisted job attempts & ledger.
type ProviderStats struct {
	Provider           string  `json:"provider"`
	Configured         bool    `json:"configured"`
	Local              bool    `json:"local"`
	ModelsCount        int     `json:"models_count"`
	Requests           int64   `json:"requests"`
	Succeeded          int64   `json:"succeeded"`
	Failed             int64   `json:"failed"`
	CacheHits          int64   `json:"cache_hits"`
	SuccessRatePct     float64 `json:"success_rate_pct"`
	P50LatencyMS       int64   `json:"p50_latency_ms"`
	P95LatencyMS       int64   `json:"p95_latency_ms"`
	AvgLatencyMS       int64   `json:"avg_latency_ms"`
	SpendUSD           float64 `json:"spend_usd"`
	SavedUSD           float64 `json:"saved_usd"`
	FallbackRecoveries int64   `json:"fallback_recoveries"`
	FallbacksTriggered int64   `json:"fallbacks_triggered"`
}

// SSEEvent represents a single Server-Sent Event broadcast on /v1/events.
type SSEEvent struct {
	ID        string    `json:"id"`
	Type      string    `json:"type"`
	ProjectID string    `json:"project_id,omitempty"`
	Timestamp time.Time `json:"timestamp"`
	Data      any       `json:"data"`
}
