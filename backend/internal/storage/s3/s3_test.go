package s3

import (
	"context"
	"strings"
	"testing"
	"time"

	"panlite/internal/storage"
)

func TestS3ConfigValidationAndPresign(t *testing.T) {
	base := map[string]any{
		"endpoint": "https://s3.example.com", "region": "us-east-1", "bucket": "panlite",
		"access_key": "ak", "secret_key": "sk", "path_prefix": "data", "path_style": true,
	}
	if _, err := New(storage.PolicyConfig{Driver: "s3", Config: map[string]any{"bucket": "b"}}); err == nil {
		t.Fatal("expected error when endpoint/credentials missing")
	}
	drv, err := New(storage.PolicyConfig{Driver: "s3", Config: base})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	caps := drv.Caps()
	if !caps.DirectLink || !caps.Redirect || !caps.ServerCopy {
		t.Fatalf("caps = %+v", caps)
	}
	ctx := context.Background()
	key := "1/objects/ab/cd/file.txt"
	u, err := drv.(storage.Presigner).PresignGet(ctx, key, 5*time.Minute)
	if err != nil {
		t.Fatalf("PresignGet: %v", err)
	}
	if !strings.Contains(u, "panlite") || !strings.Contains(u, "data%2F"+key) && !strings.Contains(u, "data/"+key) {
		t.Fatalf("presigned url missing bucket/prefix: %s", u)
	}
	if !strings.Contains(u, "X-Amz-Signature=") && !strings.Contains(u, "X-Amz-Credential") {
		t.Fatalf("presigned url missing signature: %s", u)
	}
	pu, err := drv.(storage.Presigner).PresignPut(ctx, key, time.Minute)
	if err != nil || !strings.Contains(pu, "X-Amz-Signature") && !strings.Contains(pu, "X-Amz-Credential") {
		t.Fatalf("PresignPut = %q err=%v", pu, err)
	}
	du, err := drv.(storage.Redirector).DownloadURL(ctx, key)
	if err != nil || du == "" {
		t.Fatalf("DownloadURL = %q err=%v", du, err)
	}
}
