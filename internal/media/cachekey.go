package media

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strings"
)

type canonicalCachePayload struct {
	ProjectID      string         `json:"project_id,omitempty"`
	Mode           Mode           `json:"mode,omitempty"`
	InputHash      string         `json:"input_hash,omitempty"`
	Fallbacks      []string       `json:"fallbacks,omitempty"`
	Provider       string         `json:"provider"`
	Model          string         `json:"model"`
	Modality       Modality       `json:"modality"`
	Prompt         string         `json:"prompt"`
	NegativePrompt string         `json:"negative_prompt,omitempty"`
	Seed           *int64         `json:"seed,omitempty"`
	DurationSec    float64        `json:"duration_sec,omitempty"`
	Resolution     string         `json:"resolution,omitempty"`
	AspectRatio    string         `json:"aspect_ratio,omitempty"`
	Audio          bool           `json:"audio,omitempty"`
	Voice          string         `json:"voice,omitempty"`
	Speed          float64        `json:"speed,omitempty"`
	Format         string         `json:"format,omitempty"`
	Count          int            `json:"count,omitempty"`
	RefHashes      []string       `json:"ref_hashes,omitempty"`
	ExtraParams    map[string]any `json:"extra_params,omitempty"`
}

// NormalizeReferenceDigest converts an asset reference (URL, /assets/asset_<sha256>, or asset_<sha256>)
// into a deterministic content digest so jobs referencing uploaded content-addressed assets
// get identical cross-provider cache keys regardless of host or URL path format.
func NormalizeReferenceDigest(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if sha := extractAssetSHA256(trimmed); sha != "" {
		return "sha256:" + sha
	}
	return HashString(trimmed)
}

func extractAssetSHA256(s string) string {
	// Strip query/fragment if present
	if idx := strings.IndexAny(s, "?#"); idx >= 0 {
		s = s[:idx]
	}
	idx := strings.LastIndex(s, "asset_")
	if idx < 0 {
		return ""
	}
	cand := s[idx+len("asset_"):]
	// Strip optional file extension (e.g. asset_<64hex>.png)
	if dot := strings.IndexByte(cand, '.'); dot >= 0 {
		cand = cand[:dot]
	}
	if len(cand) != 64 {
		return ""
	}
	for i := 0; i < len(cand); i++ {
		c := cand[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return ""
		}
	}
	return strings.ToLower(cand)
}

// ComputeCacheKey computes a deterministic SHA-256 content-addressed cache key
// over the normalized semantic parameters of a generation request.
// Note: Go's encoding/json deterministically sorts map keys.
func ComputeCacheKey(provider string, req JobRequest) string {
	refs := make([]string, 0, len(req.ReferenceURLs)+len(req.ReferenceAssetIDs)+1)
	seen := make(map[string]struct{})
	addRef := func(r string) {
		d := NormalizeReferenceDigest(r)
		if d == "" {
			return
		}
		if _, ok := seen[d]; !ok {
			seen[d] = struct{}{}
			refs = append(refs, d)
		}
	}

	for _, r := range req.ReferenceURLs {
		addRef(r)
	}
	for _, id := range req.ReferenceAssetIDs {
		addRef(id)
	}
	slices.Sort(refs)

	count := req.Count
	if count <= 0 {
		count = 1
	}

	payload := canonicalCachePayload{
		ProjectID:      strings.TrimSpace(req.ProjectID),
		Mode:           req.ModeOverride,
		InputHash:      NormalizeReferenceDigest(req.InputImageURL),
		Fallbacks:      req.FallbackModels,
		Provider:       strings.ToLower(strings.TrimSpace(provider)),
		Model:          strings.ToLower(strings.TrimSpace(req.Model)),
		Modality:       req.Modality,
		Prompt:         strings.TrimSpace(req.Prompt),
		NegativePrompt: strings.TrimSpace(req.NegativePrompt),
		Seed:           req.Seed,
		DurationSec:    req.DurationSec,
		Resolution:     strings.ToLower(strings.TrimSpace(req.Resolution)),
		AspectRatio:    strings.TrimSpace(req.AspectRatio),
		Audio:          req.Audio,
		Voice:          strings.TrimSpace(req.Voice),
		Speed:          req.Speed,
		Format:         strings.ToLower(strings.TrimSpace(req.Format)),
		Count:          count,
		RefHashes:      refs,
		ExtraParams:    req.ExtraParams,
	}

	b, _ := json.Marshal(payload)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// HashString returns the hex-encoded SHA-256 digest of s.
func HashString(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// HashBytes returns the hex-encoded SHA-256 digest of data.
func HashBytes(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
