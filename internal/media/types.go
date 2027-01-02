package media

import "time"

type Modality string

const (
	ModalityVideo Modality = "video"
	ModalityImage Modality = "image"
	ModalityAudio Modality = "audio"
)

type JobStatus string

const (
	StatusQueued    JobStatus = "queued"
	StatusRunning   JobStatus = "running"
	StatusMirroring JobStatus = "mirroring"
	StatusSucceeded JobStatus = "succeeded"
	StatusFailed    JobStatus = "failed"
	StatusCancelled JobStatus = "cancelled"
)

func (s JobStatus) IsTerminal() bool {
	return s == StatusSucceeded || s == StatusFailed || s == StatusCancelled
}

type CachePolicy string

const (
	CacheDefault CachePolicy = "default"
	CacheBypass  CachePolicy = "bypass"
	CacheRefresh CachePolicy = "refresh"
	CacheOnly    CachePolicy = "only"
)

type Mode string

const (
	ModeLive   Mode = "live"
	ModeVCR    Mode = "vcr"
	ModeDryRun Mode = "dry-run"
)

// JobRequest represents a unified multimodal media generation request.
type JobRequest struct {
	Model             string         `json:"model"`
	Provider          string         `json:"provider,omitempty"`
	Modality          Modality       `json:"modality,omitempty"`
	Prompt            string         `json:"prompt"`
	NegativePrompt    string         `json:"negative_prompt,omitempty"`
	Seed              *int64         `json:"seed,omitempty"`
	DurationSec       float64        `json:"duration_sec,omitempty"`
	Resolution        string         `json:"resolution,omitempty"`
	AspectRatio       string         `json:"aspect_ratio,omitempty"`
	Audio             bool           `json:"audio,omitempty"`
	Voice             string         `json:"voice,omitempty"`
	Speed             float64        `json:"speed,omitempty"`
	Format            string         `json:"format,omitempty"`
	Count             int            `json:"count,omitempty"`
	ReferenceURLs     []string       `json:"reference_urls,omitempty"`
	ReferenceAssetIDs []string       `json:"reference_asset_ids,omitempty"`
	InputImageURL     string         `json:"input_image_url,omitempty"`
	ExtraParams       map[string]any `json:"extra_params,omitempty"`

	// Gateway orchestration controls
	ProjectID      string      `json:"project_id,omitempty"`
	Cache          CachePolicy `json:"cache,omitempty"`
	IdempotencyKey string      `json:"idempotency_key,omitempty"`
	WebhookURL     string      `json:"webhook_url,omitempty"`
	WebhookSecret  string      `json:"webhook_secret,omitempty"`
	FallbackModels []string    `json:"fallback_models,omitempty"`
	MaxCostUSD     *float64    `json:"max_cost_usd,omitempty"`
	Wait           bool        `json:"wait,omitempty"`
	ModeOverride   Mode        `json:"mode,omitempty"`
}

