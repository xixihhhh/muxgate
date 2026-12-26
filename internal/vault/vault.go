package vault

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/xixihhhh/muxgate/internal/config"
	"github.com/xixihhhh/muxgate/internal/media"
)

// Vault manages content-addressed local asset storage and optional S3-compatible auto-mirroring.
type Vault struct {
	assetsDir     string
	publicBaseURL string
	s3            config.S3Config
	httpClient    *http.Client
}

// New creates a Vault backed by assetsDir and optional S3 configuration.
func New(assetsDir, publicBaseURL string, s3Cfg config.S3Config) (*Vault, error) {
	if err := os.MkdirAll(assetsDir, 0o755); err != nil {
		return nil, fmt.Errorf("create assets dir %s: %w", assetsDir, err)
	}
	return &Vault{
		assetsDir:     assetsDir,
		publicBaseURL: strings.TrimRight(publicBaseURL, "/"),
		s3:            s3Cfg,
		httpClient:    &http.Client{Timeout: 2 * time.Minute},
	}, nil
}

// StoreBytes persists media bytes into content-addressed local storage and mirrors to S3 if enabled.
func (v *Vault) StoreBytes(ctx context.Context, data []byte, modality media.Modality, contentType, ext, sourceURL, provider, model, prompt string) (media.Asset, error) {
	if len(data) == 0 {
		return media.Asset{}, fmt.Errorf("cannot store empty media asset")
	}
	if contentType == "" {
		contentType = http.DetectContentType(data)
	}
	ext = normalizeExt(ext, contentType, modality)
	hash := media.HashBytes(data)
	id := hash[:24] + ext
	localPath := filepath.Join(v.assetsDir, id)

	// Content-addressed write: atomic rename from a unique temp file so concurrent writes never collide.
	if _, err := os.Stat(localPath); os.IsNotExist(err) {
		if err := v.writeFileAtomic(localPath, id, data); err != nil {
			return media.Asset{}, fmt.Errorf("commit asset file: %w", err)
		}
	}

	assetURL := "/assets/" + id
	if v.publicBaseURL != "" {
		assetURL = v.publicBaseURL + "/assets/" + id
	}

	asset := media.Asset{
		ID:          id,
		SHA256:      hash,
		Modality:    modality,
		ContentType: contentType,
		Extension:   ext,
		SizeBytes:   int64(len(data)),
		LocalPath:   localPath,
		URL:         assetURL,
		SourceURL:   sourceURL,
		Source:      "generated",
		Provider:    provider,
		Model:       model,
		Prompt:      prompt,
		CreatedAt:   time.Now().UTC(),
	}

	if v.s3.Enabled && v.s3.Bucket != "" && v.s3.Endpoint != "" {
		s3URL, err := v.uploadS3(ctx, id, data, contentType)
		if err != nil {
			return asset, fmt.Errorf("mirror asset to S3: %w", err)
		}
		asset.S3URL = s3URL
	}
	return asset, nil
}

