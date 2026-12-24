package admin_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/kgh852/link/internal/admin"
	"github.com/kgh852/link/internal/links"
)

var pageNow = time.Date(2027, 6, 1, 0, 0, 0, 0, time.UTC)

type fakeViewPresigner struct{}

func (fakeViewPresigner) PresignView(_ context.Context, key string) (string, error) {
	return "https://s3.example/" + key + "?view", nil
}

func page(t *testing.T, f *fixture, target string) (int, string) {
	t.Helper()
	rec := call(t, f, http.MethodGet, target, "")
	if ct := rec.Header().Get("Content-Type"); rec.Code == http.StatusOK && ct != "text/html; charset=utf-8" {
		t.Errorf("%s: content type %q", target, ct)
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("%s: cacheable admin page", target)
	}
	return rec.Code, rec.Body.String()
}

func TestAdminRootOpensFiles(t *testing.T) {
	f := newFixture(1 << 20)
	rec := call(t, f, http.MethodGet, "/admin", "")
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/admin/shares" {
		t.Errorf("status %d location %q", rec.Code, rec.Header().Get("Location"))
	}
	if rec := call(t, f, http.MethodGet, "/admin/new", ""); rec.Code != http.StatusNotFound {
		t.Errorf("/admin/new still served: %d", rec.Code)
	}
}

func TestLinksTab(t *testing.T) {
	f := newFixture(1 << 20)
	past := pageNow.Add(-time.Hour)
	f.links.page = links.Page{Links: []links.Summary{
		{Link: links.Link{ID: 3, Code: "old", Kind: links.KindURL, TargetURL: "https://example.com/<b>", ExpiresAt: &past}},
		{Link: links.Link{ID: 2, Code: "off", Kind: links.KindURL, TargetURL: "https://example.com", Disabled: true}},
	}, Next: 2}

	status, body := page(t, f, "/admin/links?q=a%26b&kind=bundle")

	if status != http.StatusOK {
		t.Fatalf("status %d", status)
	}
	if f.links.filter.Query != "a&b" || f.links.filter.Kind != links.KindURL {
		t.Errorf("filter %+v, want the tab's kind whatever the query says", f.links.filter)
	}
	for _, want := range []string{
		`id="shorten"`, `name="target_url"`, `href="/admin/links" aria-current="page"`, `href="/admin/shares">`,
		"https://example.com/&lt;b&gt;", `href="/admin/links/3"`, "만료", "비활성",
		`href="/admin/links?before=2&amp;q=a%26b"`, `value="a&amp;b"`,
		`<meta name="csrf-token" content="csrf-123">`, `data-copy="https://go.example.com/old"`, `<script src="/static/admin.js?v=`, `<link rel="stylesheet" href="/static/site.css?v=`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %s", want)
		}
	}
	if strings.Contains(body, `id="dropzone"`) || strings.Contains(body, `name="expires_at"`) {
		t.Error("file dropzone or expiry on the links tab")
	}
}

func TestSharesTab(t *testing.T) {
	f := newFixture(1 << 20)
	limit := 1
	f.links.page = links.Page{Links: []links.Summary{
		{Link: links.Link{ID: 4, Code: "xss", Kind: links.KindBundle, Title: "<script>alert(1)</script>"}},
		{Link: links.Link{ID: 5, Code: "lock", Kind: links.KindBundle, Title: "Locked", PasswordHash: "secret-hash"}},
		{Link: links.Link{ID: 1, Code: "used", Kind: links.KindBundle, Title: "Used", MaxDownloads: &limit, DownloadCount: 1}, FileCount: 3, TotalSize: 3 << 20},
	}}

	status, body := page(t, f, "/admin/shares")

	if status != http.StatusOK || f.links.filter.Kind != links.KindBundle {
		t.Fatalf("status %d filter %+v", status, f.links.filter)
	}
	for _, want := range []string{
		`id="dropzone"`, `href="/admin/shares" aria-current="page"`,
		`&lt;script&gt;alert(1)&lt;/script&gt;`, `data-locked`, "횟수 소진", "3개 · 3.0 MiB", `href="/admin/links/1"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %s", want)
		}
	}
	for _, gone := range []string{`name="password"`, `name="expires_at"`, `name="max_downloads"`} {
		if strings.Contains(body, gone) {
			t.Errorf("%s still offered when creating a folder", gone)
		}
	}
	if strings.Contains(body, "<script>alert(1)") || strings.Contains(body, "secret-hash") || strings.Count(body, "data-locked") != 1 {
		t.Error("title not escaped, hash in the page, or lock shown on the wrong rows")
	}
	if strings.Contains(body, "before=") {
		t.Error("next link on the last page")
	}
}

func TestListPageBadParams(t *testing.T) {
	f := newFixture(1 << 20)
	if status, _ := page(t, f, "/admin/links?before=x"); status != http.StatusBadRequest {
		t.Errorf("status %d", status)
	}
}

func TestDetailPage(t *testing.T) {
	f := newFixture(1 << 20)

	status, body := page(t, f, "/admin/links/2")

	if status != http.StatusOK {
		t.Fatalf("status %d", status)
	}
	for _, want := range []string{
		`data-link-id="2"`, `data-kind="bundle"`, `<img src="/admin/links/2/files/` + photoID.String() + `/thumbnail"`,
		`data-delete-file="` + photoID.String() + `"`, `id="upload"`, `name="clear_password"`,
		`data-copy="https://go.example.com/trip/i/` + photoID.String() + `"`, "비밀번호 걸림", `href="/admin/shares" aria-current="page"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %s", want)
		}
	}
	if strings.Contains(body, "secret-hash") || strings.Contains(body, "bundles/2/a") {
		t.Error("hash or object key in the page")
	}
	for _, gone := range []string{`name="password"`, `name="expires_at"`, `name="max_downloads"`, `name="clear_limit"`, `name="clear_expiry"`} {
		if strings.Contains(body, gone) {
			t.Errorf("%s offered on a folder without it", gone)
		}
	}
	if status, _ := page(t, f, "/admin/links/9"); status != http.StatusNotFound {
		t.Errorf("unknown link: %d", status)
	}
}

