package store_test

import (
	"errors"
	"testing"
	"time"

	"github.com/kgh852/link/internal/links"
	"github.com/kgh852/link/internal/store"
)

func migrated(t *testing.T) *store.Store {
	t.Helper()
	s := open(t, testDatabaseURL(t))
	if err := s.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestCreateAndFetchURLLink(t *testing.T) {
	s := migrated(t)
	expires := time.Now().Add(time.Hour).UTC().Truncate(time.Microsecond)

	created, err := s.CreateLink(t.Context(), links.Link{
		Code: "blog", Kind: links.KindURL, TargetURL: "https://example.com", ExpiresAt: &expires,
	})
	if err != nil {
		t.Fatal(err)
	}
	if created.ID == 0 || created.CreatedAt.IsZero() {
		t.Errorf("generated fields not returned: %+v", created)
	}

	got, err := s.LinkByCode(t.Context(), "blog")
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != created.ID || got.TargetURL != "https://example.com" || got.Kind != links.KindURL {
		t.Errorf("got %+v", got)
	}
	if got.ExpiresAt == nil || !got.ExpiresAt.Equal(expires) {
		t.Errorf("ExpiresAt = %v, want %v", got.ExpiresAt, expires)
	}
	if got.MaxDownloads != nil || got.PasswordHash != "" {
		t.Errorf("nullable fields not empty: %+v", got)
	}
}

func TestCreateLinkWithTakenCode(t *testing.T) {
	s := migrated(t)
	l := links.Link{Code: "dup", Kind: links.KindURL, TargetURL: "https://example.com"}
	if _, err := s.CreateLink(t.Context(), l); err != nil {
		t.Fatal(err)
	}

	_, err := s.CreateLink(t.Context(), l)

	if !errors.Is(err, links.ErrCodeTaken) {
		t.Errorf("got %v, want ErrCodeTaken", err)
	}
}

func TestLinkByCodeIsCaseSensitive(t *testing.T) {
	s := migrated(t)
	if _, err := s.CreateLink(t.Context(), links.Link{Code: "AbC", Kind: links.KindURL, TargetURL: "https://example.com"}); err != nil {
		t.Fatal(err)
	}

	if _, err := s.LinkByCode(t.Context(), "abc"); !errors.Is(err, links.ErrNotFound) {
		t.Errorf("got %v, want ErrNotFound", err)
	}
}

func TestLinkByUnknownCode(t *testing.T) {
	if _, err := migrated(t).LinkByCode(t.Context(), "missing"); !errors.Is(err, links.ErrNotFound) {
		t.Errorf("got %v, want ErrNotFound", err)
	}
}
