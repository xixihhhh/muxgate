package vcr

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/xixihhhh/muxgate/internal/media"
)

// Artifact stores each additional output in the original provider order.
// Version 1 recordings with a single top-level payload remain readable.
type Artifact struct {
	ContentType string `json:"content_type"`
	Extension   string `json:"extension"`
	SourceURL   string `json:"source_url,omitempty"`
	Data        []byte `json:"payload_base64"`
}

// Cassette is a portable JSON recording of a vendor generation response and artifact
// for zero-cost offline CI/dev replay.
type Cassette struct {
	Additional   []Artifact     `json:"additional,omitempty"`
	Version      string         `json:"version"`
	CacheKey     string         `json:"cache_key"`
	RecordedAt   time.Time      `json:"recorded_at"`
	Provider     string         `json:"provider"`
	Model        string         `json:"model"`
	Modality     media.Modality `json:"modality"`
	Prompt       string         `json:"prompt"`
	RemoteTaskID string         `json:"remote_task_id,omitempty"`
	SourceURL    string         `json:"source_url,omitempty"`
	ContentType  string         `json:"content_type"`
	Extension    string         `json:"extension"`
	EstimatedUSD float64        `json:"estimated_usd"`
	PayloadB64   string         `json:"payload_base64"`
}

// Recorder reads and writes portable VCR cassettes.
type Recorder struct {
	dir    string
	record bool
}

func NewRecorder(dir string, record bool) (*Recorder, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("create vcr dir %s: %w", dir, err)
	}
	return &Recorder{dir: dir, record: record}, nil
}

func (r *Recorder) RecordEnabled() bool {
	return r.record
}

func (r *Recorder) pathFor(cacheKey string) string {
	return filepath.Join(r.dir, cacheKey+".cassette.json")
}

// Load attempts to replay an existing cassette for cacheKey.
func (r *Recorder) Load(cacheKey string) (*Cassette, []byte, bool, error) {
	p := r.pathFor(cacheKey)
	b, err := os.ReadFile(p)
	if os.IsNotExist(err) {
		return nil, nil, false, nil
	}
	if err != nil {
		return nil, nil, false, fmt.Errorf("read cassette: %w", err)
	}
	var c Cassette
	if err := json.Unmarshal(b, &c); err != nil {
		return nil, nil, false, fmt.Errorf("decode cassette: %w", err)
	}
	data, err := base64.StdEncoding.DecodeString(c.PayloadB64)
	if err != nil {
		return nil, nil, false, fmt.Errorf("decode cassette payload: %w", err)
	}
	return &c, data, true, nil
}

// Save writes a cassette atomically to disk.
func (r *Recorder) Save(c Cassette, payload []byte) error {
	c.Version = "1"
	if len(c.Additional) > 0 {
		c.Version = "2"
	}
	if c.RecordedAt.IsZero() {
		c.RecordedAt = time.Now().UTC()
	}
	c.PayloadB64 = base64.StdEncoding.EncodeToString(payload)
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	dst := r.pathFor(c.CacheKey)
	f, err := os.CreateTemp(r.dir, ".cassette-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(b)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), dst)
}

// Count returns how many cassettes exist in the VCR directory.
func (r *Recorder) Count() int {
	entries, err := os.ReadDir(r.dir)
	if err != nil {
		return 0
	}
	n := 0
	for _, e := range entries {
		if !e.IsDir() && filepath.Ext(e.Name()) == ".json" {
			n++
		}
	}
	return n
}
