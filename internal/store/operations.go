package store

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/xixihhhh/muxgate/internal/media"
)

var ErrFrozen = errors.New("Service Frozen")

func (s *Store) Frozen() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.frozen
}

// Serialize changes with job creation and replay the last fsynced state before accepting requests.
func (s *Store) SetFrozen(frozen bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.frozen == frozen {
		return nil
	}
	rec := walRecord{Type: "freeze", Frozen: frozen}
	if err := s.appendWALLocked(rec); err != nil {
		return err
	}
	s.applyRecordLocked(rec)
	return nil
}

func keyDigest(key string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(key)))
	return hex.EncodeToString(sum[:])
}

func cloneProject(p *media.Project) *media.Project {
	cp := *p
	cp.APIKeys = slices.Clone(p.APIKeys)
	cp.KeyDigests = slices.Clone(p.KeyDigests)
	return &cp
}

// Older WALs contain a single raw key. Convert it in memory; new project records contain only digests.
func projectKeys(p *media.Project) []string {
	keys := slices.Clone(p.APIKeys)
	if p.APIKey != "" {
		keys = append(keys, p.APIKey)
	}
	out := make([]string, 0, len(keys))
	for _, key := range keys {
		out = append(out, keyDigest(key))
	}
	return out
}
func (s *Store) projectCredentialsLocked(p *media.Project) ([]string, error) {
	if p.APIKey == "" && p.APIKeys == nil {
		if prev := s.projects[p.ID]; prev != nil {
			return slices.Clone(prev.KeyDigests), nil
		}
		return nil, nil
	}
	if len(p.APIKeys) > 128 {
		return nil, errors.New("too many project keys")
	}
	hashes := projectKeys(p)
	seen := map[string]bool{keyDigest(""): true}
	for _, digest := range hashes {
		if seen[digest] {
			return nil, errors.New("empty or duplicate project key")
		}
		for id, other := range s.projects {
			if id != p.ID && slices.Contains(other.KeyDigests, digest) {
				return nil, errors.New("project key already assigned")
			}
		}
		seen[digest] = true
	}
	return hashes, nil
}
func matchesKey(p *media.Project, digest string) bool {
	match := 0
	for _, h := range p.KeyDigests {
		match |= subtle.ConstantTimeCompare([]byte(h), []byte(digest))
	}
	return match == 1
}
func (s *Store) HasProjectKeys() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, p := range s.projects {
		if p.HasKey() {
			return true
		}
	}
	return false
}

type LedgerFilter struct {
	Project, Model string
	Start, End     time.Time // UTC, inclusive start and exclusive end
}

// Preserve the original event order, including conservative charges from failed polls.
// SpendEntry deliberately has no prompt, request payload, asset URL or credentials.
func (s *Store) Ledger(filter LedgerFilter) []SpendEntry {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]SpendEntry, 0)
	for _, row := range s.ledger {
		if filter.Project != "" && row.ProjectID != filter.Project || filter.Model != "" && row.Model != filter.Model ||
			!filter.Start.IsZero() && row.Timestamp.Before(filter.Start) || !filter.End.IsZero() && !row.Timestamp.Before(filter.End) {
			continue
		}
		out = append(out, row)
	}
	return out
}
