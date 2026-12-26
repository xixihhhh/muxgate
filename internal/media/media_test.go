package media

import (
	"bytes"
	"image/png"
	"testing"
)

func TestComputeCacheKeyDeterministic(t *testing.T) {
	seed := int64(42)
	req1 := JobRequest{
		Model:         "seedance-2.5",
		Modality:      ModalityVideo,
		Prompt:        "  neon rain in Tokyo  ",
		DurationSec:   5,
		Resolution:    "1080P",
		Audio:         true,
		Seed:          &seed,
		ReferenceURLs: []string{"https://example.com/b.png", "https://example.com/a.png"},
		ExtraParams:   map[string]any{"b": 2, "a": 1},
	}
	req2 := JobRequest{
		Model:         "SEEDANCE-2.5",
		Modality:      ModalityVideo,
		Prompt:        "neon rain in Tokyo",
		DurationSec:   5,
		Resolution:    "1080p",
		Audio:         true,
		Seed:          &seed,
		ReferenceURLs: []string{"https://example.com/a.png", "https://example.com/b.png"},
		ExtraParams:   map[string]any{"a": 1, "b": 2},
	}
	k1 := ComputeCacheKey("seedance", req1)
	k2 := ComputeCacheKey("seedance", req2)
	if k1 != k2 {
		t.Fatalf("expected identical cache keys, got %s vs %s", k1, k2)
	}
	req2.Audio = false
	k3 := ComputeCacheKey("seedance", req2)
	if k1 == k3 {
		t.Fatalf("expected different cache key when audio toggles")
	}
}

func TestComputeCacheKeyUploadedAssetDeterministic(t *testing.T) {
	sha := HashBytes([]byte("product-hero-image-bytes"))
	assetID := "asset_" + sha

	r1 := JobRequest{
		Model:         "seedance-2.5",
		Modality:      ModalityVideo,
		Prompt:        "product spin",
		InputImageURL: assetID,
	}
	r2 := JobRequest{
		Model:         "seedance-2.5",
		Modality:      ModalityVideo,
		Prompt:        "product spin",
		InputImageURL: "/assets/" + assetID,
	}
	r3 := JobRequest{
		Model:         "seedance-2.5",
		Modality:      ModalityVideo,
		Prompt:        "product spin",
		ReferenceURLs: []string{"http://127.0.0.1:8787/assets/" + assetID + ".png?v=1"},
	}
	r4 := JobRequest{
		Model:             "seedance-2.5",
		Modality:          ModalityVideo,
		Prompt:            "product spin",
		ReferenceAssetIDs: []string{assetID},
	}

	k1 := ComputeCacheKey("seedance", r1)
	k2 := ComputeCacheKey("seedance", r2)
	k3 := ComputeCacheKey("seedance", r3)
	k4 := ComputeCacheKey("seedance", r4)
	if k1 != k2 || k2 != k3 || k3 != k4 {
		t.Fatalf("expected identical cache keys across asset reference forms: %s %s %s %s", k1, k2, k3, k4)
	}
}

func TestGenerateSyntheticMediaValidFormats(t *testing.T) {
	// PNG
	pngData, ct, ext := GenerateSyntheticMedia(ModalityImage, "abc123", "gpt-image-1", "cyberpunk street")
	if ct != "image/png" || ext != ".png" {
		t.Fatalf("unexpected image metadata: %s %s", ct, ext)
	}
	img, err := png.Decode(bytes.NewReader(pngData))
	if err != nil {
		t.Fatalf("synthetic PNG failed decode: %v", err)
	}
	if img.Bounds().Dx() != 320 || img.Bounds().Dy() != 180 {
		t.Fatalf("unexpected PNG bounds: %v", img.Bounds())
	}

	// WAV
	wavData, ct, ext := GenerateSyntheticMedia(ModalityAudio, "abc123", "openai-tts-1", "hello world")
	if ct != "audio/wav" || ext != ".wav" {
		t.Fatalf("unexpected audio metadata: %s %s", ct, ext)
	}
	if len(wavData) < 44 || string(wavData[0:4]) != "RIFF" || string(wavData[8:12]) != "WAVE" {
		t.Fatalf("invalid WAV header")
	}

	// MP4
	mp4A, ct, ext := GenerateSyntheticMedia(ModalityVideo, "keyA", "seedance-2.5", "prompt A")
	mp4B, _, _ := GenerateSyntheticMedia(ModalityVideo, "keyB", "seedance-2.5", "prompt B")
	if ct != "video/mp4" || ext != ".mp4" {
		t.Fatalf("unexpected video metadata: %s %s", ct, ext)
	}
	if !bytes.Contains(mp4A[:32], []byte("ftyp")) {
		t.Fatalf("synthetic MP4 missing ftyp box")
	}
	if HashBytes(mp4A) == HashBytes(mp4B) {
		t.Fatalf("expected distinct MP4 hashes for distinct cache keys")
	}
}
