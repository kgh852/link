package public_test

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/kgh852/link/internal/links"
)

var (
	fileID     = uuid.MustParse("0190a5f4-0000-7000-8000-0000000000aa")
	docID      = uuid.MustParse("0190a5f4-0000-7000-8000-0000000000bb")
	one        = 1
	secretHash = func() string {
		h, err := links.HashPassword("pw")
		if err != nil {
			panic(err)
		}
		return h
	}()
)

type fakeShareRepo struct{ counted map[int64]int }

func (r *fakeShareRepo) FilesByLink(_ context.Context, linkID int64) ([]links.File, error) {
	return []links.File{
		{ID: fileID, LinkID: linkID, ObjectKey: "k", ThumbKey: "k.thumb.jpg", Width: 4000, Height: 3000, Name: "바다.jpg", Size: 2 << 20},
		{ID: docID, LinkID: linkID, ObjectKey: "d", Name: "계약서.pdf", Size: 10},
	}, nil
}

func (r *fakeShareRepo) FileByID(_ context.Context, linkID int64, id uuid.UUID) (links.File, error) {
	switch id {
	case fileID:
		return links.File{ID: id, LinkID: linkID, ObjectKey: "bundles/k", ThumbKey: "bundles/k.thumb.jpg", Name: "바다.jpg"}, nil
	case docID:
		return links.File{ID: id, LinkID: linkID, ObjectKey: "bundles/d", Name: "계약서.pdf"}, nil
	}
	return links.File{}, links.ErrNotFound
}

func (r *fakeShareRepo) CountDownload(_ context.Context, linkID int64) (links.Link, error) {
	r.counted[linkID]++
	return links.Link{ID: linkID}, nil
}

type fakePresigner struct{}

func (fakePresigner) PresignView(_ context.Context, key string) (string, error) {
	return "http://localhost:8333/link/" + key + "?view", nil
}

func (fakePresigner) PresignDownload(_ context.Context, key, _ string) (string, error) {
	return "http://localhost:8333/link/" + key + "?X-Amz-Signature=x", nil
}

func (f fixture) do(req *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	f.router.ServeHTTP(rec, req)
	return rec
}

func (f fixture) getWith(path string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, path, nil)
	for _, c := range cookies {
		req.AddCookie(c)
	}
	return f.do(req)
}

func (f fixture) unlock(code, password string) *httptest.ResponseRecorder {
	req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/"+code+"/unlock",
		strings.NewReader(url.Values{"password": {password}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return f.do(req)
}

func unlockCookie(t *testing.T, rec *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	for _, c := range rec.Result().Cookies() {
		if c.Name == "unlock" {
			return c
		}
	}
	t.Fatalf("no unlock cookie in %v", rec.Header().Values("Set-Cookie"))
	return nil
}

func TestGalleryListsFilesAndEscapesTitle(t *testing.T) {
	f := newFixture("")

	rec := f.get("/photos")

	body := rec.Body.String()
	if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("status %d type %q", rec.Code, rec.Header().Get("Content-Type"))
	}
	if !strings.Contains(body, `href="/static/site.css?v=`) {
		t.Error("stylesheet not versioned, so a CDN can serve an old one")
	}
	if !strings.Contains(body, "바다.jpg") || !strings.Contains(body, `href="/photos/f/`+docID.String()+`"`) || !strings.Contains(body, "10 B") {
		t.Errorf("file missing from gallery:\n%s", body)
	}
	if strings.Contains(body, "<script>alert(1)") || !strings.Contains(body, "&lt;script&gt;") {
		t.Error("title not escaped")
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("Cache-Control = %q", rec.Header().Get("Cache-Control"))
	}
	if !strings.Contains(f.scrape(), `link_redirects_total{kind="bundle"} 1`) {
		t.Error("gallery view not counted")
	}
}

func TestDownloadRedirectsToPresignedURL(t *testing.T) {
	f := newFixture("")

	rec := f.get("/photos/f/" + fileID.String())

	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "http://localhost:8333/link/bundles/k?X-Amz-Signature=x" {
		t.Fatalf("status %d Location %q", rec.Code, rec.Header().Get("Location"))
	}
	if rec.Header().Get("Cache-Control") != "no-store" || f.repo.counted[1] != 1 {
		t.Errorf("Cache-Control %q counted %d", rec.Header().Get("Cache-Control"), f.repo.counted[1])
	}
	if !strings.Contains(f.scrape(), `link_downloads_total{type="file"} 1`) {
		t.Error("download not counted in metrics")
	}
}

func TestDownloadFailures(t *testing.T) {
	cases := map[string]int{
		"/photos/f/" + uuid.NewString(): http.StatusNotFound,
		"/photos/f/not-a-uuid":          http.StatusNotFound,
		"/used/f/" + fileID.String():    http.StatusGone,
		"/oldbun/f/" + fileID.String():  http.StatusGone,
		"/blog/f/" + fileID.String():    http.StatusNotFound,
	}
	for path, want := range cases {
		f := newFixture("")
		rec := f.get(path)
		if rec.Code != want {
			t.Errorf("%s: status %d, want %d", path, rec.Code, want)
		}
		if strings.Contains(f.scrape(), "link_downloads_total{") {
			t.Errorf("%s: failed download counted", path)
		}
	}
}

func TestErrorPagesAreHTML(t *testing.T) {
	f := newFixture("")
	for path, text := range map[string]string{"/missing": "찾을 수 없습니다", "/oldbun": "더 이상 열 수 없습니다"} {
		rec := f.get(path)
		if !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/html") || !strings.Contains(rec.Body.String(), text) {
			t.Errorf("%s: %q %q", path, rec.Header().Get("Content-Type"), rec.Body.String())
		}
	}
}

