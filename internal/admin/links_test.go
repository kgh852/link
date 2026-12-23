package admin_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/kgh852/link/internal/links"
)

var (
	created  = time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	trip     = links.Link{ID: 2, Code: "trip", Kind: links.KindBundle, Title: "Trip", PasswordHash: "secret-hash", DownloadCount: 1, CreatedAt: created, UpdatedAt: created}
	blog     = links.Link{ID: 1, Code: "blog", Kind: links.KindURL, TargetURL: "https://example.com", CreatedAt: created, UpdatedAt: created}
	photoID  = uuid.MustParse("0190a5f4-0000-7000-8000-0000000000aa")
	tripFile = links.File{ID: photoID, LinkID: 2, ObjectKey: "bundles/2/a", ThumbKey: "bundles/2/a.thumb.jpg", Name: "a.jpg", Size: 10, ContentType: "image/jpeg", Width: 4, Height: 3}
)

type fakeLinks struct {
	filter  links.ListFilter
	page    links.Page
	patch   links.Patch
	patchID int64
	newURL  links.NewURLLink
	deleted int64
	detail  *links.Link
	err     error
}

func newFakeLinks() *fakeLinks {
	return &fakeLinks{page: links.Page{Links: []links.Summary{{Link: trip, FileCount: 1, TotalSize: 10}, {Link: blog}}, Next: 1}}
}

func (f *fakeLinks) ListLinks(_ context.Context, filter links.ListFilter) (links.Page, error) {
	f.filter = filter
	return f.page, f.err
}

func (f *fakeLinks) LinkDetail(_ context.Context, id int64) (links.Link, []links.File, error) {
	if f.detail != nil && f.detail.ID == id {
		return *f.detail, nil, nil
	}
	if id != 2 {
		return links.Link{}, nil, links.ErrNotFound
	}
	return trip, []links.File{tripFile}, nil
}

func (f *fakeLinks) UpdateLink(_ context.Context, id int64, p links.Patch) (links.Link, error) {
	f.patchID, f.patch = id, p
	if f.err != nil {
		return links.Link{}, f.err
	}
	return trip, nil
}

func (f *fakeLinks) DeleteLink(_ context.Context, id int64) ([]links.File, error) {
	if id != 2 {
		return nil, links.ErrNotFound
	}
	f.deleted = id
	return []links.File{tripFile}, nil
}

func (f *fakeLinks) CreateURLLink(_ context.Context, in links.NewURLLink) (links.Link, error) {
	f.newURL = in
	if f.err != nil {
		return links.Link{}, f.err
	}
	return blog, nil
}

func call(t *testing.T, f *fixture, method, target, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), method, target, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	return f.do(req)
}

func TestListLinks(t *testing.T) {
	f := newFixture(1 << 20)

	rec := call(t, f, http.MethodGet, "/api/links?q=tr%25ip&kind=bundle&before=40&limit=2", "")

	if rec.Code != http.StatusOK {
		t.Fatalf("status %d %s", rec.Code, rec.Body)
	}
	if f.links.filter != (links.ListFilter{Query: "tr%ip", Kind: links.KindBundle, Before: 40, Limit: 2}) {
		t.Errorf("filter %+v", f.links.filter)
	}
	body := decode(t, rec)
	items := body["links"].([]any)
	first := items[0].(map[string]any)
	if len(items) != 2 || body["next"] != "1" || first["code"] != "trip" || first["url"] != "https://go.example.com/trip" ||
		first["file_count"] != float64(1) || first["total_size"] != float64(10) || first["locked"] != true ||
		first["kind"] != "bundle" || first["download_count"] != float64(1) {
		t.Errorf("body %v", body)
	}
	if strings.Contains(rec.Body.String(), "secret-hash") || strings.Contains(rec.Body.String(), "password_hash") {
		t.Error("password hash in list")
	}
}

func TestListWithoutNextPage(t *testing.T) {
	f := newFixture(1 << 20)
	f.links.page.Next = 0

	if body := decode(t, call(t, f, http.MethodGet, "/api/links", "")); body["next"] != nil {
		t.Errorf("next %v, want null", body["next"])
	}
}

func TestListBadParams(t *testing.T) {
	for _, q := range []string{"before=x", "limit=ten", "before=-1"} {
		f := newFixture(1 << 20)
		if rec := call(t, f, http.MethodGet, "/api/links?"+q, ""); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: %d", q, rec.Code)
		}
	}
}

func TestLinkDetailIncludesFiles(t *testing.T) {
	f := newFixture(1 << 20)

	rec := call(t, f, http.MethodGet, "/api/links/2", "")

	body := decode(t, rec)
	files, _ := body["files"].([]any)
	if rec.Code != http.StatusOK || body["code"] != "trip" || len(files) != 1 {
		t.Fatalf("%d %v", rec.Code, body)
	}
	file := files[0].(map[string]any)
	if file["id"] != photoID.String() || file["name"] != "a.jpg" || file["thumbnail"] != true || file["width"] != float64(4) {
		t.Errorf("file %v", file)
	}
	if strings.Contains(rec.Body.String(), "bundles/2") {
		t.Error("object keys exposed")
	}
	if rec := call(t, f, http.MethodGet, "/api/links/9", ""); rec.Code != http.StatusNotFound {
		t.Errorf("unknown: %d", rec.Code)
	}
}

