package catalog

import (
	_ "embed"
	"fmt"
	"math"
	"os"
	"slices"
	"strings"

	"github.com/xixihhhh/muxgate/internal/media"
	"gopkg.in/yaml.v3"
)

//go:embed pricing.yaml
var defaultPricingYAML []byte

// Model lifecycle status values.
const (
	StatusActive     = "active"
	StatusLegacy     = "legacy"
	StatusDeprecated = "deprecated"
)

// Model commercial licensing tier values.
const (
	LicenseCommercialAPI        = "commercial-api"
	LicenseOpenWeightsApache2   = "open-weights-apache2"
	LicenseOpenWeightsCommunity = "open-weights-community"
	LicenseLocalDemo            = "local-demo"
)

// ModelSpec defines declarative capabilities, pricing rules, and lifecycle metadata for one model.
type ModelSpec struct {
	ID                    string             `yaml:"id" json:"id"`
	Provider              string             `yaml:"provider" json:"provider"`
	UpstreamModel         string             `yaml:"upstream_model" json:"upstream_model"`
	DisplayName           string             `yaml:"display_name" json:"display_name"`
	Modality              media.Modality     `yaml:"modality" json:"modality"`
	Unit                  string             `yaml:"unit" json:"unit"` // second | image | 1k_chars | job
	UnitPriceUSD          float64            `yaml:"unit_price_usd" json:"unit_price_usd"`
	DefaultDurationSec    float64            `yaml:"default_duration_sec,omitempty" json:"default_duration_sec,omitempty"`
	MaxDurationSec        float64            `yaml:"max_duration_sec,omitempty" json:"max_duration_sec,omitempty"`
	SupportsAudio         bool               `yaml:"supports_audio,omitempty" json:"supports_audio,omitempty"`
	AudioMultiplier       float64            `yaml:"audio_multiplier,omitempty" json:"audio_multiplier,omitempty"`
	ResolutionMultipliers map[string]float64 `yaml:"resolution_multipliers,omitempty" json:"resolution_multipliers,omitempty"`
	Local                 bool               `yaml:"local,omitempty" json:"local,omitempty"`
	Status                string             `yaml:"status,omitempty" json:"status,omitempty"`
	LicenseTier           string             `yaml:"license_tier,omitempty" json:"license_tier,omitempty"`
	Replacement           string             `yaml:"replacement,omitempty" json:"replacement,omitempty"`
	DeprecationNote       string             `yaml:"deprecation_note,omitempty" json:"deprecation_note,omitempty"`
	AsOf                  string             `yaml:"as_of,omitempty" json:"as_of,omitempty"`
	Aliases               []string           `yaml:"aliases,omitempty" json:"aliases,omitempty"`
	Tags                  []string           `yaml:"tags,omitempty" json:"tags,omitempty"`
}

// Warning returns a user-facing deprecation warning when the model is deprecated.
func (m ModelSpec) Warning() string {
	if strings.ToLower(strings.TrimSpace(m.Status)) != StatusDeprecated {
		return ""
	}
	note := strings.TrimSpace(m.DeprecationNote)
	repl := strings.TrimSpace(m.Replacement)
	switch {
	case note != "" && repl != "" && !strings.Contains(strings.ToLower(note), strings.ToLower(repl)):
		return fmt.Sprintf("DEPRECATED (%s): %s Recommended replacement: %s.", m.ID, note, repl)
	case note != "":
		return fmt.Sprintf("DEPRECATED (%s): %s", m.ID, note)
	case repl != "":
		return fmt.Sprintf("DEPRECATED (%s): model is deprecated; migrate to %s.", m.ID, repl)
	default:
		return fmt.Sprintf("DEPRECATED (%s): model is deprecated.", m.ID)
	}
}

// FileSchema represents the YAML schema of pricing.yaml / providers.yaml.
type FileSchema struct {
	Version  string      `yaml:"version" json:"version"`
	Currency string      `yaml:"currency" json:"currency"`
	Note     string      `yaml:"note" json:"note"`
	Models   []ModelSpec `yaml:"models" json:"models"`
}