func TestLockedBundleShowsPasswordForm(t *testing.T) {
	f := newFixture("")

	rec := f.get("/secret")

	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `action="/secret/unlock"`) || strings.Contains(rec.Body.String(), "바다.jpg") {
		t.Errorf("status %d body %s", rec.Code, rec.Body)
	}
}

func TestLockedDownloadSendsBackToForm(t *testing.T) {
	f := newFixture("")

	rec := f.get("/secret/f/" + fileID.String())

	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/secret" || f.repo.counted[2] != 0 {
		t.Errorf("status %d Location %q counted %d", rec.Code, rec.Header().Get("Location"), f.repo.counted[2])
	}
}

func TestWrongPasswordShowsFormAgain(t *testing.T) {
	f := newFixture("")

	rec := f.unlock("secret", "nope")

	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "맞지 않습니다") || len(rec.Result().Cookies()) != 0 {
		t.Errorf("status %d cookies %v", rec.Code, rec.Result().Cookies())
	}
}

func TestUnlockSetsScopedCookieThatOpensBundle(t *testing.T) {
	f := newFixture("")

	rec := f.unlock("secret", "pw")

	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/secret" {
		t.Fatalf("status %d Location %q", rec.Code, rec.Header().Get("Location"))
	}
	c := unlockCookie(t, rec)
	if c.Path != "/secret" || !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode || c.MaxAge != 12*60*60 {
		t.Errorf("cookie %+v", c)
	}
	if got := f.getWith("/secret", c); !strings.Contains(got.Body.String(), "바다.jpg") {
		t.Errorf("unlocked gallery: %d %s", got.Code, got.Body)
	}
	if got := f.getWith("/secret/f/"+fileID.String(), c); got.Code != http.StatusFound {
		t.Errorf("unlocked download: %d", got.Code)
	}
}

func TestUnlockCookieRejections(t *testing.T) {
	f := newFixture("")
	good := unlockCookie(t, f.unlock("secret", "pw"))
	tampered := *good
	tampered.Value = good.Value[:len(good.Value)-2] + "AA"

	if strings.Contains(f.getWith("/secret", &tampered).Body.String(), "바다.jpg") {
		t.Error("tampered cookie accepted")
	}
	if strings.Contains(f.getWith("/other", good).Body.String(), "바다.jpg") {
		t.Error("cookie for one bundle opened another")
	}
	*f.clock = now.Add(12*time.Hour + time.Second)
	if strings.Contains(f.getWith("/secret", good).Body.String(), "바다.jpg") {
		t.Error("cookie accepted after 12 hours")
	}
}

func TestUnlockUnknownOrUnlockedBundle(t *testing.T) {
	f := newFixture("")
	if rec := f.unlock("missing", "pw"); rec.Code != http.StatusNotFound {
		t.Errorf("missing: %d", rec.Code)
	}
	if rec := f.unlock("photos", "pw"); rec.Code != http.StatusNotFound {
		t.Errorf("no password set: %d", rec.Code)
	}
}

