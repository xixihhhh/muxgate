package vault

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/xixihhhh/muxgate/internal/config"
	"github.com/xixihhhh/muxgate/internal/media"
)

func TestVaultMirrorURLAndS3SigV4(t *testing.T) {
	var s3Auth, s3Hash, s3Path string
	s3Srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut {
			t.Errorf("expected PUT, got %s", r.Method)
		}
		s3Auth = r.Header.Get("Authorization")
		s3Hash = r.Header.Get("X-Amz-Content-Sha256")
		s3Path = r.URL.Path
		w.WriteHeader(http.StatusOK)
	}))
	defer s3Srv.Close()

	payload := []byte("fake-mp4-binary-payload-for-vault-test")
	srcSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "video/mp4")
		_, _ = w.Write(payload)
	}))
	defer srcSrv.Close()

	v, err := New(t.TempDir(), "http://127.0.0.1:8787", config.S3Config{
		Enabled:       true,
		Endpoint:      s3Srv.URL,
		Region:        "us-east-1",
		Bucket:        "media-vault",
		Prefix:        "muxgate",
		AccessKey:     "AKIA_TEST",
		SecretKey:     "SECRET_TEST",
		PublicBaseURL: "https://cdn.example.com",
	})
	if err != nil {
		t.Fatal(err)
	}

	asset, raw, err := v.MirrorURL(context.Background(), srcSrv.URL+"/expiring.mp4?sig=1", nil, media.ModalityVideo, "seedance", "seedance-2.5", "test prompt")
	if err != nil {
		t.Fatalf("MirrorURL failed: %v", err)
	}
	if string(raw) != string(payload) {
		t.Fatalf("unexpected mirrored bytes")
	}
	if _, err := os.Stat(asset.LocalPath); err != nil {
		t.Fatalf("expected local mirrored file: %v", err)
	}
	if !strings.HasPrefix(s3Auth, "AWS4-HMAC-SHA256 Credential=AKIA_TEST/") {
		t.Fatalf("expected AWS4 SigV4 auth header, got %q", s3Auth)
	}
	if s3Hash != asset.SHA256 {
		t.Fatalf("expected payload sha256 %s, got %s", asset.SHA256, s3Hash)
	}
	if !strings.HasPrefix(s3Path, "/media-vault/muxgate/") {
		t.Fatalf("unexpected S3 path: %s", s3Path)
	}
	if !strings.HasPrefix(asset.S3URL, "https://cdn.example.com/muxgate/") {
		t.Fatalf("unexpected S3 public URL: %s", asset.S3URL)
	}
}
