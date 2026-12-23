package links_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/kgh852/link/internal/links"
)

func (r *fakeRepo) byID(id int64) (links.Link, bool) {
	for _, l := range r.byCode {
		if l.ID == id {
			return l, true
		}
	}
	return links.Link{}, false
}

func (r *fakeRepo) LinkByID(_ context.Context, id int64) (links.Link, error) {
	if l, ok := r.byID(id); ok {
		return l, nil
	}
	return links.Link{}, links.ErrNotFound
}

func (r *fakeRepo) ListLinks(_ context.Context, f links.ListFilter) ([]links.Summary, error) {
	r.lastFilter = f
	out := []links.Summary{}
	for id := int64(100); id > 0 && len(out) < f.Limit; id-- {
		if f.Before != 0 && id >= f.Before {
			continue
		}
		if id <= int64(r.listed) {
			out = append(out, links.Summary{Link: links.Link{ID: id}})
		}
	}
	return out, nil
}

func (r *fakeRepo) FilesByLink(_ context.Context, id int64) ([]links.File, error) {
	return r.files[id], nil
}

func (r *fakeRepo) UpdateLink(_ context.Context, id int64, c links.Change) (links.Link, error) {
	l, ok := r.byID(id)
	if !ok {
		return links.Link{}, links.ErrNotFound
	}
	r.changes = append(r.changes, c)
	if c.Disabled.Present {
		l.Disabled = c.Disabled.Value
	}
	r.byCode[l.Code] = l
	return l, nil
}

func (r *fakeRepo) DeleteLink(_ context.Context, id int64) (links.Link, []links.File, error) {
	l, ok := r.byID(id)
	if !ok {
		return links.Link{}, nil, links.ErrNotFound
	}
	delete(r.byCode, l.Code)
	return l, r.files[id], nil
}

func manageFixture() *fixture {
	f := newFixture()
	f.repo.byCode["blog"] = links.Link{ID: 1, Code: "blog", Kind: links.KindURL, TargetURL: "https://example.com"}
	f.repo.byCode["trip"] = links.Link{ID: 2, Code: "trip", Kind: links.KindBundle, Title: "Trip"}
	f.repo.files = map[int64][]links.File{2: {{Name: "a.jpg", ObjectKey: "k"}}}
	return f
}

func TestListPageSize(t *testing.T) {
	cases := []struct{ asked, want int }{{0, 50}, {-3, 50}, {10, 10}, {100, 100}, {1000, 100}}
	for _, tc := range cases {
		f := manageFixture()
		f.repo.listed = 0
		_, _ = f.svc.ListLinks(t.Context(), links.ListFilter{Limit: tc.asked})
		if f.repo.lastFilter.Limit != tc.want+1 {
			t.Errorf("asked %d: repo limit %d, want %d (one extra to see the next page)", tc.asked, f.repo.lastFilter.Limit, tc.want+1)
		}
	}
}

func TestListReportsTheNextCursor(t *testing.T) {
	f := manageFixture()
	f.repo.listed = 5

	page, _ := f.svc.ListLinks(t.Context(), links.ListFilter{Limit: 2})
	if len(page.Links) != 2 || page.Next != 4 {
		t.Fatalf("page %+v", page)
	}
	last, _ := f.svc.ListLinks(t.Context(), links.ListFilter{Limit: 2, Before: 2})
	if len(last.Links) != 1 || last.Next != 0 {
		t.Errorf("last page %+v, want no next cursor", last)
	}
}

func TestListRejectsUnknownKind(t *testing.T) {
	f := manageFixture()
	if _, err := f.svc.ListLinks(t.Context(), links.ListFilter{Kind: "folder"}); !errors.Is(err, links.ErrInvalidInput) {
		t.Errorf("err = %v", err)
	}
}

func TestLinkDetail(t *testing.T) {
	f := manageFixture()

	l, files, err := f.svc.LinkDetail(t.Context(), 2)

	if err != nil || l.Code != "trip" || len(files) != 1 {
		t.Errorf("link %+v files %v err %v", l, files, err)
	}
	if _, _, err := f.svc.LinkDetail(t.Context(), 9); !errors.Is(err, links.ErrNotFound) {
		t.Errorf("unknown: %v", err)
	}
}

func TestUpdateDropsTheCacheEntry(t *testing.T) {
	f := manageFixture()
	f.cache.entries["blog"] = f.repo.byCode["blog"]

	got, err := f.svc.UpdateLink(t.Context(), 1, links.Patch{Disabled: links.Set(true)})

	if err != nil || !got.Disabled {
		t.Fatalf("got %+v err %v", got, err)
	}
	if _, cached := f.cache.entries["blog"]; cached {
		t.Error("stale cache entry kept")
	}
}