// MirrorURL downloads an expiring provider media URL and stores it durably in the vault.
func (v *Vault) MirrorURL(ctx context.Context, remoteURL string, headers map[string]string, modality media.Modality, provider, model, prompt string) (media.Asset, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, remoteURL, nil)
	if err != nil {
		return media.Asset{}, nil, fmt.Errorf("build download request: %w", err)
	}
	for k, val := range headers {
		req.Header.Set(k, val)
	}
	resp, err := v.httpClient.Do(req)
	if err != nil {
		return media.Asset{}, nil, fmt.Errorf("download remote asset %s: %w", remoteURL, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return media.Asset{}, nil, fmt.Errorf("download remote asset failed (%d): %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return media.Asset{}, nil, fmt.Errorf("read remote asset body: %w", err)
	}
	ct := resp.Header.Get("Content-Type")
	ext := extFromURL(remoteURL)
	asset, err := v.StoreBytes(ctx, data, modality, ct, ext, remoteURL, provider, model, prompt)
	return asset, data, err
}

// StoreUpload stores an uploaded reference asset keyed strictly by its SHA-256 content digest
// (`asset_<sha256>`), deduplicating identical bytes automatically.
func (v *Vault) StoreUpload(ctx context.Context, data []byte, modality media.Modality, contentType, filename, projectID, prompt string) (media.Asset, bool, error) {
	if len(data) == 0 {
		return media.Asset{}, false, fmt.Errorf("cannot store empty upload")
	}
	if contentType == "" {
		contentType = http.DetectContentType(data)
	}
	ext := normalizeExt(filepath.Ext(filename), contentType, modality)
	if modality == "" {
		modality = inferModality(contentType, ext)
	}
	hash := media.HashBytes(data)
	id := "asset_" + hash
	diskName := id + ext
	localPath := filepath.Join(v.assetsDir, diskName)

	deduplicated := false
	if _, err := os.Stat(localPath); err == nil {
		deduplicated = true
	} else if existingPath, err2 := v.ResolvePath(id); err2 == nil {
		localPath = existingPath
		ext = filepath.Ext(existingPath)
		deduplicated = true
	} else {
		if err := v.writeFileAtomic(localPath, diskName, data); err != nil {
			return media.Asset{}, false, fmt.Errorf("commit upload file: %w", err)
		}
	}

	assetURL := "/assets/" + id
	if v.publicBaseURL != "" {
		assetURL = v.publicBaseURL + "/assets/" + id
	}

	asset := media.Asset{
		ID:          id,
		SHA256:      hash,
		Modality:    modality,
		ContentType: contentType,
		Extension:   ext,
		SizeBytes:   int64(len(data)),
		LocalPath:   localPath,
		URL:         assetURL,
		Source:      "upload",
		Filename:    filepath.Base(strings.TrimSpace(filename)),
		ProjectID:   projectID,
		Prompt:      prompt,
		CreatedAt:   time.Now().UTC(),
	}

	if !deduplicated && v.s3.Enabled && v.s3.Bucket != "" && v.s3.Endpoint != "" {
		s3URL, err := v.uploadS3(ctx, diskName, data, contentType)
		if err != nil {
			return asset, false, fmt.Errorf("mirror uploaded asset to S3: %w", err)
		}
		asset.S3URL = s3URL
	}
	return asset, deduplicated, nil
}

// Delete removes an asset file from local vault storage.
func (v *Vault) Delete(assetID string) error {
	p, err := v.ResolvePath(assetID)
	if err != nil {
		return err
	}
	return os.Remove(p)
}

func (v *Vault) writeFileAtomic(localPath, prefix string, data []byte) error {
	tmpFile, err := os.CreateTemp(v.assetsDir, prefix+".*.tmp")
	if err != nil {
		return fmt.Errorf("create temp file: %w", err)
	}
	tmpPath := tmpFile.Name()
	if _, err := tmpFile.Write(data); err != nil {
		_ = tmpFile.Close()
		_ = os.Remove(tmpPath)
		return fmt.Errorf("write temp file: %w", err)
	}
	if err := tmpFile.Chmod(0o644); err != nil {
		_ = tmpFile.Close()
		_ = os.Remove(tmpPath)
		return fmt.Errorf("chmod temp file: %w", err)
	}
	if err := tmpFile.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("close temp file: %w", err)
	}
	if err := os.Rename(tmpPath, localPath); err != nil {
		_ = os.Remove(tmpPath)
		// Content-addressed file may already have been written by a concurrent writer (notably on Windows).
		if _, statErr := os.Stat(localPath); statErr == nil {
			return nil
		}
		return err
	}
	return nil
}

// ResolvePath safely resolves an asset ID to a file path inside assetsDir.
// Supports both exact filename IDs (`<hash>.mp4`) and content-addressed upload IDs (`asset_<sha256>`).
func (v *Vault) ResolvePath(assetID string) (string, error) {
	clean := filepath.Base(strings.TrimSpace(assetID))
	if clean == "" || clean == "." || clean == ".." || strings.Contains(clean, string(os.PathSeparator)) {
		return "", fmt.Errorf("invalid asset id")
	}
	full := filepath.Join(v.assetsDir, clean)
	if _, err := os.Stat(full); err == nil {
		return full, nil
	}
	// Try matching extension for content-addressed asset_<sha256>
	matches, err := filepath.Glob(filepath.Join(v.assetsDir, clean+".*"))
	if err == nil {
		for _, m := range matches {
			if !strings.HasSuffix(m, ".tmp") {
				return m, nil
			}
		}
	}
	return "", os.ErrNotExist
}

func inferModality(contentType, ext string) media.Modality {
	ct := strings.ToLower(contentType)
	if strings.HasPrefix(ct, "video/") || ext == ".mp4" || ext == ".webm" || ext == ".mov" {
		return media.ModalityVideo
	}
	if strings.HasPrefix(ct, "audio/") || ext == ".mp3" || ext == ".wav" || ext == ".ogg" || ext == ".m4a" {
		return media.ModalityAudio
	}
	return media.ModalityImage
}

