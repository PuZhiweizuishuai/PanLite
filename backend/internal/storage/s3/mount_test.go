package s3

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"panlite/internal/storage"
)

func newMountTestS3(t *testing.T) *S3 {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// path-style：/bucket/...
		key := strings.TrimPrefix(r.URL.Path, "/bucket/")
		if r.URL.Path == "/bucket" || r.URL.Path == "/bucket/" {
			key = ""
		}
		prefix := r.URL.Query().Get("prefix")

		if r.Method == http.MethodGet && (r.URL.Query().Get("list-type") != "" || r.URL.Query().Get("prefix") != "") && key == "" {
			w.Header().Set("Content-Type", "application/xml")
			var b strings.Builder
			b.WriteString(`<?xml version="1.0" encoding="UTF-8"?><ListBucketResult xmlns="http://s3.amazonaws.com/doc/2006-03-01/">`)
			b.WriteString(fmt.Sprintf("<Name>bucket</Name><Prefix>%s</Prefix><KeyCount>3</KeyCount><MaxKeys>1000</MaxKeys><IsTruncated>false</IsTruncated>", prefix))
			if prefix == "data/docs/" {
				b.WriteString(`<Contents><Key>data/docs/a.txt</Key><Size>5</Size><LastModified>2026-01-02T03:04:05.000Z</LastModified><ETag>"e1"</ETag></Contents>`)
				b.WriteString(`<KeyCount>1</KeyCount>`)
			} else if prefix == "data/" {
				b.WriteString(`<Contents><Key>data/a.txt</Key><Size>5</Size><LastModified>2026-01-02T03:04:05.000Z</LastModified><ETag>"e1"</ETag></Contents>`)
				b.WriteString(`<CommonPrefixes><Prefix>data/docs/</Prefix></CommonPrefixes>`)
				b.WriteString(`<Contents><Key>data/z.png</Key><Size>10</Size><LastModified>2026-01-03T03:04:05.000Z</LastModified><ETag>"e2"</ETag></Contents>`)
			}
			b.WriteString(`</ListBucketResult>`)
			_, _ = w.Write([]byte(b.String()))
			return
		}

		switch key {
		case "data/a.txt":
			if r.Method == http.MethodHead {
				w.Header().Set("Content-Length", "5")
				w.Header().Set("Last-Modified", "Fri, 02 Jan 2026 03:04:05 GMT")
				w.WriteHeader(http.StatusOK)
				return
			}
			if r.Method == http.MethodGet {
				w.Header().Set("Content-Length", "5")
				w.Header().Set("Last-Modified", "Fri, 02 Jan 2026 03:04:05 GMT")
				_, _ = w.Write([]byte("hello"))
				return
			}
		}
		// 目录前缀没有占位对象：HEAD 返回 NoSuchKey
		w.Header().Set("Content-Type", "application/xml")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`<Error><Code>NoSuchKey</Code><Message>not found</Message></Error>`))
	}))
	t.Cleanup(server.Close)
	drv, err := New(storage.PolicyConfig{Config: map[string]any{
		"endpoint": server.URL, "bucket": "bucket", "access_key": "ak", "secret_key": "sk",
		"region": "us-east-1", "path_style": true, "path_prefix": "data",
	}})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	return drv.(*S3)
}

func TestS3MountBrowser(t *testing.T) {
	drv := newMountTestS3(t)
	ctx := context.Background()

	entries, err := drv.ListDir(ctx, "")
	if err != nil {
		t.Fatalf("ListDir root error = %v", err)
	}
	if len(entries) != 3 {
		t.Fatalf("ListDir root len = %d, entries=%+v", len(entries), entries)
	}
	byName := map[string]storage.MountEntry{}
	for _, e := range entries {
		byName[e.Name] = e
	}
	if !byName["docs"].IsDir || byName["docs"].Path != "docs" {
		t.Fatalf("expected docs dir, got %+v", byName["docs"])
	}
	if byName["a.txt"].IsDir || byName["a.txt"].Path != "a.txt" || byName["a.txt"].Size != 5 {
		t.Fatalf("unexpected a.txt: %+v", byName["a.txt"])
	}

	sub, err := drv.ListDir(ctx, "docs")
	if err != nil || len(sub) != 1 || sub[0].Path != "docs/a.txt" {
		t.Fatalf("ListDir docs = %+v, err=%v", sub, err)
	}

	// 目录无占位对象时通过前缀探测识别
	st, err := drv.StatMount(ctx, "docs")
	if err != nil || !st.IsDir || st.Name != "docs" {
		t.Fatalf("StatMount docs = %+v, err=%v", st, err)
	}
	st, err = drv.StatMount(ctx, "a.txt")
	if err != nil || st.IsDir || st.Size != 5 {
		t.Fatalf("StatMount a.txt = %+v, err=%v", st, err)
	}
	if _, err := drv.StatMount(ctx, "missing.txt"); err == nil {
		t.Fatalf("StatMount missing should fail")
	}

	rc, size, err := drv.OpenMount(ctx, "a.txt")
	if err != nil {
		t.Fatalf("OpenMount error = %v", err)
	}
	defer rc.Close()
	buf := make([]byte, 16)
	n, _ := rc.Read(buf)
	if size != 5 || string(buf[:n]) != "hello" {
		t.Fatalf("OpenMount size=%d body=%q", size, string(buf[:n]))
	}

	if _, err := drv.ListDir(ctx, "../etc"); err == nil {
		t.Fatalf("ListDir traversal should fail")
	}
	if _, _, err := drv.OpenMount(ctx, ""); err == nil {
		t.Fatalf("OpenMount empty path should fail")
	}
}

func TestS3PutMountKeepsNameAndPrefix(t *testing.T) {
	var gotMethod, gotPath, gotBody string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotPath = r.URL.Path
		b, _ := io.ReadAll(r.Body)
		gotBody = string(b)
		w.Header().Set("ETag", `"etag-1"`)
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(server.Close)
	drv, err := New(storage.PolicyConfig{Config: map[string]any{
		"endpoint": server.URL, "bucket": "bucket", "access_key": "ak", "secret_key": "sk",
		"region": "us-east-1", "path_style": true, "path_prefix": "data",
	}})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	name := "docs/My Report 测试.txt"
	data := "hello mount"
	if err := drv.(*S3).PutMount(context.Background(), name, strings.NewReader(data), int64(len(data))); err != nil {
		t.Fatalf("PutMount error = %v", err)
	}
	if gotMethod != http.MethodPut || gotPath != "/bucket/data/"+name || !strings.Contains(gotBody, data) {
		t.Fatalf("PutMount 应保持原文件名与挂载前缀: method=%s path=%q body=%q", gotMethod, gotPath, gotBody)
	}
	if err := drv.(*S3).PutMount(context.Background(), "", strings.NewReader(""), 0); err == nil {
		t.Fatalf("PutMount empty path should fail")
	}
}