func TestStaticStylesheet(t *testing.T) {
	rec := newFixture("").get("/static/site.css")
	if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/css") {
		t.Errorf("status %d type %q", rec.Code, rec.Header().Get("Content-Type"))
	}
}

func TestPasswordChangeRevokesUnlockCookies(t *testing.T) {
	resolver := fakeResolver{"secret": {ID: 2, Code: "secret", Kind: links.KindBundle, PasswordHash: secretHash}}
	f := newFixtureWith("", resolver)
	cookie := unlockCookie(t, f.unlock("secret", "pw"))

	resolver["secret"] = links.Link{ID: 2, Code: "secret", Kind: links.KindBundle, PasswordHash: mustHashPassword("new")}

	if strings.Contains(f.getWith("/secret", cookie).Body.String(), "바다.jpg") {
		t.Error("cookie from the old password still opens the bundle")
	}
}

func TestOversizedUnlockFormIsRejected(t *testing.T) {
	f := newFixture("")
	body := "password=pw&padding=" + strings.Repeat("x", 8<<10)
	req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/secret/unlock", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	if rec := f.do(req); rec.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("status %d, want 413", rec.Code)
	}
}

func mustHashPassword(p string) string {
	h, err := links.HashPassword(p)
	if err != nil {
		panic(err)
	}
	return h
}

func TestMalformedUnlockFormIsBadRequest(t *testing.T) {
	f := newFixture("")
	req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/secret/unlock", strings.NewReader("password=%zz"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	if rec := f.do(req); rec.Code != http.StatusBadRequest {
		t.Errorf("status %d, want 400", rec.Code)
	}
}

func TestNoOpenRedirectFromCraftedPaths(t *testing.T) {
	f := newFixture("")
	paths := []string{
		"/%5Cevil.com/f/" + fileID.String(),
		"/%2F%2Fevil.com/f/" + fileID.String(),
		"/%5Cevil.com",
		"//evil.com/f/" + fileID.String(),
		"/@evil.com",
	}
	for _, path := range paths {
		req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", nil)
		req.URL.RawPath, req.URL.Path = path, mustUnescape(t, path)
		rec := f.do(req)
		if loc := rec.Header().Get("Location"); loc != "" && !strings.HasPrefix(loc, "http://localhost:8333/") && !strings.HasPrefix(loc, "/secret") {
			t.Errorf("%s redirected to %q", path, loc)
		}
	}
	post := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/", strings.NewReader("password=pw"))
	post.URL.RawPath, post.URL.Path = "/%5Cevil.com/unlock", `/\evil.com/unlock`
	post.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if loc := f.do(post).Header().Get("Location"); loc != "" {
		t.Errorf("unlock of crafted code redirected to %q", loc)
	}
}

func mustUnescape(t *testing.T, raw string) string {
	t.Helper()
	path, err := url.PathUnescape(raw)
	if err != nil {
		t.Fatal(err)
	}
	return path
}

func TestGalleryShowsThumbnailsThatOpenTheOriginal(t *testing.T) {
	body := newFixture("").get("/photos").Body.String()

	tile := `<a class="tile" id="` + fileID.String() + `" href="/photos/i/` + fileID.String() + `"><img src="/photos/t/` + fileID.String() + `" width="4000" height="3000" loading="lazy" alt="바다.jpg"></a>`
	if !strings.Contains(body, tile) {
		t.Errorf("tile missing, want %s in:\n%s", tile, body)
	}
	if strings.Contains(body, "/photos/t/"+docID.String()) || strings.Contains(body, "/photos/i/"+docID.String()) {
		t.Error("non-image shown as a photo")
	}
}

func TestImageAddressRedirectsToTheOriginal(t *testing.T) {
	f := newFixture("")

	rec := f.get("/photos/i/" + fileID.String())

	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "http://localhost:8333/link/bundles/k?view" {
		t.Fatalf("status %d Location %q", rec.Code, rec.Header().Get("Location"))
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("Cache-Control = %q", rec.Header().Get("Cache-Control"))
	}
	if f.repo.counted[1] != 0 || strings.Contains(f.scrape(), "link_downloads_total{") {
		t.Error("viewing counted as download")
	}
}

