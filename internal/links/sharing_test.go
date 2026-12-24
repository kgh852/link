package links_test

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/google/uuid"

	"github.com/kgh852/link/internal/links"
)

type fakeResolver map[string]links.Link

func (r fakeResolver) Resolve(_ context.Context, code string) (links.Link, error) {
	l, ok := r[code]
	if !ok {
		return links.Link{}, links.ErrNotFound
	}
	return l, nil
}

type fakeShareRepo struct {
	files   map[int64][]links.File
	counted map[int64]int
	limit   map[int64]int
}

func (r *fakeShareRepo) FilesByLink(_ context.Context, linkID int64) ([]links.File, error) {
	return r.files[linkID], nil
}

func (r *fakeShareRepo) FileByID(_ context.Context, linkID int64, id uuid.UUID) (links.File, error) {
	for _, f := range r.files[linkID] {
		if f.ID == id {
			return f, nil
		}
	}
	return links.File{}, links.ErrNotFound
}

func (r *fakeShareRepo) CountDownload(_ context.Context, linkID int64) (links.Link, error) {
	if limit, ok := r.limit[linkID]; ok && r.counted[linkID] >= limit {
		return links.Link{}, links.ErrDownloadLimit
	}
	r.counted[linkID]++
	return links.Link{ID: linkID, DownloadCount: r.counted[linkID]}, nil
}

const brokenBody = "<broken>"

type fakeObjectReader map[string]string

func (o fakeObjectReader) Get(_ context.Context, key string) (io.ReadCloser, error) {
	body, ok := o[key]
	if !ok {
		return nil, errors.New("no such key " + key)
	}
	if body == brokenBody {
		return io.NopCloser(io.MultiReader(strings.NewReader("partial"), iotest.ErrReader(errors.New("connection reset")))), nil
	}
	return io.NopCloser(strings.NewReader(body)), nil
}

type fakePresigner struct {
	calls []string
	views []string
}

func (p *fakePresigner) PresignView(_ context.Context, key string) (string, error) {
	p.views = append(p.views, key)
	return "https://s3.example/" + key + "?view", nil
}

func (p *fakePresigner) PresignDownload(_ context.Context, key, filename string) (string, error) {
	p.calls = append(p.calls, key+"|"+filename)
	return "https://s3.example/" + key + "?sig", nil
}

var (
	photoID  = uuid.MustParse("0190a5f4-0000-7000-8000-0000000000aa")
	past     = now.Add(-time.Hour)
	limitOne = 1
	lockHash = mustHash("open sesame")
)

func mustHash(p string) string {
	h, err := links.HashPassword(p)
	if err != nil {
		panic(err)
	}
	return h
}

type sharingFixture struct {
	repo      *fakeShareRepo
	presigner *fakePresigner
	objects   fakeObjectReader
	sharing   *links.Sharing
	links     fakeResolver
}

func (f *sharingFixture) link(code string) links.Link {
	return f.links[code]
}

func newSharingFixture() *sharingFixture {
	photo := links.File{ID: photoID, LinkID: 1, ObjectKey: "bundles/1/photo", ThumbKey: "bundles/1/photo.thumb.jpg", Name: "바다.jpg"}
	f := &sharingFixture{
		repo: &fakeShareRepo{
			files:   map[int64][]links.File{1: {photo}, 4: {{ID: photoID, LinkID: 4, ObjectKey: "bundles/4/x", Name: "x"}}},
			counted: map[int64]int{},
			limit:   map[int64]int{},
		},
		presigner: &fakePresigner{},
		objects:   fakeObjectReader{"bundles/1/photo": "jpeg bytes"},
	}
	f.links = fakeResolver{
		"trip":   {ID: 1, Code: "trip", Kind: links.KindBundle, Title: "Trip"},
		"blog":   {ID: 2, Code: "blog", Kind: links.KindURL, TargetURL: "https://example.com"},
		"old":    {ID: 3, Code: "old", Kind: links.KindBundle, ExpiresAt: &past},
		"secret": {ID: 4, Code: "secret", Kind: links.KindBundle, PasswordHash: lockHash},
		"used":   {ID: 5, Code: "used", Kind: links.KindBundle, MaxDownloads: &limitOne, DownloadCount: 1},
		"off":    {ID: 6, Code: "off", Kind: links.KindBundle, Disabled: true},
		"empty":  {ID: 7, Code: "empty", Kind: links.KindBundle},
	}
	f.sharing = links.NewSharing(links.SharingDeps{
		Links:     f.links,
		Repo:      f.repo,
		Presigner: f.presigner,
		Objects:   f.objects,
		Now:       func() time.Time { return now },
	})
	return f
}

