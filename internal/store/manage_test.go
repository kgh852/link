package store_test

import (
	"errors"
	"testing"
	"time"

	"github.com/kgh852/link/internal/links"
	"github.com/kgh852/link/internal/store"
)

func urlLink(t *testing.T, s *store.Store, code, target string) links.Link {
	t.Helper()
	l, err := s.CreateLink(t.Context(), links.Link{Code: code, Kind: links.KindURL, TargetURL: target})
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func codes(items []links.Summary) []string {
	out := make([]string, len(items))
	for i, it := range items {
		out[i] = it.Code
	}
	return out
}

func list(t *testing.T, s *store.Store, f links.ListFilter) []links.Summary {
	t.Helper()
	got, err := s.ListLinks(t.Context(), f)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestListNewestFirstWithFileTotals(t *testing.T) {
	s := migrated(t)
	urlLink(t, s, "blog", "https://example.com/a")
	b := bundle(t, s, "trip")
	addFile(t, s, b.ID, 0)
	addFile(t, s, b.ID, 1)

	got := list(t, s, links.ListFilter{Limit: 10})

	if len(got) != 2 || got[0].Code != "trip" || got[1].Code != "blog" {
		t.Fatalf("order %v", codes(got))
	}
	if got[0].FileCount != 2 || got[0].TotalSize != 84 || got[1].FileCount != 0 || got[1].TotalSize != 0 {
		t.Errorf("totals %+v / %+v", got[0], got[1])
	}
}

func TestListPagesByCursor(t *testing.T) {
	s := migrated(t)
	for _, c := range []string{"a1", "a2", "a3", "a4", "a5"} {
		urlLink(t, s, c, "https://example.com")
	}

	first := list(t, s, links.ListFilter{Limit: 2})
	second := list(t, s, links.ListFilter{Limit: 2, Before: first[1].ID})
	last := list(t, s, links.ListFilter{Limit: 2, Before: second[1].ID})

	if got := append(append(codes(first), codes(second)...), codes(last)...); len(got) != 5 ||
		got[0] != "a5" || got[2] != "a3" || got[4] != "a1" {
		t.Errorf("pages %v", got)
	}
}

func TestListSearchAndKind(t *testing.T) {
	s := migrated(t)
	urlLink(t, s, "blog", "https://example.com/post")
	urlLink(t, s, "docs", "https://docs.example.org/100%_done")
	b := bundle(t, s, "trip")
	_ = b

	cases := []struct {
		filter links.ListFilter
		want   []string
	}{
		{links.ListFilter{Query: "BLO"}, []string{"blog"}},
		{links.ListFilter{Query: "example"}, []string{"docs", "blog"}},
		{links.ListFilter{Query: "photo"}, []string{"trip"}},
		{links.ListFilter{Query: "%"}, []string{"docs"}},
		{links.ListFilter{Query: "_"}, []string{"docs"}},
		{links.ListFilter{Kind: links.KindBundle}, []string{"trip"}},
		{links.ListFilter{Kind: links.KindURL, Query: "post"}, []string{"blog"}},
	}
	for _, tc := range cases {
		tc.filter.Limit = 10
		got := codes(list(t, s, tc.filter))
		if len(got) != len(tc.want) || (len(got) > 0 && got[0] != tc.want[0]) {
			t.Errorf("%+v: %v, want %v", tc.filter, got, tc.want)
		}
	}
}

func TestUpdateOnlyTheGivenFields(t *testing.T) {
	s := migrated(t)
	b := bundle(t, s, "trip")
	expires := time.Now().Add(time.Hour).UTC().Truncate(time.Microsecond)
	limit := 3

	got, err := s.UpdateLink(t.Context(), b.ID, links.Change{
		ExpiresAt:    links.Set(&expires),
		MaxDownloads: links.Set(&limit),
		Disabled:     links.Set(true),
	})

	if err != nil {
		t.Fatal(err)
	}
	if got.ExpiresAt == nil || !got.ExpiresAt.Equal(expires) || *got.MaxDownloads != 3 || !got.Disabled {
		t.Errorf("changed fields: %+v", got)
	}
	if got.Title != "Photos" || got.PasswordHash != "h" || !got.UpdatedAt.After(b.UpdatedAt) {
		t.Errorf("untouched fields changed or updated_at kept: %+v", got)
	}
}

func TestUpdateClearsNullableFields(t *testing.T) {
	s := migrated(t)
	b := bundle(t, s, "trip")
	limit := 3
	_, _ = s.UpdateLink(t.Context(), b.ID, links.Change{MaxDownloads: links.Set(&limit)})

	got, err := s.UpdateLink(t.Context(), b.ID, links.Change{
		ExpiresAt: links.Set[*time.Time](nil), MaxDownloads: links.Set[*int](nil), PasswordHash: links.Set(""),
		Title: links.Set("New"),
	})

	if err != nil || got.ExpiresAt != nil || got.MaxDownloads != nil || got.PasswordHash != "" || got.Title != "New" {
		t.Errorf("got %+v err %v", got, err)
	}
}

func TestUpdateTargetURL(t *testing.T) {
	s := migrated(t)
	l := urlLink(t, s, "blog", "https://example.com/a")

	got, err := s.UpdateLink(t.Context(), l.ID, links.Change{TargetURL: links.Set("https://example.com/b")})

	if err != nil || got.TargetURL != "https://example.com/b" {
		t.Errorf("got %+v err %v", got, err)
	}
}

func TestUpdateUnknownLink(t *testing.T) {
	s := migrated(t)
	if _, err := s.UpdateLink(t.Context(), 999, links.Change{Disabled: links.Set(true)}); !errors.Is(err, links.ErrNotFound) {
		t.Errorf("err = %v", err)
	}
}

func TestDeleteReturnsTheLinkAndItsFiles(t *testing.T) {
	s := migrated(t)
	b := bundle(t, s, "trip")
	f1, f2 := addFile(t, s, b.ID, 0), addFile(t, s, b.ID, 1)

	gone, files, err := s.DeleteLink(t.Context(), b.ID)

	if err != nil || gone.Code != "trip" || len(files) != 2 || files[0].ID != f1.ID || files[1].ID != f2.ID {
		t.Fatalf("gone %+v files %v err %v", gone, files, err)
	}
	if _, err := s.LinkByID(t.Context(), b.ID); !errors.Is(err, links.ErrNotFound) {
		t.Error("link still there")
	}
	if left, _ := s.FilesByLink(t.Context(), b.ID); len(left) != 0 {
		t.Errorf("file rows left: %d", len(left))
	}
	if _, _, err := s.DeleteLink(t.Context(), b.ID); !errors.Is(err, links.ErrNotFound) {
		t.Errorf("second delete: %v", err)
	}
}

func TestClearedPasswordIsNull(t *testing.T) {
	s := migrated(t)
	b := bundle(t, s, "trip")

	if _, err := s.UpdateLink(t.Context(), b.ID, links.Change{PasswordHash: links.Set("")}); err != nil {
		t.Fatal(err)
	}

	var isNull bool
	if err := s.Pool().QueryRow(t.Context(), `SELECT password_hash IS NULL FROM links WHERE id = $1`, b.ID).Scan(&isNull); err != nil || !isNull {
		t.Errorf("password_hash null=%v err %v, want NULL", isNull, err)
	}
}