func TestImageAddressFailures(t *testing.T) {
	cases := map[string]int{
		"/photos/i/" + docID.String():  http.StatusNotFound,
		"/photos/i/nope":               http.StatusNotFound,
		"/secret/i/" + fileID.String(): http.StatusSeeOther,
		"/oldbun/i/" + fileID.String(): http.StatusGone,
	}
	for path, want := range cases {
		if rec := newFixture("").get(path); rec.Code != want {
			t.Errorf("%s: %d, want %d", path, rec.Code, want)
		}
	}
}

func TestThumbnailRedirect(t *testing.T) {
	f := newFixture("")

	rec := f.get("/photos/t/" + fileID.String())

	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "http://localhost:8333/link/bundles/k.thumb.jpg?view" {
		t.Fatalf("status %d Location %q", rec.Code, rec.Header().Get("Location"))
	}
	if f.repo.counted[1] != 0 || strings.Contains(f.scrape(), "link_downloads_total{") {
		t.Error("thumbnail counted as download")
	}
}

func TestThumbnailFailures(t *testing.T) {
	cases := map[string]int{
		"/photos/t/" + docID.String():  http.StatusNotFound,
		"/photos/t/nope":               http.StatusNotFound,
		"/secret/t/" + fileID.String(): http.StatusNotFound,
		"/oldbun/t/" + fileID.String(): http.StatusGone,
	}
	for path, want := range cases {
		if rec := newFixture("").get(path); rec.Code != want {
			t.Errorf("%s: %d, want %d", path, rec.Code, want)
		}
	}
}

type fakeObjects map[string]string

func (o fakeObjects) Get(_ context.Context, key string) (io.ReadCloser, error) {
	body, ok := o[key]
	if !ok {
		return nil, errors.New("no such key")
	}
	return io.NopCloser(strings.NewReader(body)), nil
}

func TestZipDownload(t *testing.T) {
	f := newFixture("")

	rec := f.get("/photos/zip")

	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	h := rec.Header()
	_, params, _ := mime.ParseMediaType(h.Get("Content-Disposition"))
	if h.Get("Content-Type") != "application/zip" || h.Get("Cache-Control") != "no-store" || params["filename"] != "<script>alert(1)</script>여행.zip" {
		t.Errorf("headers %v", h)
	}
	r, err := zip.NewReader(bytes.NewReader(rec.Body.Bytes()), int64(rec.Body.Len()))
	if err != nil || len(r.File) != 2 || r.File[0].Name != "바다.jpg" || r.File[1].Name != "계약서.pdf" {
		t.Fatalf("zip %v err %v", r, err)
	}
	if f.repo.counted[1] != 1 || !strings.Contains(f.scrape(), `link_downloads_total{type="zip"} 1`) {
		t.Errorf("counted %d, metrics:\n%s", f.repo.counted[1], f.scrape())
	}
}

func TestZipRefusals(t *testing.T) {
	cases := map[string]int{
		"/secret/zip": http.StatusSeeOther,
		"/used/zip":   http.StatusGone,
		"/oldbun/zip": http.StatusGone,
		"/blog/zip":   http.StatusNotFound,
		"/nope/zip":   http.StatusNotFound,
	}
	for path, want := range cases {
		rec := newFixture("").get(path)
		if rec.Code != want {
			t.Errorf("%s: %d, want %d", path, rec.Code, want)
		}
		if want == http.StatusSeeOther && rec.Header().Get("Location") != "/secret" {
			t.Errorf("%s: Location %q", path, rec.Header().Get("Location"))
		}
	}
}

func TestZipAbortsTheConnectionWhenStorageFailsMidway(t *testing.T) {
	f := newFixture("")
	delete(f.objects, "d")

	defer func() {
		if r, _ := recover().(error); !errors.Is(r, http.ErrAbortHandler) {
			t.Errorf("recovered %v, want http.ErrAbortHandler", r)
		}
		if !strings.Contains(f.scrape(), `link_dependency_errors_total{dependency="s3"} 1`) {
			t.Error("storage failure not counted")
		}
	}()
	f.get("/photos/zip")
}

func TestGalleryLinksTheZip(t *testing.T) {
	if body := newFixture("").get("/photos").Body.String(); !strings.Contains(body, `href="/photos/zip"`) {
		t.Errorf("zip link missing:\n%s", body)
	}
}
