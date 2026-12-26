package media

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
)

//go:embed fixtures/sample.mp4
var sampleMP4 []byte

// GenerateSyntheticMedia creates a real, valid, deterministic media artifact for dry-run and mock modes.
// Returns (bytes, contentType, extension).
func GenerateSyntheticMedia(modality Modality, cacheKey, model, prompt string) ([]byte, string, string) {
	switch modality {
	case ModalityImage:
		return generateSyntheticPNG(cacheKey), "image/png", ".png"
	case ModalityAudio:
		return generateSyntheticWAV(cacheKey), "audio/wav", ".wav"
	case ModalityVideo:
		return generateSyntheticMP4(cacheKey, model, prompt), "video/mp4", ".mp4"
	default:
		return generateSyntheticPNG(cacheKey), "image/png", ".png"
	}
}

// generateSyntheticMP4 returns a valid H.264 MP4 container with an appended ISO BMFF `free` box
// carrying deterministic metadata so every distinct prompt produces a distinct SHA-256 asset ID
// while remaining 100% playable in Chrome, FFmpeg, and QuickTime.
func generateSyntheticMP4(cacheKey, model, prompt string) []byte {
	tag := fmt.Sprintf("muxgate:dry-run:%s:%s:%s", cacheKey, model, truncate(prompt, 48))
	tagBytes := []byte(tag)
	boxSize := uint32(8 + len(tagBytes))

	out := make([]byte, 0, len(sampleMP4)+int(boxSize))
	out = append(out, sampleMP4...)

	var hdr [8]byte
	binary.BigEndian.PutUint32(hdr[0:4], boxSize)
	copy(hdr[4:8], "free")
	out = append(out, hdr[:]...)
	out = append(out, tagBytes...)
	return out
}

// generateSyntheticPNG creates a crisp 320x180 deterministic broadcast test-card PNG in
// obsidian graphite, warm brushed titanium, and signal orange derived from cacheKey.
func generateSyntheticPNG(cacheKey string) []byte {
	h := sha256.Sum256([]byte("muxgate-img:" + cacheKey))
	const w, ht = 320, 180
	img := image.NewRGBA(image.Rect(0, 0, w, ht))

	// Restrained neutral obsidian-to-titanium palette + Broadcast Signal Orange accent.
	c1 := [3]float64{float64(9 + h[0]%8), float64(9 + h[0]%8), float64(11 + h[0]%8)}
	c2 := [3]float64{float64(28 + h[1]%20), float64(28 + h[1]%20), float64(32 + h[1]%20)}
	signal := color.RGBA{R: 249, G: 115, B: 22, A: 255} // #F97316

	cx := float64(110 + int(h[2])%100)
	cy := float64(54 + int(h[3])%72)
	radius := float64(30 + int(h[4])%22)

	for y := 0; y < ht; y++ {
		ty := float64(y) / float64(ht-1)
		for x := 0; x < w; x++ {
			tx := float64(x) / float64(w-1)
			t := 0.55*tx + 0.45*ty
			r := uint8(c1[0]*(1-t) + c2[0]*t)
			g := uint8(c1[1]*(1-t) + c2[1]*t)
			b := uint8(c1[2]*(1-t) + c2[2]*t)

			// Architectural 32px hairline grid
			if x%32 == 0 || y%32 == 0 {
				r = minU8(int(r)+9, 255)
				g = minU8(int(g)+9, 255)
				b = minU8(int(b)+10, 255)
			}

			// Precision aperture ring & warm core
			dx := float64(x) - cx
			dy := float64(y) - cy
			dist := math.Hypot(dx, dy)
			if math.Abs(dist-radius) < 1.25 {
				r, g, b = 228, 228, 231
			} else if dist < radius*0.26 {
				r, g, b = signal.R, signal.G, signal.B
			}

			// Top 3px Broadcast Signal Orange strip
			if y < 3 {
				img.SetRGBA(x, y, signal)
				continue
			}
			img.SetRGBA(x, y, color.RGBA{R: r, G: g, B: b, A: 255})
		}
	}

	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}

// generateSyntheticWAV generates a valid 1-second 22050Hz 16-bit mono PCM WAV audio chime
// with harmonic frequencies seeded from cacheKey.
func generateSyntheticWAV(cacheKey string) []byte {
	h := sha256.Sum256([]byte("muxgate-wav:" + cacheKey))
	const (
		sampleRate = 22050
		durationS  = 1
		numSamples = sampleRate * durationS
		bitsPerSmp = 16
		numCh      = 1
	)
	dataSize := numSamples * numCh * (bitsPerSmp / 8)
	buf := bytes.NewBuffer(make([]byte, 0, 44+dataSize))

	// RIFF/WAVE header
	buf.WriteString("RIFF")
	_ = binary.Write(buf, binary.LittleEndian, uint32(36+dataSize))
	buf.WriteString("WAVE")
	buf.WriteString("fmt ")
	_ = binary.Write(buf, binary.LittleEndian, uint32(16))
	_ = binary.Write(buf, binary.LittleEndian, uint16(1)) // PCM
	_ = binary.Write(buf, binary.LittleEndian, uint16(numCh))
	_ = binary.Write(buf, binary.LittleEndian, uint32(sampleRate))
	_ = binary.Write(buf, binary.LittleEndian, uint32(sampleRate*numCh*(bitsPerSmp/8)))
	_ = binary.Write(buf, binary.LittleEndian, uint16(numCh*(bitsPerSmp/8)))
	_ = binary.Write(buf, binary.LittleEndian, uint16(bitsPerSmp))
	buf.WriteString("data")
	_ = binary.Write(buf, binary.LittleEndian, uint32(dataSize))

	// Pentatonic base frequency derived from hash
	notes := []float64{261.63, 293.66, 329.63, 392.00, 440.00, 523.25}
	f1 := notes[int(h[0])%len(notes)]
	f2 := f1 * 1.5 // perfect fifth

	for i := 0; i < numSamples; i++ {
		t := float64(i) / float64(sampleRate)
		// Smooth attack + exponential decay envelope
		env := math.Min(t/0.02, 1.0) * math.Exp(-3.2*t)
		sample := 0.35*env*(0.65*math.Sin(2*math.Pi*f1*t)+0.35*math.Sin(2*math.Pi*f2*t))
		pcm := int16(sample * 32767.0)
		_ = binary.Write(buf, binary.LittleEndian, pcm)
	}
	return buf.Bytes()
}

func minU8(v, max int) uint8 {
	if v > max {
		return uint8(max)
	}
	return uint8(v)
}

func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max]
}
