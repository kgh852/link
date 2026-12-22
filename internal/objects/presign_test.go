package objects_test

import (
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/kgh852/link/internal/objects"
)

func TestPresignedDownloadServesFileAsAttachment(t *testing.T) {
	b, _, prefix := setup(t)
	key := prefix + "photo"
	if err := b.Put(t.Context(), key, strings.NewReader("jpeg bytes"), "image/jpeg"); err != nil {
		t.Fatal(err)
	}
	client := objects.NewClient(objects.Options{Endpoint: testEndpoint(t), Region: "us-east-1", AccessKey: "a", SecretKey: "b", PathStyle: true})
	presigner := objects.NewPresigner(client, testBucket, 10*time.Minute)

	raw, err := presigner.PresignDownload(t.Context(), key, "바다 사진.jpg")
	if err != nil {
		t.Fatal(err)
	}

	u, _ := url.Parse(raw)
	if u.Query().Get("X-Amz-Expires") != "600" {
		t.Errorf("X-Amz-Expires = %q, want 600", u.Query().Get("X-Amz-Expires"))
	}
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, raw, nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || string(body) != "jpeg bytes" {
		t.Fatalf("GET presigned URL: %d %q", resp.StatusCode, body)
	}
	disposition, params, err := mime.ParseMediaType(resp.Header.Get("Content-Disposition"))
	if err != nil || disposition != "attachment" || params["filename"] != "바다 사진.jpg" {
		t.Errorf("Content-Disposition %q parsed as %q %v (%v)", resp.Header.Get("Content-Disposition"), disposition, params, err)
	}
}

func TestPresignUsesTheClientEndpoint(t *testing.T) {
	client := objects.NewClient(objects.Options{Endpoint: "http://localhost:8333", Region: "us-east-1", AccessKey: "a", SecretKey: "b", PathStyle: true})

	raw, err := objects.NewPresigner(client, "link", time.Minute).PresignDownload(t.Context(), "bundles/1/x", "x")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(raw, "http://localhost:8333/link/bundles/1/x?") {
		t.Errorf("url = %s", raw)
	}
}

func TestPresignedViewIsInline(t *testing.T) {
	b, _, prefix := setup(t)
	key := prefix + "thumb.jpg"
	if err := b.Put(t.Context(), key, strings.NewReader("jpeg"), "image/jpeg"); err != nil {
		t.Fatal(err)
	}
	client := objects.NewClient(objects.Options{Endpoint: testEndpoint(t), Region: "us-east-1", AccessKey: "a", SecretKey: "b", PathStyle: true})

	raw, err := objects.NewPresigner(client, testBucket, time.Minute).PresignView(t.Context(), key)
	if err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, raw, nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Disposition") != "inline" || resp.Header.Get("Content-Type") != "image/jpeg" {
		t.Errorf("status %d disposition %q type %q", resp.StatusCode, resp.Header.Get("Content-Disposition"), resp.Header.Get("Content-Type"))
	}
}