func TestOpenBundle(t *testing.T) {
	f := newSharingFixture()

	g, err := f.sharing.Open(t.Context(), f.link("trip"), false)

	if err != nil {
		t.Fatal(err)
	}
	if g.Link.Title != "Trip" || len(g.Files) != 1 || g.Files[0].Name != "바다.jpg" {
		t.Errorf("got %+v", g)
	}
}

func TestOpenRejections(t *testing.T) {
	cases := map[string]error{
		"missing": links.ErrNotFound,
		"blog":    links.ErrNotFound,
		"old":     links.ErrExpired,
		"off":     links.ErrDisabled,
		"secret":  links.ErrLocked,
	}
	for code, want := range cases {
		f := newSharingFixture()
		if _, err := f.sharing.Open(t.Context(), f.link(code), false); !errors.Is(err, want) {
			t.Errorf("%s: err = %v, want %v", code, err, want)
		}
	}
}

func TestOpenLockedBundleOnceUnlocked(t *testing.T) {
	f := newSharingFixture()
	if _, err := f.sharing.Open(t.Context(), f.link("secret"), true); err != nil {
		t.Error(err)
	}
}

func TestOpenShowsBundleWhoseDownloadsAreUsedUp(t *testing.T) {
	f := newSharingFixture()
	if _, err := f.sharing.Open(t.Context(), f.link("used"), false); err != nil {
		t.Errorf("gallery hidden after the last download: %v", err)
	}
}

func TestDownloadCountsThenPresigns(t *testing.T) {
	f := newSharingFixture()

	url, err := f.sharing.Download(t.Context(), f.link("trip"), photoID, false)

	if err != nil {
		t.Fatal(err)
	}
	if url != "https://s3.example/bundles/1/photo?sig" || f.repo.counted[1] != 1 {
		t.Errorf("url %q counted %d", url, f.repo.counted[1])
	}
	if len(f.presigner.calls) != 1 || f.presigner.calls[0] != "bundles/1/photo|바다.jpg" {
		t.Errorf("presign calls %v", f.presigner.calls)
	}
}

func TestDownloadRejectionsCountNothing(t *testing.T) {
	cases := []struct {
		code string
		file uuid.UUID
		want error
	}{
		{"missing", photoID, links.ErrNotFound},
		{"blog", photoID, links.ErrNotFound},
		{"old", photoID, links.ErrExpired},
		{"used", photoID, links.ErrDownloadLimit},
		{"secret", photoID, links.ErrLocked},
		{"trip", uuid.New(), links.ErrNotFound},
	}
	for _, tc := range cases {
		f := newSharingFixture()
		_, err := f.sharing.Download(t.Context(), f.link(tc.code), tc.file, false)
		if !errors.Is(err, tc.want) {
			t.Errorf("%s: err = %v, want %v", tc.code, err, tc.want)
		}
		if len(f.presigner.calls) != 0 || len(f.repo.counted) != 0 {
			t.Errorf("%s: counted %v presigned %v", tc.code, f.repo.counted, f.presigner.calls)
		}
	}
}

func TestDownloadRespectsTheAtomicCounter(t *testing.T) {
	f := newSharingFixture()
	f.repo.limit[1] = 0

	_, err := f.sharing.Download(t.Context(), f.link("trip"), photoID, false)

	if !errors.Is(err, links.ErrDownloadLimit) || len(f.presigner.calls) != 0 {
		t.Errorf("err = %v, presigned %v", err, f.presigner.calls)
	}
}

