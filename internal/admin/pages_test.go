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

func TestListPage(t *testing.T) {
	f := newFixture(1 << 20)
	past := pageNow.Add(-time.Hour)
	limit := 1
	f.links.page = links.Page{Links: []links.Summary{
		{Link: links.Link{ID: 4, Code: "xss", Kind: links.KindBundle, Title: "<script>alert(1)</script>"}},
		{Link: links.Link{ID: 5, Code: "lock", Kind: links.KindBundle, Title: "Locked", PasswordHash: "secret-hash"}},
		{Link: links.Link{ID: 3, Code: "old", Kind: links.KindURL, TargetURL: "https://example.com", ExpiresAt: &past}},
		{Link: links.Link{ID: 2, Code: "off", Kind: links.KindURL, TargetURL: "https://example.com", Disabled: true}},
		{Link: links.Link{ID: 1, Code: "used", Kind: links.KindBundle, Title: "Used", MaxDownloads: &limit, DownloadCount: 1}, FileCount: 3, TotalSize: 3 << 20},
	}, Next: 1}

	status, body := page(t, f, "/admin?q=a%26b&kind=bundle")

	if status != http.StatusOK {
		t.Fatalf("status %d", status)
	}
	if f.links.filter.Query != "a&b" || f.links.filter.Kind != links.KindBundle {
		t.Errorf("filter %+v", f.links.filter)
	}
	for _, want := range []string{
		`&lt;script&gt;alert(1)&lt;/script&gt;</td>`, `href="/admin/links/4"`, "만료", "비활성", "횟수 소진", "3.0 MiB",
		`href="/admin?before=1&amp;kind=bundle&amp;q=a%26b"`, `value="a&amp;b"`,
		`<meta name="csrf-token" content="csrf-123">`, `Locked <span class="tag">잠김</span>`, `data-copy="https://go.example.com/xss"`, `<script src="/static/admin.js" defer></script>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %s", want)
		}
	}
	if strings.Contains(body, "<script>alert(1)") || strings.Contains(body, "secret-hash") {
		t.Error("title not escaped or hash in the page")
	}
}

func TestListPageWithoutNext(t *testing.T) {
	f := newFixture(1 << 20)
	f.links.page.Next = 0
	if _, body := page(t, f, "/admin"); strings.Contains(body, "before=") {
		t.Error("next link on the last page")
	}
}

func TestListPageBadParams(t *testing.T) {
	f := newFixture(1 << 20)
	if status, _ := page(t, f, "/admin?before=x"); status != http.StatusBadRequest {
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
		`data-delete-file="` + photoID.String() + `"`, `id="upload"`, `name="max_downloads"`, `name="password"`,
		"비밀번호 걸림",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %s", want)
		}
	}
	if strings.Contains(body, "secret-hash") || strings.Contains(body, "bundles/2/a") {
		t.Error("hash or object key in the page")
	}
	if status, _ := page(t, f, "/admin/links/9"); status != http.StatusNotFound {
		t.Errorf("unknown link: %d", status)
	}
}

func TestDetailPageForURLLink(t *testing.T) {
	f := newFixture(1 << 20)
	f.links.detail = &blog

	_, body := page(t, f, "/admin/links/1")

	if !strings.Contains(body, `name="target_url"`) || !strings.Contains(body, `value="https://example.com"`) || strings.Contains(body, `id="upload"`) {
		t.Errorf("url link page:\n%s", body)
	}
}

func TestNewPage(t *testing.T) {
	f := newFixture(1 << 20)
	status, body := page(t, f, "/admin/new")
	if status != http.StatusOK || !strings.Contains(body, `id="create-bundle"`) || !strings.Contains(body, `id="create-url"`) {
		t.Errorf("status %d", status)
	}
}

func TestDevBypassPageHasNoLogoutForm(t *testing.T) {
	f := newFixtureWith(1<<20, func(d *admin.Deps) {
		d.Session = func(context.Context) (string, string) { return "dev", "" }
	})
	_, body := page(t, f, "/admin")
	if strings.Contains(body, `action="/auth/logout"`) || !strings.Contains(body, "dev") {
		t.Error("logout form shown without a real session")
	}
}

func TestLogoutFormOnlyWithASession(t *testing.T) {
	f := newFixture(1 << 20)
	if _, body := page(t, f, "/admin"); !strings.Contains(body, `action="/auth/logout"`) || !strings.Contains(body, `name="csrf_token" value="csrf-123"`) {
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
