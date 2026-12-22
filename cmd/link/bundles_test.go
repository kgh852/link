package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"

	"github.com/kgh852/link/internal/objects"
	"github.com/kgh852/link/internal/store/storetest"
)

func post(t *testing.T, url, contentType string, body *bytes.Buffer) (int, map[string]any) {
	t.Helper()
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, url, body)
	req.Header.Set("Content-Type", contentType)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func uploadBody(t *testing.T, name string, content []byte) (*bytes.Buffer, string) {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	part, err := w.CreateFormFile("file", name)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = part.Write(content)
	_ = w.Close()
	return &buf, w.FormDataContentType()
}

func TestAdminAPIIsNotMountedWithoutDevBypass(t *testing.T) {
	addr, _ := startApp(t, validEnv(storetest.New(t).URL, ""))

	status, _ := post(t, "http://"+addr+"/api/bundles", "application/json", bytes.NewBufferString(`{"title":"x"}`))

	if status != http.StatusNotFound {
		t.Errorf("status = %d, want 404 while login does not exist", status)
	}
}

func TestBundleUploadStoresObjectAndRow(t *testing.T) {
	endpoint := os.Getenv("LINK_TEST_S3_ENDPOINT")
	if endpoint == "" {
		t.Skip("LINK_TEST_S3_ENDPOINT not set")
	}
	bucket := "link-e2e"
	client := objects.NewClient(objects.Options{Endpoint: endpoint, Region: "us-east-1", AccessKey: "a", SecretKey: "b", PathStyle: true})
	_, err := client.CreateBucket(t.Context(), &s3.CreateBucketInput{Bucket: &bucket})
	var owned *types.BucketAlreadyOwnedByYou
	if err != nil && !errors.As(err, &owned) {
		t.Fatal(err)
	}
	parts := recordParts(t, endpoint)
	db := storetest.New(t)
	env := validEnv(db.URL, "")
	env["LINK_S3_ENDPOINT"], env["LINK_S3_BUCKET"], env["LINK_DEV_ADMIN_BYPASS"] = parts.url, bucket, "true"
	env["LINK_UPLOAD_PART_SIZE"] = "5MiB"
	addr, _ := startApp(t, env)
	base := "http://" + addr + "/api/bundles"

	status, created := post(t, base, "application/json", bytes.NewBufferString(`{"title":"Trip"}`))
	if status != http.StatusCreated {
		t.Fatalf("create bundle: %d %v", status, created)
	}
	id := int64(created["id"].(float64))
	png := append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{1}, 11<<20)...)
	body, contentType := uploadBody(t, "beach.png", png)
	status, file := post(t, fmt.Sprintf("%s/%d/files", base, id), contentType, body)
	if status != http.StatusCreated || file["content_type"] != "image/png" || file["size"] != float64(len(png)) {
		t.Fatalf("upload: %d %v", status, file)
	}

	if sizes := parts.sizes(); len(sizes) != 3 || sizes[0] != 5<<20 {
		t.Errorf("part sizes %v, want 3 parts starting at the configured 5 MiB", sizes)
	}

	key := fmt.Sprintf("bundles/%d/%s", id, file["id"])
	head, err := client.HeadObject(t.Context(), &s3.HeadObjectInput{Bucket: &bucket, Key: &key})
	if err != nil || *head.ContentLength != int64(len(png)) {
		t.Fatalf("object %s: %v", key, err)
	}

	req, _ := http.NewRequestWithContext(t.Context(), http.MethodDelete, fmt.Sprintf("%s/%d/files/%s", base, id, file["id"]), nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("delete: %d", resp.StatusCode)
	}
	if _, err := client.HeadObject(t.Context(), &s3.HeadObjectInput{Bucket: &bucket, Key: &key}); err == nil ||
		!strings.Contains(err.Error(), "404") && !strings.Contains(err.Error(), "NotFound") {
		t.Errorf("object after delete: %v", err)
	}
}

type partRecorder struct {
	url string
	mu  sync.Mutex
	got []int64
}

func recordParts(t *testing.T, endpoint string) *partRecorder {
	t.Helper()
	target, err := url.Parse(endpoint)
	if err != nil {
		t.Fatal(err)
	}
	rec := &partRecorder{}
	proxy := httputil.NewSingleHostReverseProxy(target)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && r.URL.Query().Has("partNumber") {
			rec.mu.Lock()
			rec.got = append(rec.got, r.ContentLength)
			rec.mu.Unlock()
		}
		proxy.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	rec.url = srv.URL
	return rec
}

func (p *partRecorder) sizes() []int64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	sorted := slices.Clone(p.got)
	slices.Sort(sorted)
	slices.Reverse(sorted)
	return sorted
}
