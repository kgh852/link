package links_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/kgh852/link/internal/links"
)

func TestCreateBundleDefaults(t *testing.T) {
	f := newFixture("bUnd1e")

	l, err := f.svc.CreateBundle(t.Context(), links.NewBundle{Title: "  Trip photos "})
	if err != nil {
		t.Fatal(err)
	}
	if l.Kind != links.KindBundle || l.Code != "bUnd1e" || l.Title != "Trip photos" {
		t.Errorf("got %+v", l)
	}
	if l.ExpiresAt == nil || !l.ExpiresAt.Equal(now.Add(7*24*time.Hour)) {
		t.Errorf("ExpiresAt = %v, want now + default expiry", l.ExpiresAt)
	}
	if l.PasswordHash != "" || l.MaxDownloads != nil {
		t.Errorf("unexpected lock or limit: %+v", l)
	}
}

func TestCreateBundleWithOptions(t *testing.T) {
	f := newFixture()
	expires := now.Add(time.Hour)
	limit := 3

	l, err := f.svc.CreateBundle(t.Context(), links.NewBundle{
		Title: "Contract", Code: "contract", Password: "s3cret", ExpiresAt: &expires, MaxDownloads: &limit,
	})
	if err != nil {
		t.Fatal(err)
	}
	if l.Code != "contract" || l.PasswordHash != "hashed:s3cret" || !l.ExpiresAt.Equal(expires) || *l.MaxDownloads != 3 {
		t.Errorf("got %+v", l)
	}
	if len(f.cache.deleted) != 1 || f.cache.deleted[0] != "contract" {
		t.Errorf("cache deletes = %v", f.cache.deleted)
	}
}

func TestCreateBundleWithoutDefaultExpiry(t *testing.T) {
	f := newFixture("abc123")
	f.svc = links.NewService(links.Deps{
		Repo: f.repo, Cache: f.cache, Now: func() time.Time { return now },
		NewCode: func() (string, error) { return "abc123", nil }, OnCacheError: func(error) {},
		HashPassword: links.HashPassword,
	})

	l, err := f.svc.CreateBundle(t.Context(), links.NewBundle{Title: "Forever"})
	if err != nil {
		t.Fatal(err)
	}
	if l.ExpiresAt != nil {
		t.Errorf("ExpiresAt = %v, want none when the default is 0", l.ExpiresAt)
	}
}

func TestCreateBundleRejectsInvalidInput(t *testing.T) {
	past := now.Add(-time.Second)
	zero, negative := 0, -1
	cases := map[string]links.NewBundle{
		"no title":          {Title: "   "},
		"long title":        {Title: strings.Repeat("가", 201)},
		"past expiry":       {Title: "x", ExpiresAt: &past},
		"zero downloads":    {Title: "x", MaxDownloads: &zero},
		"negative download": {Title: "x", MaxDownloads: &negative},
		"reserved code":     {Title: "x", Code: "admin"},
		"long password":     {Title: "x", Password: strings.Repeat("p", 1025)},
	}
	for name, in := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFixture("abc123")
			_, err := f.svc.CreateBundle(t.Context(), in)
			if !errors.Is(err, links.ErrInvalidInput) {
				t.Errorf("err = %v, want ErrInvalidInput", err)
			}
			if len(f.repo.byCode) != 0 {
				t.Error("invalid bundle was stored")
			}
		})
	}
}

func TestCreateBundleAcceptsLongestTitle(t *testing.T) {
	f := newFixture("abc123")
	if _, err := f.svc.CreateBundle(t.Context(), links.NewBundle{Title: strings.Repeat("가", 200)}); err != nil {
		t.Error(err)
	}
}