// Catalog holds the merged built-in and user-overridden model definitions.
type Catalog struct {
	Version  string
	Currency string
	Note     string
	models   []ModelSpec
	byID     map[string]ModelSpec
	aliases  map[string]string
}

// LoadDefault loads the embedded pricing.yaml catalog.
func LoadDefault() (*Catalog, error) {
	return LoadFromBytes(defaultPricingYAML)
}

// LoadWithOverride loads the embedded catalog and optionally merges a user YAML file on top.
func LoadWithOverride(overridePath string) (*Catalog, error) {
	c, err := LoadDefault()
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(overridePath) == "" {
		return c, nil
	}
	b, err := os.ReadFile(overridePath)
	if err != nil {
		return nil, fmt.Errorf("read catalog override %s: %w", overridePath, err)
	}
	var extra FileSchema
	if err := yaml.Unmarshal(b, &extra); err != nil {
		return nil, fmt.Errorf("parse catalog override %s: %w", overridePath, err)
	}
	for _, m := range extra.Models {
		c.Upsert(m)
	}
	return c, nil
}

// LoadFromBytes parses a YAML catalog.
func LoadFromBytes(data []byte) (*Catalog, error) {
	var schema FileSchema
	if err := yaml.Unmarshal(data, &schema); err != nil {
		return nil, fmt.Errorf("parse pricing catalog: %w", err)
	}
	if schema.Currency == "" {
		schema.Currency = "USD"
	}
	c := &Catalog{
		Version:  schema.Version,
		Currency: schema.Currency,
		Note:     schema.Note,
		byID:     make(map[string]ModelSpec),
		aliases:  make(map[string]string),
	}
	for _, m := range schema.Models {
		c.Upsert(m)
	}
	return c, nil
}

// Upsert inserts or replaces a model spec in the catalog.
func (c *Catalog) Upsert(m ModelSpec) {
	key := strings.ToLower(strings.TrimSpace(m.ID))
	if key == "" {
		return
	}
	if m.UpstreamModel == "" {
		m.UpstreamModel = m.ID
	}
	if m.DisplayName == "" {
		m.DisplayName = m.ID
	}
	if m.AudioMultiplier <= 0 {
		m.AudioMultiplier = 1.0
	}
	m.Status = strings.ToLower(strings.TrimSpace(m.Status))
	if m.Status == "" {
		m.Status = StatusActive
	}
	m.LicenseTier = strings.ToLower(strings.TrimSpace(m.LicenseTier))
	if strings.TrimSpace(m.AsOf) == "" && strings.TrimSpace(c.Version) != "" {
		m.AsOf = strings.TrimSpace(c.Version)
	}
	if _, exists := c.byID[key]; exists {
		for i := range c.models {
			if strings.ToLower(c.models[i].ID) == key {
				c.models[i] = m
				break
			}
		}
	} else {
		c.models = append(c.models, m)
	}
	c.byID[key] = m
	for _, a := range m.Aliases {
		ak := strings.ToLower(strings.TrimSpace(a))
		if ak != "" {
			c.aliases[ak] = key
		}
	}
}

// Resolve looks up a model by canonical ID or alias (case-insensitive).
func (c *Catalog) Resolve(name string) (ModelSpec, bool) {
	key := strings.ToLower(strings.TrimSpace(name))
	if m, ok := c.byID[key]; ok {
		return m, true
	}
	if canonical, ok := c.aliases[key]; ok {
		m, ok := c.byID[canonical]
		return m, ok
	}
	return ModelSpec{}, false
}

// List returns all models, optionally filtered by modality.
func (c *Catalog) List(modality media.Modality) []ModelSpec {
	out := make([]ModelSpec, 0, len(c.models))
	for _, m := range c.models {
		if modality != "" && m.Modality != modality {
			continue
		}
		out = append(out, m)
	}
	return out
}