// uploadS3 performs a pure-Go AWS Signature Version 4 PUT upload (works with S3, R2, MinIO).
func (v *Vault) uploadS3(ctx context.Context, assetID string, data []byte, contentType string) (string, error) {
	objectKey := strings.TrimLeft(filepath.ToSlash(filepath.Join(v.s3.Prefix, assetID)), "/")
	endpoint := strings.TrimRight(v.s3.Endpoint, "/")
	targetURL := fmt.Sprintf("%s/%s/%s", endpoint, url.PathEscape(v.s3.Bucket), objectKey)

	u, err := url.Parse(targetURL)
	if err != nil {
		return "", err
	}

	now := time.Now().UTC()
	amzDate := now.Format("20060102T150405Z")
	dateStamp := now.Format("20060102")
	payloadHash := media.HashBytes(data)

	req, err := http.NewRequestWithContext(ctx, http.MethodPut, targetURL, bytes.NewReader(data))
	if err != nil {
		return "", err
	}
	req.ContentLength = int64(len(data))
	req.Header.Set("Host", u.Host)
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("X-Amz-Date", amzDate)
	req.Header.Set("X-Amz-Content-Sha256", payloadHash)

	canonicalHeaders := fmt.Sprintf("content-type:%s\nhost:%s\nx-amz-content-sha256:%s\nx-amz-date:%s\n",
		contentType, u.Host, payloadHash, amzDate)
	signedHeaders := "content-type;host;x-amz-content-sha256;x-amz-date"
	canonicalRequest := strings.Join([]string{
		http.MethodPut,
		u.EscapedPath(),
		"",
		canonicalHeaders,
		signedHeaders,
		payloadHash,
	}, "\n")

	region := v.s3.Region
	if region == "" {
		region = "auto"
	}
	credentialScope := fmt.Sprintf("%s/%s/s3/aws4_request", dateStamp, region)
	stringToSign := strings.Join([]string{
		"AWS4-HMAC-SHA256",
		amzDate,
		credentialScope,
		media.HashString(canonicalRequest),
	}, "\n")

	kDate := hmacSHA256([]byte("AWS4"+v.s3.SecretKey), dateStamp)
	kRegion := hmacSHA256(kDate, region)
	kService := hmacSHA256(kRegion, "s3")
	kSigning := hmacSHA256(kService, "aws4_request")
	signature := hex.EncodeToString(hmacSHA256(kSigning, stringToSign))

	authHeader := fmt.Sprintf("AWS4-HMAC-SHA256 Credential=%s/%s, SignedHeaders=%s, Signature=%s",
		v.s3.AccessKey, credentialScope, signedHeaders, signature)
	req.Header.Set("Authorization", authHeader)

	resp, err := v.httpClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return "", fmt.Errorf("s3 put %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	if v.s3.PublicBaseURL != "" {
		return strings.TrimRight(v.s3.PublicBaseURL, "/") + "/" + objectKey, nil
	}
	return targetURL, nil
}

func hmacSHA256(key []byte, data string) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(data))
	return mac.Sum(nil)
}

func extFromURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	ext := strings.ToLower(filepath.Ext(u.Path))
	if len(ext) > 1 && len(ext) <= 6 {
		return ext
	}
	return ""
}

func normalizeExt(ext, contentType string, modality media.Modality) string {
	ext = strings.ToLower(strings.TrimSpace(ext))
	if ext != "" {
		if !strings.HasPrefix(ext, ".") {
			ext = "." + ext
		}
		return ext
	}
	if ct, _, err := mime.ParseMediaType(contentType); err == nil {
		switch ct {
		case "video/mp4":
			return ".mp4"
		case "video/webm":
			return ".webm"
		case "image/png":
			return ".png"
		case "image/jpeg":
			return ".jpg"
		case "image/webp":
			return ".webp"
		case "image/svg+xml":
			return ".svg"
		case "audio/mpeg":
			return ".mp3"
		case "audio/wav", "audio/x-wav":
			return ".wav"
		case "audio/ogg":
			return ".ogg"
		}
	}
	switch modality {
	case media.ModalityVideo:
		return ".mp4"
	case media.ModalityImage:
		return ".png"
	case media.ModalityAudio:
		return ".wav"
	default:
		return ".bin"
	}
}
