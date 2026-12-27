package store

import (
	"github.com/xixihhhh/muxgate/internal/media"
	"os"
	"testing"
)

func TestTornWALRecoveryAndCorruptInterior(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.RecordSpend(SpendEntry{JobID: "before", CostUSD: .2}); err != nil {
		t.Fatal(err)
	}
	appendRaw := func(line string) {
		f, err := os.OpenFile(s.walPath, os.O_APPEND|os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = f.WriteString(line); err != nil {
			t.Fatal(err)
		}
		if err = f.Close(); err != nil {
			t.Fatal(err)
		}
	}
	appendRaw(`{"type":"sp`)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.RecordSpend(SpendEntry{JobID: "after", CostUSD: .2}); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(dir)
	if err != nil || s.SpendSummary().TotalSpentUSD != .4 {
		t.Fatalf("lost post-crash spend: %v", err)
	}
	appendRaw("broken\n")
	s.Close()
	if _, err = Open(dir); err == nil {
		t.Fatal("accepted corrupt committed entry")
	}
}

func TestIncrementalBatchWAL(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	b := &media.Batch{ID: "batch", Total: 100, Items: make([]media.BatchItem, 100)}
	for i := range b.Items {
		b.Items[i].Index = i
	}
	if err = s.SaveBatch(b); err != nil {
		t.Fatal(err)
	}
	for i := range b.Items {
		b.Items[i].Status = media.StatusSucceeded
		b.Completed++
		b.Succeeded++
		if err = s.SaveBatchProgress(b, i); err != nil {
			t.Fatal(err)
		}
	}
	stat, err := os.Stat(s.walPath)
	if err != nil || stat.Size() > 100<<10 {
		t.Fatalf("expected one changed item per record: %v %v", stat, err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	saved, ok := s.GetBatch(b.ID)
	if !ok || saved.Completed != 100 || saved.Items[99].Status != media.StatusSucceeded {
		t.Fatal("lost batch progress")
	}
}

func TestExclusiveWriterAndReopen(t *testing.T) {
	dir := t.TempDir()
	first, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	if other, err := Open(dir); err == nil {
		other.Close()
		t.Fatal("concurrent writer was allowed")
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	second, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	if err := first.RecordSpend(SpendEntry{CostUSD: 1}); err != os.ErrClosed {
		t.Fatalf("closed handle wrote without lock: %v", err)
	}
}
