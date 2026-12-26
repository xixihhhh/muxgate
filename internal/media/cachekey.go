package media

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strings"
)

type canonicalCachePayload struct {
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

// ComputeCacheKey computes a deterministic SHA-256 content-addressed cache key
// over the normalized semantic parameters of a generation request.
// Note: Go's encoding/json deterministically sorts map keys.
func ComputeCacheKey(provider string, req JobRequest) string {
	refs := make([]string, 0, len(req.ReferenceURLs)+1)
	if strings.TrimSpace(req.InputImageURL) != "" {
		refs = append(refs, HashString(strings.TrimSpace(req.InputImageURL)))
	}
	for _, r := range req.ReferenceURLs {
		trimmed := strings.TrimSpace(r)
		if trimmed != "" {
			refs = append(refs, HashString(trimmed))
		}
	}
	slices.Sort(refs)

	count := req.Count
	if count <= 0 {
		count = 1
	}

	payload := canonicalCachePayload{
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