// Estimate computes the pre-flight cost estimate for a request, optionally including
// cross-provider comparisons within the same modality.
func (c *Catalog) Estimate(req media.EstimateRequest, isConfigured func(provider string) bool) (*media.EstimateResponse, error) {
	spec, ok := c.Resolve(req.Model)
	if !ok {
		return nil, fmt.Errorf("unknown model %q", req.Model)
	}
	primary := c.estimateModel(spec, req, isConfigured)
	resp := &media.EstimateResponse{
		Primary:         primary,
		Currency:        c.Currency,
		PricingNote:     c.Note,
		Status:          spec.Status,
		LicenseTier:     spec.LicenseTier,
		Replacement:     spec.Replacement,
		DeprecationNote: spec.DeprecationNote,
		Warning:         spec.Warning(),
	}
	if req.Compare {
		peers := c.List(spec.Modality)
		comps := make([]media.EstimateItem, 0, len(peers))
		for _, peer := range peers {
			if peer.ID == spec.ID {
				continue
			}
			comps = append(comps, c.estimateModel(peer, req, isConfigured))
		}
		slices.SortFunc(comps, func(a, b media.EstimateItem) int {
			if a.EstimatedUSD < b.EstimatedUSD {
				return -1
			}
			if a.EstimatedUSD > b.EstimatedUSD {
				return 1
			}
			return strings.Compare(a.Model, b.Model)
		})
		resp.Comparisons = comps
	}
	return resp, nil
}

func (c *Catalog) estimateModel(spec ModelSpec, req media.EstimateRequest, isConfigured func(provider string) bool) media.EstimateItem {
	count := req.Count
	if count <= 0 {
		count = 1
	}

	resKey := strings.ToLower(strings.TrimSpace(req.Resolution))
	resMult := 1.0
	if resKey != "" && len(spec.ResolutionMultipliers) > 0 {
		if m, ok := spec.ResolutionMultipliers[resKey]; ok && m > 0 {
			resMult = m
		}
	}

	audioMult := 1.0
	if req.Audio && spec.SupportsAudio && spec.AudioMultiplier > 1.0 {
		audioMult = spec.AudioMultiplier
	}
	totalMult := resMult * audioMult

	var total float64
	var breakdown string

	switch spec.Unit {
	case "second":
		dur := req.DurationSec
		if dur <= 0 {
			dur = spec.DefaultDurationSec
			if dur <= 0 {
				dur = 5
			}
		}
		total = spec.UnitPriceUSD * dur * totalMult * float64(count)
		breakdown = fmt.Sprintf("$%.4f/s × %.1fs × %.2fx", spec.UnitPriceUSD, dur, totalMult)
		if count > 1 {
			breakdown += fmt.Sprintf(" × %d", count)
		}
	case "1k_chars":
		chars := req.Characters
		if chars <= 0 {
			chars = len([]rune(req.Prompt))
		}
		if chars <= 0 {
			chars = 200
		}
		units := float64(chars) / 1000.0
		total = spec.UnitPriceUSD * units * totalMult * float64(count)
		breakdown = fmt.Sprintf("$%.4f/1k chars × %d chars", spec.UnitPriceUSD, chars)
	case "image":
		total = spec.UnitPriceUSD * totalMult * float64(count)
		breakdown = fmt.Sprintf("$%.4f/img × %d × %.2fx", spec.UnitPriceUSD, count, totalMult)
	default: // job
		total = spec.UnitPriceUSD * totalMult * float64(count)
		breakdown = fmt.Sprintf("$%.4f/job × %d", spec.UnitPriceUSD, count)
	}

	if spec.Local && spec.UnitPriceUSD == 0 {
		breakdown = "local compute ($0.00 API cost)"
	}

	configured := spec.Local
	if isConfigured != nil {
		configured = isConfigured(spec.Provider)
	}

	return media.EstimateItem{
		Model:           spec.ID,
		Provider:        spec.Provider,
		DisplayName:     spec.DisplayName,
		Modality:        spec.Modality,
		EstimatedUSD:    roundUSD(total),
		UnitPriceUSD:    spec.UnitPriceUSD,
		Unit:            spec.Unit,
		Multiplier:      roundUSD(totalMult),
		Breakdown:       breakdown,
		Configured:      configured,
		Local:           spec.Local,
		Status:          spec.Status,
		LicenseTier:     spec.LicenseTier,
		Replacement:     spec.Replacement,
		DeprecationNote: spec.DeprecationNote,
		AsOf:            spec.AsOf,
	}
}

func roundUSD(v float64) float64 {
	return math.Round(v*10000) / 10000
}
