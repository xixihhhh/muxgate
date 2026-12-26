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

// generateSyntheticPNG creates a crisp 320x180 deterministic studio gradient PNG derived from cacheKey.
func generateSyntheticPNG(cacheKey string) []byte {
	h := sha256.Sum256([]byte("muxgate-img:" + cacheKey))
	const w, ht = 320, 180
	img := image.NewRGBA(image.Rect(0, 0, w, ht))

	// Base palette derived deterministically from hash bytes.
	c1 := [3]float64{float64(24 + h[0]%48), float64(36 + h[1]%72), float64(90 + h[2]%120)}
	c2 := [3]float64{float64(60 + h[3]%110), float64(140 + h[4]%90), float64(200 + h[5]%55)}
	accent := color.RGBA{R: 56 + h[6]%120, G: 180 + h[7]%70, B: 235, A: 255}

	cx := float64(80 + int(h[8])%160)
	cy := float64(45 + int(h[9])%90)
	radius := float64(34 + int(h[10])%28)

	for y := 0; y < ht; y++ {
		ty := float64(y) / float64(ht-1)
		for x := 0; x < w; x++ {
			tx := float64(x) / float64(w-1)
			t := 0.6*tx + 0.4*ty
			r := uint8(c1[0]*(1-t) + c2[0]*t)
			g := uint8(c1[1]*(1-t) + c2[1]*t)
			b := uint8(c1[2]*(1-t) + c2[2]*t)

			// Subtle studio grid lines every 32px
			if x%32 == 0 || y%32 == 0 {
				r = minU8(int(r)+10, 255)
				g = minU8(int(g)+12, 255)
				b = minU8(int(b)+16, 255)
			}

			// Glowing geometric orb
			dx := float64(x) - cx
			dy := float64(y) - cy
			dist := math.Hypot(dx, dy)
			if dist < radius {
				alpha := 1.0 - (dist / radius)
				r = uint8(float64(r)*(1-alpha*0.75) + float64(accent.R)*alpha*0.75)
				g = uint8(float64(g)*(1-alpha*0.75) + float64(accent.G)*alpha*0.75)
				b = uint8(float64(b)*(1-alpha*0.75) + float64(accent.B)*alpha*0.75)
			}
			// Top accent bar
			if y < 4 {
				img.SetRGBA(x, y, accent)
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