// Asset represents a locally mirrored (and optionally S3-mirrored) or uploaded content-addressed media artifact.
type Asset struct {
	ID          string    `json:"id"`
	SHA256      string    `json:"sha256"`
	Modality    Modality  `json:"modality"`
	ContentType string    `json:"content_type"`
	Extension   string    `json:"extension"`
	SizeBytes   int64     `json:"size_bytes"`
	LocalPath   string    `json:"local_path"`
	URL         string    `json:"url"`
	S3URL       string    `json:"s3_url,omitempty"`
	SourceURL   string    `json:"source_url,omitempty"`
	Source      string    `json:"source,omitempty"` // "generated" | "upload"
	Filename    string    `json:"filename,omitempty"`
	ProjectID   string    `json:"project_id,omitempty"`
	Model       string    `json:"model,omitempty"`
	Provider    string    `json:"provider,omitempty"`
	Prompt      string    `json:"prompt,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
}

// Attempt records each provider attempt along a fallback chain.
type Attempt struct {
	Provider     string  `json:"provider"`
	Model        string  `json:"model"`
	RemoteTaskID string  `json:"remote_task_id,omitempty"`
	Status       string  `json:"status"`
	Error        string  `json:"error,omitempty"`
	EstimatedUSD float64 `json:"estimated_usd"`
	LatencyMS    int64   `json:"latency_ms"`
}

// Job is the persistent record for an async multimodal generation request.
type Job struct {
	ID             string     `json:"id"`
	ProjectID      string     `json:"project_id"`
	BatchID        string     `json:"batch_id,omitempty"`
	Status         JobStatus  `json:"status"`
	Mode           Mode       `json:"mode"`
	Provider       string     `json:"provider"`
	Model          string     `json:"model"`
	RequestedModel string     `json:"requested_model"`
	Modality       Modality   `json:"modality"`
	CacheKey       string     `json:"cache_key"`
	IdempotencyKey string     `json:"idempotency_key,omitempty"`
	RemoteTaskID   string     `json:"remote_task_id,omitempty"`
	CacheHit       bool       `json:"cache_hit"`
	VCRReplayed    bool       `json:"vcr_replayed"`
	FallbackUsed   bool       `json:"fallback_used"`
	DryRun         bool       `json:"dry_run"`
	Request        JobRequest `json:"request"`

	EstimatedUSD float64 `json:"estimated_usd"`
	CostUSD      float64 `json:"cost_usd"`
	SavedUSD     float64 `json:"saved_usd"`

	Assets      []Asset   `json:"assets,omitempty"`
	Attempts    []Attempt `json:"attempts,omitempty"`
	Error       string    `json:"error,omitempty"`
	ErrorCode   string    `json:"error_code,omitempty"`
	WebhookURL  string    `json:"webhook_url,omitempty"`
	WebhookSent bool      `json:"webhook_sent,omitempty"`

	CreatedAt   time.Time  `json:"created_at"`
	UpdatedAt   time.Time  `json:"updated_at"`
	AcceptedAt  *time.Time `json:"accepted_at,omitempty"`
	CompletedAt *time.Time `json:"completed_at,omitempty"`
	LatencyMS   int64      `json:"latency_ms,omitempty"`
}

// EstimateRequest represents a pre-flight cost estimate query.
type EstimateRequest struct {
	Model       string   `json:"model"`
	Modality    Modality `json:"modality,omitempty"`
	Prompt      string   `json:"prompt,omitempty"`
	DurationSec float64  `json:"duration_sec,omitempty"`
	Resolution  string   `json:"resolution,omitempty"`
	AspectRatio string   `json:"aspect_ratio,omitempty"`
	Audio       bool     `json:"audio,omitempty"`
	Count       int      `json:"count,omitempty"`
	Characters  int      `json:"characters,omitempty"`
	Compare     bool     `json:"compare,omitempty"`
}

// EstimateItem describes the cost breakdown for one model.
type EstimateItem struct {
	Model           string   `json:"model"`
	Provider        string   `json:"provider"`
	DisplayName     string   `json:"display_name"`
	Modality        Modality `json:"modality"`
	EstimatedUSD    float64  `json:"estimated_usd"`
	UnitPriceUSD    float64  `json:"unit_price_usd"`
	Unit            string   `json:"unit"`
	Multiplier      float64  `json:"multiplier"`
	Breakdown       string   `json:"breakdown"`
	Configured      bool     `json:"configured"`
	Local           bool     `json:"local"`
	Status          string   `json:"status,omitempty"`
	LicenseTier     string   `json:"license_tier,omitempty"`
	Replacement     string   `json:"replacement,omitempty"`
	DeprecationNote string   `json:"deprecation_note,omitempty"`
	AsOf            string   `json:"as_of,omitempty"`
}

// EstimateResponse returns the primary estimate plus optional cross-provider comparisons.
type EstimateResponse struct {
	Primary         EstimateItem   `json:"primary"`
	Comparisons     []EstimateItem `json:"comparisons,omitempty"`
	Currency        string         `json:"currency"`
	PricingNote     string         `json:"pricing_note,omitempty"`
	Status          string         `json:"status,omitempty"`
	LicenseTier     string         `json:"license_tier,omitempty"`
	Replacement     string         `json:"replacement,omitempty"`
	DeprecationNote string         `json:"deprecation_note,omitempty"`
	Warning         string         `json:"warning,omitempty"`
}

// BudgetStatus reports live spend, savings, and remaining caps.
type BudgetStatus struct {
	ProjectID           string  `json:"project_id,omitempty"`
	DailyLimitUSD       float64 `json:"daily_limit_usd"`
	MonthlyLimitUSD     float64 `json:"monthly_limit_usd"`
	PerJobLimitUSD      float64 `json:"per_job_limit_usd"`
	DailySpentUSD       float64 `json:"daily_spent_usd"`
	MonthlySpentUSD     float64 `json:"monthly_spent_usd"`
	TotalSpentUSD       float64 `json:"total_spent_usd"`
	ReservedUSD         float64 `json:"reserved_usd"`
	DailyRemainingUSD   float64 `json:"daily_remaining_usd"`
	MonthlyRemainingUSD float64 `json:"monthly_remaining_usd"`
	SavedUSD            float64 `json:"saved_usd"`
	CacheHits           int64   `json:"cache_hits"`
	CacheMisses         int64   `json:"cache_misses"`
	CacheHitRate        float64 `json:"cache_hit_rate"`
	TotalJobs           int64   `json:"total_jobs"`
	VCRReplays          int64   `json:"vcr_replays"`
	DryRunJobs          int64   `json:"dry_run_jobs"`
	BudgetRejections    int64   `json:"budget_rejections"`
	FallbackRecoveries  int64   `json:"fallback_recoveries"`
}