func TestDetailPageForURLLink(t *testing.T) {
	f := newFixture(1 << 20)
	f.links.detail = &blog

	_, body := page(t, f, "/admin/links/1")

	if !strings.Contains(body, `name="target_url"`) || !strings.Contains(body, `value="https://example.com"`) || strings.Contains(body, `id="upload"`) || !strings.Contains(body, `href="/admin/links" aria-current="page"`) {
		t.Errorf("url link page:\n%s", body)
	}
}

func TestDevBypassPageHasNoLogoutForm(t *testing.T) {
	f := newFixtureWith(1<<20, func(d *admin.Deps) {
		d.Session = func(context.Context) (string, string) { return "dev", "" }
	})
	_, body := page(t, f, "/admin/links")
	if strings.Contains(body, `action="/auth/logout"`) || !strings.Contains(body, "dev") {
		t.Error("logout form shown without a real session")
	}
}

func TestLogoutFormOnlyWithASession(t *testing.T) {
	f := newFixture(1 << 20)
	if _, body := page(t, f, "/admin/links"); !strings.Contains(body, `action="/auth/logout"`) || !strings.Contains(body, `name="csrf_token" value="csrf-123"`) {
		t.Error("logout form missing")
	}
}

func TestThumbnailRedirect(t *testing.T) {
	f := newFixture(1 << 20)

	rec := call(t, f, http.MethodGet, "/admin/links/2/files/"+photoID.String()+"/thumbnail", "")
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Error("presigned redirect may be cached past its expiry")
	}

	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "https://s3.example/bundles/2/a.thumb.jpg?view" {
		t.Errorf("status %d location %q", rec.Code, rec.Header().Get("Location"))
	}
	for _, target := range []string{"/admin/links/2/files/nope/thumbnail", "/admin/links/2/files/" + uuid.NewString() + "/thumbnail", "/admin/links/9/files/" + photoID.String() + "/thumbnail"} {
		if rec := call(t, f, http.MethodGet, target, ""); rec.Code != http.StatusNotFound {
			t.Errorf("%s: %d", target, rec.Code)
		}
	}
}

func TestSharesNextPageStaysOnTheTab(t *testing.T) {
	f := newFixture(1 << 20)
	f.links.page = links.Page{Links: []links.Summary{{Link: links.Link{ID: 9, Code: "a", Kind: links.KindBundle, Title: "A"}}}, Next: 9}

	if _, body := page(t, f, "/admin/shares"); !strings.Contains(body, `href="/admin/shares?before=9"`) {
		t.Error("next page leaves the shares tab")
	}
}

func TestFileKindFollowsTheExtension(t *testing.T) {
	cases := map[string]string{"바다.jpg": "JPG 파일", "a.tar.gz": "GZ 파일", "README": "파일", ".env": "ENV 파일", "x.": "파일"}
	for name, want := range cases {
		if got := admin.FileKind(name); got != want {
			t.Errorf("%q: %q, want %q", name, got, want)
		}
	}
}

func TestDetailPageOffersToClearOldLimits(t *testing.T) {
	f := newFixture(1 << 20)
	limit, expires := 3, created.Add(time.Hour)
	old := trip
	old.MaxDownloads, old.ExpiresAt = &limit, &expires
	f.links.detail = &old

	_, body := page(t, f, "/admin/links/2")

	for _, want := range []string{`name="clear_password"`, `name="clear_limit"`, `name="clear_expiry"`} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %s", want)
		}
	}
}
