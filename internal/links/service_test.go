package links_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/kgh852/link/internal/links"
)

type fakeRepo struct {
	byCode     map[string]links.Link
	taken      map[string]bool
	lookups    int
	files      map[int64][]links.File
	listed     int
	lastFilter links.ListFilter
	changes    []links.Change
}

func newFakeRepo() *fakeRepo {
	return &fakeRepo{byCode: map[string]links.Link{}, taken: map[string]bool{}}
}

func (r *fakeRepo) CreateLink(_ context.Context, l links.Link) (links.Link, error) {
	if r.taken[l.Code] {
		return links.Link{}, links.ErrCodeTaken
	}
	l.ID = int64(len(r.byCode) + 1)
	r.taken[l.Code] = true
	r.byCode[l.Code] = l
	return l, nil
}

func (r *fakeRepo) LinkByCode(_ context.Context, code string) (links.Link, error) {
	r.lookups++
	l, ok := r.byCode[code]
	if !ok {
		return links.Link{}, links.ErrNotFound
	}
	return l, nil
}

type fakeCache struct {
	entries map[string]links.Link
	deleted []string
	fail    error
}

func newFakeCache() *fakeCache { return &fakeCache{entries: map[string]links.Link{}} }

func (c *fakeCache) Get(_ context.Context, code string) (links.Link, bool, error) {
	if c.fail != nil {
		return links.Link{}, false, c.fail
	}
	l, ok := c.entries[code]
	return l, ok, nil
}

func (c *fakeCache) Set(_ context.Context, l links.Link) error {
	if c.fail != nil {
		return c.fail
	}
	c.entries[l.Code] = l
	return nil
}

func (c *fakeCache) Delete(_ context.Context, code string) error {
	c.deleted = append(c.deleted, code)
	delete(c.entries, code)
	return c.fail
}

type fixture struct {
	repo        *fakeRepo
	cache       *fakeCache
	svc         *links.Service
	cacheErrors []error
	codes       []string
}

func newFixture(codes ...string) *fixture {
	f := &fixture{repo: newFakeRepo(), cache: newFakeCache(), codes: codes}
	f.svc = links.NewService(links.Deps{
		Repo:  f.repo,
		Cache: f.cache,
		Now:   func() time.Time { return now },
		NewCode: func() (string, error) {
			if len(f.codes) == 0 {
				return "", errors.New("out of codes")
			}
			code := f.codes[0]
			f.codes = f.codes[1:]
			return code, nil
		},
		OnCacheError:        func(err error) { f.cacheErrors = append(f.cacheErrors, err) },
		DefaultBundleExpiry: 7 * 24 * time.Hour,
		HashPassword:        func(p string) (string, error) { return "hashed:" + p, nil },
	})
	return f
}

func TestCreateURLLinkWithGeneratedCode(t *testing.T) {
	f := newFixture("abc123")

	l, err := f.svc.CreateURLLink(t.Context(), links.NewURLLink{TargetURL: "https://example.com/long/path"})

	if err != nil {
		t.Fatal(err)
	}
	if l.Code != "abc123" || l.Kind != links.KindURL || l.TargetURL != "https://example.com/long/path" {
		t.Errorf("link = %+v", l)
	}
}

func TestCreateURLLinkRetriesGeneratedCodeCollisions(t *testing.T) {
	f := newFixture("taken1", "taken2", "fresh3")
	f.repo.taken["taken1"], f.repo.taken["taken2"] = true, true

	l, err := f.svc.CreateURLLink(t.Context(), links.NewURLLink{TargetURL: "https://example.com"})

	if err != nil || l.Code != "fresh3" {
		t.Fatalf("got %q, %v; want fresh3", l.Code, err)
	}
}