func TestPatchKeepsPresenceAndNull(t *testing.T) {
	f := newFixture(1 << 20)

	rec := call(t, f, http.MethodPatch, "/api/links/2", `{"expires_at":null,"disabled":true,"password":null,"max_downloads":5,"title":"New"}`)

	if rec.Code != http.StatusOK {
		t.Fatalf("status %d %s", rec.Code, rec.Body)
	}
	p := f.links.patch
	if f.links.patchID != 2 || !p.ExpiresAt.Present || p.ExpiresAt.Value != nil || p.Disabled != links.Set(true) ||
		p.Password != links.Set("") || *p.MaxDownloads.Value != 5 || p.Title != links.Set("New") || p.TargetURL.Present {
		t.Errorf("patch %+v", p)
	}
}

func TestPatchValues(t *testing.T) {
	f := newFixture(1 << 20)

	call(t, f, http.MethodPatch, "/api/links/1", `{"expires_at":"2030-01-02T03:04:05Z","target_url":"https://example.org","password":"pw","max_downloads":null}`)

	p := f.links.patch
	want := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	if !p.ExpiresAt.Value.Equal(want) || p.TargetURL != links.Set("https://example.org") || p.Password != links.Set("pw") ||
		!p.MaxDownloads.Present || p.MaxDownloads.Value != nil || p.Disabled.Present || p.Title.Present {
		t.Errorf("patch %+v", p)
	}
}

func TestPatchRequestErrors(t *testing.T) {
	cases := map[string]string{
		"unknown field":      `{"code":"new"}`,
		"disabled null":      `{"disabled":null}`,
		"title null":         `{"title":null}`,
		"target null":        `{"target_url":null}`,
		"wrong type":         `{"disabled":"yes"}`,
		"bad date":           `{"expires_at":"tomorrow"}`,
		"not an object":      `[1]`,
		"malformed":          `{"title":`,
		"max downloads text": `{"max_downloads":"3"}`,
	}
	for name, body := range cases {
		f := newFixture(1 << 20)
		if rec := call(t, f, http.MethodPatch, "/api/links/2", body); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
		}
		if f.links.patchID != 0 {
			t.Errorf("%s: reached the service", name)
		}
	}
}

func TestPatchNeedsJSON(t *testing.T) {
	f := newFixture(1 << 20)
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPatch, "/api/links/2", strings.NewReader(`disabled=true`))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if rec := f.do(req); rec.Code != http.StatusUnsupportedMediaType {
		t.Errorf("status %d", rec.Code)
	}
}

func TestPatchServiceErrors(t *testing.T) {
	cases := map[error]int{links.ErrInvalidInput: http.StatusBadRequest, links.ErrNotFound: http.StatusNotFound}
	for err, want := range cases {
		f := newFixture(1 << 20)
		f.links.err = err
		if rec := call(t, f, http.MethodPatch, "/api/links/2", `{"disabled":true}`); rec.Code != want {
			t.Errorf("%v: %d", err, rec.Code)
		}
	}
}

func TestDeleteLinkRemovesObjectsAfterTheRow(t *testing.T) {
	f := newFixture(1 << 20)

	rec := call(t, f, http.MethodDelete, "/api/links/2", "")

	if rec.Code != http.StatusNoContent || f.links.deleted != 2 || len(f.files.removed) != 1 || f.files.removed[0].ID != photoID {
		t.Errorf("status %d deleted %d removed %v", rec.Code, f.links.deleted, f.files.removed)
	}
	if rec := call(t, f, http.MethodDelete, "/api/links/9", ""); rec.Code != http.StatusNotFound {
		t.Errorf("unknown: %d", rec.Code)
	}
}

func TestCreateURLLink(t *testing.T) {
	f := newFixture(1 << 20)

	rec := call(t, f, http.MethodPost, "/api/links", `{"target_url":"https://example.com","code":"blog","expires_at":"2030-01-02T03:04:05Z"}`)

	if rec.Code != http.StatusCreated {
		t.Fatalf("status %d %s", rec.Code, rec.Body)
	}
	in := f.links.newURL
	if in.TargetURL != "https://example.com" || in.Code != "blog" || in.ExpiresAt == nil {
		t.Errorf("service got %+v", in)
	}
	body := decode(t, rec)
	if body["target_url"] != "https://example.com" || body["kind"] != "url" || body["url"] != "https://go.example.com/blog" {
		t.Errorf("body %v", body)
	}
	if rec := call(t, f, http.MethodPost, "/api/links", `{"target_url":"x","extra":1}`); rec.Code != http.StatusBadRequest {
		t.Errorf("unknown field: %d", rec.Code)
	}
}
