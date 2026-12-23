package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"io"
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

	"github.com/aws/aws-sdk-go-v2/aws"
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

func TestAdminAPINeedsLoginWithoutDevBypass(t *testing.T) {
	addr, _ := startApp(t, validEnv(storetest.New(t).URL, ""))

	status, _ := post(t, "http://"+addr+"/api/bundles", "application/json", bytes.NewBufferString(`{"title":"x"}`))

	if status != http.StatusUnauthorized {
		t.Errorf("status = %d, want 401 without a session", status)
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
	addr, metricsAddr := startApp(t, env)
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
	_, scraped := get(t.Context(), "http://"+metricsAddr+"/metrics")
	if want := fmt.Sprintf("link_upload_bytes_total %g", float64(len(png))); !strings.Contains(scraped, want) {
		t.Errorf("want %q in\n%s", want, grepLines(scraped, "link_upload_bytes_total"))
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

func e2eBucket(t *testing.T) string {
	t.Helper()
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
	return endpoint
}

type reply struct {
	status   int
	location string
	cookies  []*http.Cookie
	body     string
}

func send(t *testing.T, method, url, contentType, body string, cookies ...*http.Cookie) reply {
	t.Helper()
	req, _ := http.NewRequestWithContext(t.Context(), method, url, strings.NewReader(body))
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	for _, c := range cookies {
		req.AddCookie(c)
	}
	resp, err := (&http.Client{CheckRedirect: noRedirect}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return reply{status: resp.StatusCode, location: resp.Header.Get("Location"), cookies: resp.Cookies(), body: string(data)}
}

func TestRecipientUnlocksAndDownloadsOnce(t *testing.T) {
	endpoint := e2eBucket(t)
	internal := recordParts(t, endpoint)
	env := validEnv(storetest.New(t).URL, "")
	env["LINK_S3_ENDPOINT"], env["LINK_S3_PUBLIC_ENDPOINT"], env["LINK_S3_BUCKET"], env["LINK_DEV_ADMIN_BYPASS"] = internal.url, endpoint, "link-e2e", "true"
	addr, _ := startApp(t, env)
	site := "http://" + addr

	status, created := post(t, site+"/api/bundles", "application/json", bytes.NewBufferString(`{"title":"Trip","password":"pw","max_downloads":1}`))
	if status != http.StatusCreated {
		t.Fatalf("create: %d %v", status, created)
	}
	code := created["code"].(string)
	body, contentType := uploadBody(t, "바다.txt", []byte("sea water"))
	status, file := post(t, fmt.Sprintf("%s/api/bundles/%d/files", site, int64(created["id"].(float64))), contentType, body)
	if status != http.StatusCreated {
		t.Fatalf("upload: %d %v", status, file)
	}
	download := fmt.Sprintf("%s/%s/f/%s", site, code, file["id"])

	if page := send(t, http.MethodGet, site+"/"+code, "", "").body; !strings.Contains(page, "/"+code+"/unlock") {
		t.Fatalf("locked bundle did not show the form: %s", page)
	}
	if resp := send(t, http.MethodGet, download, "", ""); resp.status != http.StatusSeeOther {
		t.Fatalf("locked download: %d", resp.status)
	}
	unlocked := send(t, http.MethodPost, site+"/"+code+"/unlock", "application/x-www-form-urlencoded", "password=pw")
	if unlocked.status != http.StatusSeeOther || len(unlocked.cookies) != 1 {
		t.Fatalf("unlock: %d %v", unlocked.status, unlocked.cookies)
	}
	cookie := unlocked.cookies[0]
	if page := send(t, http.MethodGet, site+"/"+code, "", "", cookie).body; !strings.Contains(page, "바다.txt") {
		t.Fatalf("gallery after unlock: %s", page)
	}

	first := send(t, http.MethodGet, download, "", "", cookie)
	location := first.location
	if first.status != http.StatusFound || !strings.HasPrefix(location, endpoint+"/link-e2e/") {
		t.Fatalf("download: %d %q", first.status, location)
	}
	if got := send(t, http.MethodGet, location, "", "").body; got != "sea water" {
		t.Errorf("presigned URL served %q", got)
	}
	if again := send(t, http.MethodGet, download, "", "", cookie); again.status != http.StatusGone {
		t.Errorf("second download with max_downloads 1: %d, want 410", again.status)
	}
}

func TestUploadedImageGetsThumbnail(t *testing.T) {
	endpoint := e2eBucket(t)
	env := validEnv(storetest.New(t).URL, "")
	env["LINK_S3_ENDPOINT"], env["LINK_S3_BUCKET"], env["LINK_DEV_ADMIN_BYPASS"] = endpoint, "link-e2e", "true"
	addr, _ := startApp(t, env)
	site := "http://" + addr

	_, created := post(t, site+"/api/bundles", "application/json", bytes.NewBufferString(`{"title":"Pics"}`))
	var src bytes.Buffer
	if err := png.Encode(&src, image.NewRGBA(image.Rect(0, 0, 800, 600))); err != nil {
		t.Fatal(err)
	}
	body, contentType := uploadBody(t, "wide.png", src.Bytes())
	status, file := post(t, fmt.Sprintf("%s/api/bundles/%d/files", site, int64(created["id"].(float64))), contentType, body)
	if status != http.StatusCreated || file["width"] != float64(800) || file["height"] != float64(600) {
		t.Fatalf("upload: %d %v", status, file)
	}

	thumb := send(t, http.MethodGet, fmt.Sprintf("%s/%s/t/%s", site, created["code"], file["id"]), "", "")
	if thumb.status != http.StatusFound {
		t.Fatalf("thumbnail route: %d", thumb.status)
	}
	img, err := jpeg.Decode(strings.NewReader(send(t, http.MethodGet, thumb.location, "", "").body))
	if err != nil {
		t.Fatalf("thumbnail is not a JPEG: %v", err)
	}
	if b := img.Bounds(); b.Dx() != 480 || b.Dy() != 360 {
		t.Errorf("thumbnail %v, want 480x360", b)
	}
}

func TestRecipientDownloadsTheWholeBundleAsZip(t *testing.T) {
	endpoint := e2eBucket(t)
	env := validEnv(storetest.New(t).URL, "")
	env["LINK_S3_ENDPOINT"], env["LINK_S3_BUCKET"], env["LINK_DEV_ADMIN_BYPASS"] = endpoint, "link-e2e", "true"
	addr, _ := startApp(t, env)
	site := "http://" + addr

	_, created := post(t, site+"/api/bundles", "application/json", bytes.NewBufferString(`{"title":"여행","max_downloads":1}`))
	big := bytes.Repeat([]byte("0123456789abcdef"), 6<<20/16)
	for name, data := range map[string][]byte{"big.bin": big, "메모.txt": []byte("hello")} {
		body, contentType := uploadBody(t, name, data)
		if status, _ := post(t, fmt.Sprintf("%s/api/bundles/%d/files", site, int64(created["id"].(float64))), contentType, body); status != http.StatusCreated {
			t.Fatalf("upload %s: %d", name, status)
		}
	}

	got := send(t, http.MethodGet, fmt.Sprintf("%s/%s/zip", site, created["code"]), "", "")
	if got.status != http.StatusOK {
		t.Fatalf("zip: %d", got.status)
	}
	r, err := zip.NewReader(strings.NewReader(got.body), int64(len(got.body)))
	if err != nil {
		t.Fatal(err)
	}
	entries := map[string][]byte{}
	for _, f := range r.File {
		rc, _ := f.Open()
		entries[f.Name], _ = io.ReadAll(rc)
		_ = rc.Close()
	}
	if !bytes.Equal(entries["big.bin"], big) || string(entries["메모.txt"]) != "hello" || len(entries) != 2 {
		t.Errorf("entries: %d, big %d bytes", len(entries), len(entries["big.bin"]))
	}
	if again := send(t, http.MethodGet, fmt.Sprintf("%s/%s/zip", site, created["code"]), "", ""); again.status != http.StatusGone {
		t.Errorf("second zip: %d, want 410 after the one allowed download", again.status)
	}
}

func TestAdminManagesLinksEndToEnd(t *testing.T) {
	redisURL := os.Getenv("LINK_TEST_REDIS_URL")
	if redisURL == "" {
		t.Skip("LINK_TEST_REDIS_URL not set")
	}
	endpoint := e2eBucket(t)
	env := validEnv(storetest.New(t).URL, "")
	env["LINK_S3_ENDPOINT"], env["LINK_S3_BUCKET"], env["LINK_DEV_ADMIN_BYPASS"] = endpoint, "link-e2e", "true"
	env["LINK_REDIS_URL"] = redisURL
	addr, _ := startApp(t, env)
	site := "http://" + addr

	_, b := post(t, site+"/api/bundles", "application/json", bytes.NewBufferString(`{"title":"Manage"}`))
	id := int64(b["id"].(float64))
	var src bytes.Buffer
	_ = png.Encode(&src, image.NewRGBA(image.Rect(0, 0, 50, 50)))
	body, contentType := uploadBody(t, "a.png", src.Bytes())
	_, uploaded := post(t, fmt.Sprintf("%s/api/bundles/%d/files", site, id), contentType, body)
	if got := send(t, http.MethodGet, fmt.Sprintf("%s/%s", site, b["code"]), "", ""); got.status != http.StatusOK {
		t.Fatalf("gallery before disabling: %d", got.status)
	}

	list := send(t, http.MethodGet, site+"/api/links?kind=bundle&q=Manage", "", "")
	if list.status != http.StatusOK || !strings.Contains(list.body, `"file_count":1`) {
		t.Fatalf("list %d %s", list.status, list.body)
	}
	patch := send(t, http.MethodPatch, fmt.Sprintf("%s/api/links/%d", site, id), "application/json", `{"disabled":true}`)
	if patch.status != http.StatusOK {
		t.Fatalf("patch %d %s", patch.status, patch.body)
	}
	if got := send(t, http.MethodGet, fmt.Sprintf("%s/%s", site, b["code"]), "", ""); got.status != http.StatusGone {
		t.Errorf("gallery right after disabling: %d, want 410 (cache entry dropped)", got.status)
	}

	if del := send(t, http.MethodDelete, fmt.Sprintf("%s/api/links/%d", site, id), "", ""); del.status != http.StatusNoContent {
		t.Fatalf("delete %d %s", del.status, del.body)
	}
	if got := send(t, http.MethodGet, fmt.Sprintf("%s/%s", site, b["code"]), "", ""); got.status != http.StatusNotFound {
		t.Errorf("after delete: %d", got.status)
	}
	client := objects.NewClient(objects.Options{Endpoint: endpoint, Region: "us-east-1", AccessKey: "a", SecretKey: "b", PathStyle: true})
	prefix := fmt.Sprintf("bundles/%d/%s", id, uploaded["id"])
	left, err := client.ListObjectsV2(t.Context(), &s3.ListObjectsV2Input{Bucket: aws.String("link-e2e"), Prefix: &prefix})
	if err != nil {
		t.Fatal(err)
	}
	if len(left.Contents) != 0 {
		t.Errorf("%d objects left under %s", len(left.Contents), prefix)
	}
}

func grepLines(text, substr string) string {
	var out []string
	for _, line := range strings.Split(text, "\n") {
		if strings.Contains(line, substr) {
			out = append(out, line)
		}
	}
	return strings.Join(out, "\n")
}
