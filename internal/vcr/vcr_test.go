package vcr

import (
	"testing"

	"github.com/xixihhhh/muxgate/internal/media"
)

func TestVCRSaveAndLoadRoundTrip(t *testing.T) {
	rec, err := NewRecorder(t.TempDir(), true)
	if err != nil {
		t.Fatal(err)
	}
	payload := []byte("portable-cassette-bytes")
	err = rec.Save(Cassette{
		CacheKey:     "deadbeef",
		Provider:     "seedance",
		Model:        "seedance-2.5",
		Modality:     media.ModalityVideo,
		Prompt:       "test",
		ContentType:  "video/mp4",
		Extension:    ".mp4",
		EstimatedUSD: 0.4,
	}, payload)
	if err != nil {
		t.Fatal(err)
	}
	c, data, ok, err := rec.Load("deadbeef")
	if err != nil || !ok || c.Model != "seedance-2.5" || string(data) != string(payload) {
		t.Fatalf("unexpected load: c=%+v data=%q ok=%v err=%v", c, string(data), ok, err)
	}
	if rec.Count() != 1 {
		t.Fatalf("expected count 1, got %d", rec.Count())
	}
}
