package store_test

import (
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/kgh852/link/internal/links"
	"github.com/kgh852/link/internal/store"
)

func bundle(t *testing.T, s *store.Store, code string) links.Link {
	t.Helper()
	l, err := s.CreateLink(t.Context(), links.Link{Code: code, Kind: links.KindBundle, Title: "Photos", PasswordHash: "h"})
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func addFile(t *testing.T, s *store.Store, linkID int64, position int) links.File {
	t.Helper()
	f, err := s.CreateFile(t.Context(), links.File{
		ID: uuid.New(), LinkID: linkID, ObjectKey: "bundles/k", Name: "a.png",
		Size: 42, ContentType: "image/png", Position: position,
	})
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func TestLinkByID(t *testing.T) {
	s := migrated(t)
	b := bundle(t, s, "trip")

	got, err := s.LinkByID(t.Context(), b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Code != "trip" || got.Kind != links.KindBundle || got.Title != "Photos" || got.PasswordHash != "h" {
		t.Errorf("got %+v", got)
	}
	if _, err := s.LinkByID(t.Context(), b.ID+1000); !errors.Is(err, links.ErrNotFound) {
		t.Errorf("unknown id: err = %v", err)
	}
}

func TestCreateAndFetchFile(t *testing.T) {
	s := migrated(t)
	b := bundle(t, s, "trip")

	created := addFile(t, s, b.ID, 3)

	if created.CreatedAt.IsZero() {
		t.Error("created_at not returned")
	}
	got, err := s.FileByID(t.Context(), b.ID, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != created.ID || got.LinkID != b.ID || got.ObjectKey != "bundles/k" || got.Name != "a.png" ||
		got.Size != 42 || got.ContentType != "image/png" || got.Position != 3 {
		t.Errorf("got %+v", got)
	}
}

func TestFileByIDIsScopedToItsBundle(t *testing.T) {
	s := migrated(t)
	a, b := bundle(t, s, "a"), bundle(t, s, "b")
	f := addFile(t, s, a.ID, 0)

	if _, err := s.FileByID(t.Context(), b.ID, f.ID); !errors.Is(err, links.ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
	if err := s.DeleteFile(t.Context(), b.ID, f.ID); !errors.Is(err, links.ErrNotFound) {
		t.Errorf("delete through other bundle: err = %v", err)
	}
	if _, err := s.FileByID(t.Context(), a.ID, f.ID); err != nil {
		t.Errorf("file gone after a refused delete: %v", err)
	}
}

func TestCountAndDeleteFiles(t *testing.T) {
	s := migrated(t)
	a, b := bundle(t, s, "a"), bundle(t, s, "b")
	f := addFile(t, s, a.ID, 0)
	addFile(t, s, a.ID, 1)
	addFile(t, s, b.ID, 0)

	if n, err := s.CountFiles(t.Context(), a.ID); err != nil || n != 2 {
		t.Fatalf("count = %d, %v", n, err)
	}
	if err := s.DeleteFile(t.Context(), a.ID, f.ID); err != nil {
		t.Fatal(err)
	}
	if n, _ := s.CountFiles(t.Context(), a.ID); n != 1 {
		t.Errorf("count after delete = %d", n)
	}
}

func TestCreateFileForMissingLink(t *testing.T) {
	s := migrated(t)
	_, err := s.CreateFile(t.Context(), links.File{ID: uuid.New(), LinkID: 999, ObjectKey: "k", Name: "a", ContentType: "x"})
	if !errors.Is(err, links.ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
}