func TestCreateURLLinkGivesUpAfterRepeatedCollisions(t *testing.T) {
	codes := []string{"c1", "c2", "c3", "c4", "c5", "c6"}
	f := newFixture(codes...)
	for _, c := range codes {
		f.repo.taken[c] = true
	}

	_, err := f.svc.CreateURLLink(t.Context(), links.NewURLLink{TargetURL: "https://example.com"})

	if !errors.Is(err, links.ErrCodeTaken) {
		t.Fatalf("got %v, want ErrCodeTaken", err)
	}
	if len(f.codes) != 1 {
		t.Errorf("used %d codes, want 5 attempts", len(codes)-len(f.codes))
	}
}

func TestCreateURLLinkWithCustomCode(t *testing.T) {
	f := newFixture()

	l, err := f.svc.CreateURLLink(t.Context(), links.NewURLLink{TargetURL: "https://example.com", Code: "blog"})

	if err != nil || l.Code != "blog" {
		t.Fatalf("got %q, %v", l.Code, err)
	}
	if len(f.cache.deleted) != 1 || f.cache.deleted[0] != "blog" {
		t.Errorf("cache entries deleted: %v, want [blog]", f.cache.deleted)
	}
}

func TestCreateURLLinkDoesNotRetryTakenCustomCode(t *testing.T) {
	f := newFixture("unused")
	f.repo.taken["blog"] = true

	_, err := f.svc.CreateURLLink(t.Context(), links.NewURLLink{TargetURL: "https://example.com", Code: "blog"})

	if !errors.Is(err, links.ErrCodeTaken) {
		t.Fatalf("got %v, want ErrCodeTaken", err)
	}
}

func TestCreateURLLinkRejectsInvalidInput(t *testing.T) {
	cases := map[string]links.NewURLLink{
		"javascript scheme":    {TargetURL: "javascript:alert(1)"},
		"data scheme":          {TargetURL: "data:text/html,hi"},
		"javascript with host": {TargetURL: "javascript://example.com/%0Aalert(1)"},
		"ftp":                  {TargetURL: "ftp://example.com/file"},
		"relative":             {TargetURL: "/somewhere"},
		"no host":              {TargetURL: "https://"},
		"reserved code":        {TargetURL: "https://example.com", Code: "admin"},
		"bad code":             {TargetURL: "https://example.com", Code: "a b"},
		"past expiry":          {TargetURL: "https://example.com", ExpiresAt: ptr(now.Add(-time.Hour))},
	}
	for name, in := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := newFixture("abc123").svc.CreateURLLink(t.Context(), in); !errors.Is(err, links.ErrInvalidInput) {
				t.Errorf("got %v, want ErrInvalidInput", err)
			}
		})
	}
}

func TestResolveLoadsThenServesFromCache(t *testing.T) {
	f := newFixture("abc123")
	created, _ := f.svc.CreateURLLink(t.Context(), links.NewURLLink{TargetURL: "https://example.com"})

	for range 3 {
		l, err := f.svc.Resolve(t.Context(), created.Code)
		if err != nil || l.TargetURL != "https://example.com" {
			t.Fatalf("got %+v, %v", l, err)
		}
	}

	if f.repo.lookups != 1 {
		t.Errorf("repository hit %d times, want 1", f.repo.lookups)
	}
}

func TestResolveUnknownCode(t *testing.T) {
	_, err := newFixture().svc.Resolve(t.Context(), "nope")

	if !errors.Is(err, links.ErrNotFound) {
		t.Errorf("got %v, want ErrNotFound", err)
	}
}

func TestResolveFallsBackToRepositoryWhenCacheFails(t *testing.T) {
	f := newFixture("abc123")
	created, _ := f.svc.CreateURLLink(t.Context(), links.NewURLLink{TargetURL: "https://example.com"})
	f.cache.fail = errors.New("redis down")
	f.cacheErrors = nil

	l, err := f.svc.Resolve(t.Context(), created.Code)

	if err != nil || l.Code != created.Code {
		t.Fatalf("got %+v, %v", l, err)
	}
	if len(f.cacheErrors) == 0 {
		t.Error("cache failure not reported")
	}
}