func TestUpdateHashesPasswords(t *testing.T) {
	f := manageFixture()

	_, _ = f.svc.UpdateLink(t.Context(), 2, links.Patch{Password: links.Set("open sesame")})
	_, _ = f.svc.UpdateLink(t.Context(), 2, links.Patch{Password: links.Set("")})

	if c := f.repo.changes; len(c) != 2 || c[0].PasswordHash != links.Set("hashed:open sesame") || c[1].PasswordHash != links.Set("") {
		t.Errorf("changes %+v", c)
	}
}

func TestUpdatePassesFieldsThrough(t *testing.T) {
	f := manageFixture()
	later := now.Add(time.Hour)
	three := 3

	_, err := f.svc.UpdateLink(t.Context(), 2, links.Patch{
		Title: links.Set("New"), ExpiresAt: links.Set(&later), MaxDownloads: links.Set(&three),
	})

	c := f.repo.changes[0]
	if err != nil || c.Title != links.Set("New") || *c.ExpiresAt.Value != later || *c.MaxDownloads.Value != 3 ||
		c.PasswordHash.Present || c.Disabled.Present || c.TargetURL.Present {
		t.Errorf("change %+v err %v", c, err)
	}
}

func TestUpdateValidation(t *testing.T) {
	past, zero, long := now.Add(-time.Minute), 0, string(make([]byte, 300))
	cases := map[string]struct {
		id    int64
		patch links.Patch
	}{
		"password on a url link":      {1, links.Patch{Password: links.Set("x")}},
		"max downloads on a url link": {1, links.Patch{MaxDownloads: links.Set[*int](nil)}},
		"target on a bundle":          {2, links.Patch{TargetURL: links.Set("https://example.com")}},
		"target not http":             {1, links.Patch{TargetURL: links.Set("javascript:alert(1)")}},
		"empty bundle title":          {2, links.Patch{Title: links.Set("")}},
		"title too long":              {2, links.Patch{Title: links.Set(long)}},
		"expiry in the past":          {2, links.Patch{ExpiresAt: links.Set(&past)}},
		"zero max downloads":          {2, links.Patch{MaxDownloads: links.Set(&zero)}},
		"password too long":           {2, links.Patch{Password: links.Set(string(make([]byte, 1025)))}},
		"nothing to change":           {2, links.Patch{}},
	}
	for name, tc := range cases {
		f := manageFixture()
		if _, err := f.svc.UpdateLink(t.Context(), tc.id, tc.patch); !errors.Is(err, links.ErrInvalidInput) {
			t.Errorf("%s: err = %v", name, err)
		}
		if len(f.repo.changes) != 0 {
			t.Errorf("%s: written anyway", name)
		}
	}
}

func TestUpdateClearsExpiry(t *testing.T) {
	f := manageFixture()
	if _, err := f.svc.UpdateLink(t.Context(), 2, links.Patch{ExpiresAt: links.Set[*time.Time](nil)}); err != nil {
		t.Errorf("clearing expiry: %v", err)
	}
}

func TestUpdateUnknownLink(t *testing.T) {
	f := manageFixture()
	if _, err := f.svc.UpdateLink(t.Context(), 9, links.Patch{Disabled: links.Set(true)}); !errors.Is(err, links.ErrNotFound) {
		t.Errorf("err = %v", err)
	}
}

func TestDeleteDropsCacheAndReturnsFiles(t *testing.T) {
	f := manageFixture()
	f.cache.entries["trip"] = f.repo.byCode["trip"]

	files, err := f.svc.DeleteLink(t.Context(), 2)

	if err != nil || len(files) != 1 {
		t.Fatalf("files %v err %v", files, err)
	}
	if _, cached := f.cache.entries["trip"]; cached {
		t.Error("deleted link still cached")
	}
}

func TestCacheFailureOnChangeIsReported(t *testing.T) {
	f := manageFixture()
	f.cache.fail = errors.New("redis down")

	if _, err := f.svc.UpdateLink(t.Context(), 1, links.Patch{Disabled: links.Set(true)}); err != nil {
		t.Fatal(err)
	}
	if len(f.cacheErrors) != 1 {
		t.Errorf("cache errors %v", f.cacheErrors)
	}
}

func TestExactlyFullPageHasNoNext(t *testing.T) {
	f := manageFixture()
	f.repo.listed = 2

	page, _ := f.svc.ListLinks(t.Context(), links.ListFilter{Limit: 2})

	if len(page.Links) != 2 || page.Next != 0 {
		t.Errorf("page %+v, want two links and no next cursor", page)
	}
}