func TestUnlock(t *testing.T) {
	f := newSharingFixture()

	l, err := f.sharing.Unlock(t.Context(), "secret", "open sesame")
	if err != nil || l.Code != "secret" {
		t.Fatalf("right password: %+v %v", l, err)
	}
	if _, err := f.sharing.Unlock(t.Context(), "secret", "Open sesame"); !errors.Is(err, links.ErrWrongPassword) {
		t.Errorf("wrong password: err = %v", err)
	}
	if _, err := f.sharing.Unlock(t.Context(), "trip", "anything"); !errors.Is(err, links.ErrNotFound) {
		t.Errorf("bundle without password: err = %v", err)
	}
	if _, err := f.sharing.Unlock(t.Context(), "old", "anything"); !errors.Is(err, links.ErrGone) {
		t.Errorf("expired: err = %v", err)
	}
	if strings.Contains(lockHash, "open sesame") {
		t.Fatal("fixture broken")
	}
}

func TestThumbnailPresignsInlineWithoutCounting(t *testing.T) {
	f := newSharingFixture()

	url, err := f.sharing.Thumbnail(t.Context(), f.link("trip"), photoID, false)

	if err != nil || url != "https://s3.example/bundles/1/photo.thumb.jpg?view" {
		t.Fatalf("url %q err %v", url, err)
	}
	if len(f.repo.counted) != 0 || len(f.presigner.calls) != 0 {
		t.Errorf("thumbnail counted as a download: %v %v", f.repo.counted, f.presigner.calls)
	}
}

func TestThumbnailRejections(t *testing.T) {
	cases := []struct {
		code string
		file uuid.UUID
		want error
	}{
		{"secret", photoID, links.ErrLocked},
		{"old", photoID, links.ErrExpired},
		{"blog", photoID, links.ErrNotFound},
		{"trip", uuid.New(), links.ErrNotFound},
	}
	for _, tc := range cases {
		f := newSharingFixture()
		if _, err := f.sharing.Thumbnail(t.Context(), f.link(tc.code), tc.file, false); !errors.Is(err, tc.want) {
			t.Errorf("%s: err = %v, want %v", tc.code, err, tc.want)
		}
	}
}

func TestThumbnailOfFileWithoutOne(t *testing.T) {
	f := newSharingFixture()
	f.repo.files[1] = []links.File{{ID: photoID, LinkID: 1, ObjectKey: "bundles/1/doc", Name: "a.pdf"}}

	if _, err := f.sharing.Thumbnail(t.Context(), f.link("trip"), photoID, false); !errors.Is(err, links.ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
}

func TestThumbnailStillShownWhenDownloadsAreUsedUp(t *testing.T) {
	f := newSharingFixture()
	f.repo.files[5] = []links.File{{ID: photoID, LinkID: 5, ThumbKey: "t"}}
	if _, err := f.sharing.Thumbnail(t.Context(), f.link("used"), photoID, false); err != nil {
		t.Error(err)
	}
}

func TestViewPresignsTheOriginalInlineWithoutCounting(t *testing.T) {
	f := newSharingFixture()

	url, err := f.sharing.View(t.Context(), f.link("trip"), photoID, false)

	if err != nil || url != "https://s3.example/bundles/1/photo?view" {
		t.Fatalf("url %q err %v", url, err)
	}
	if len(f.repo.counted) != 0 || len(f.presigner.calls) != 0 {
		t.Errorf("view counted as a download: %v %v", f.repo.counted, f.presigner.calls)
	}
}

func TestViewRejections(t *testing.T) {
	cases := []struct {
		code string
		file uuid.UUID
		want error
	}{
		{"secret", photoID, links.ErrLocked},
		{"old", photoID, links.ErrExpired},
		{"off", photoID, links.ErrDisabled},
		{"blog", photoID, links.ErrNotFound},
		{"trip", uuid.New(), links.ErrNotFound},
	}
	for _, tc := range cases {
		f := newSharingFixture()
		if _, err := f.sharing.View(t.Context(), f.link(tc.code), tc.file, false); !errors.Is(err, tc.want) {
			t.Errorf("%s: err = %v, want %v", tc.code, err, tc.want)
		}
	}
}

func TestViewOnlyServesDecodedImages(t *testing.T) {
	f := newSharingFixture()
	f.repo.files[1] = []links.File{{ID: photoID, LinkID: 1, ObjectKey: "bundles/1/page.html", Name: "page.html"}}

	if _, err := f.sharing.View(t.Context(), f.link("trip"), photoID, false); !errors.Is(err, links.ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
}
