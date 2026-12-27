package store

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/xixihhhh/muxgate/internal/media"
)

func TestFrozenLedgerAndCredentialReplay(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	project := &media.Project{ID: "studio", APIKeys: []string{"private-blue", "private-green"}}
	if err := s.SaveProject(project); err != nil {
		t.Fatal(err)
	}
	project.APIKeys[0] = "tampered"
	row, ok := s.GetProjectByAPIKey("private-blue")
	if !ok || !row.HasKey() || row.APIKey != "" || len(row.APIKeys) != 0 {
		t.Fatal("bad key snapshot")
	}
	row.KeyDigests[0] = "tampered"
	if _, ok := s.GetProjectByAPIKey("private-blue"); !ok {
		t.Fatal("mutated key snapshot")
	}
	if err := s.SaveProject(&media.Project{ID: "other", APIKey: "private-blue"}); err == nil {
		t.Fatal("cross-project key reused")
	}
	if err := s.SaveProject(&media.Project{ID: "studio", Name: "updated"}); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordLookup("studio", media.ModalityVideo, true); err != nil {
		t.Fatal(err)
	}
	if err := s.SetFrozen(true); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveJob(&media.Job{ID: "new", Status: media.StatusQueued}); !errors.Is(err, ErrFrozen) {
		t.Fatal("accepted new job", err)
	}
	if err := s.SaveBatch(&media.Batch{ID: "new"}); !errors.Is(err, ErrFrozen) {
		t.Fatal("accepted new batch", err)
	}
	now := time.Now()
	if err := s.AcceptJob(&media.Job{ID: "accepted", ProjectID: "studio", AcceptedAt: &now},
		SpendEntry{JobID: "accepted", Timestamp: now, ProjectID: "studio", Model: "runway-gen4.5", Provider: "runway", CostUSD: .6}); err != nil {
		t.Fatal("reconciliation blocked", err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(s.walPath)
	if err != nil || strings.Contains(string(data), "private-") {
		t.Fatal("WAL contains raw key", err)
	}
	s, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if !s.Frozen() {
		t.Fatal("state lost")
	}
	if _, ok := s.GetProjectByAPIKey("private-green"); !ok {
		t.Fatal("key lost")
	}
	if snapshot := s.Telemetry(); !snapshot.Frozen || snapshot.Lookups[media.ModalityVideo].CacheHits != 1 {
		t.Fatal(snapshot)
	}
	rows := s.Ledger(LedgerFilter{Project: "studio"})
	if len(rows) != 1 || rows[0].CostUSD != .6 {
		t.Fatal(rows)
	}
	rows[0].CostUSD = 100
	if s.Ledger(LedgerFilter{})[0].CostUSD != .6 {
		t.Fatal("ledger mutated")
	}
	if err := s.SetFrozen(false); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveProject(&media.Project{ID: "studio", APIKeys: []string{}}); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.GetProjectByAPIKey("private-green"); ok {
		t.Fatal("old key retained")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.SetFrozen(true); err == nil || s.Frozen() {
		t.Fatal("published an uncommitted freeze")
	}
}
