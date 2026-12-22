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

func TestFilesByLinkInPositionOrder(t *testing.T) {
	s := migrated(t)
	a, b := bundle(t, s, "a"), bundle(t, s, "b")
	second := addFile(t, s, a.ID, 1)
	first := addFile(t, s, a.ID, 0)
	addFile(t, s, b.ID, 0)

	files, err := s.FilesByLink(t.Context(), a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 2 || files[0].ID != first.ID || files[1].ID != second.ID {
		t.Errorf("got %+v", files)
	}
}

func TestCountDownloadStopsAtTheLimit(t *testing.T) {
	s := migrated(t)
	limit := 2
	l, err := s.CreateLink(t.Context(), links.Link{Code: "lim", Kind: links.KindBundle, Title: "x", MaxDownloads: &limit})
	if err != nil {
		t.Fatal(err)
	}

	for want := 1; want <= 2; want++ {
		got, err := s.CountDownload(t.Context(), l.ID)
		if err != nil || got.DownloadCount != want {
			t.Fatalf("download %d: count %d, %v", want, got.DownloadCount, err)
		}
	}
	if _, err := s.CountDownload(t.Context(), l.ID); !errors.Is(err, links.ErrDownloadLimit) {
		t.Errorf("third download: err = %v, want ErrDownloadLimit", err)
	}
}

func TestCountDownloadIsAtomicUnderConcurrency(t *testing.T) {
	s := migrated(t)
	limit := 5
	l, err := s.CreateLink(t.Context(), links.Link{Code: "race", Kind: links.KindBundle, Title: "x", MaxDownloads: &limit})
	if err != nil {
		t.Fatal(err)
	}

	results := make(chan error, 20)
	for range 20 {
		go func() {
			_, err := s.CountDownload(t.Context(), l.ID)
			results <- err
		}()
	}
	allowed := 0
	for range 20 {
		if err := <-results; err == nil {
			allowed++
		} else if !errors.Is(err, links.ErrDownloadLimit) {
			t.Fatal(err)
		}
	}
	if allowed != 5 {
		t.Errorf("%d downloads allowed, want exactly 5", allowed)
	}
}

func TestCountDownloadWithoutLimitAndUnknownLink(t *testing.T) {
	s := migrated(t)
	b := bundle(t, s, "free")
	for range 3 {
		if _, err := s.CountDownload(t.Context(), b.ID); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.CountDownload(t.Context(), b.ID+1000); !errors.Is(err, links.ErrNotFound) {
		t.Errorf("unknown link: err = %v", err)
	}
}

func TestFileKeepsThumbnailAndSize(t *testing.T) {
	s := migrated(t)
	b := bundle(t, s, "pics")
	created, err := s.CreateFile(t.Context(), links.File{
		ID: uuid.New(), LinkID: b.ID, ObjectKey: "bundles/k", ThumbKey: "bundles/k.thumb.jpg",
		Width: 4032, Height: 3024, Name: "a.jpg", Size: 1, ContentType: "image/jpeg",
	})
	if err != nil {
		t.Fatal(err)
	}

	got, _ := s.FileByID(t.Context(), b.ID, created.ID)
	listed, _ := s.FilesByLink(t.Context(), b.ID)

	for _, f := range []links.File{created, got, listed[0]} {
		if f.ThumbKey != "bundles/k.thumb.jpg" || f.Width != 4032 || f.Height != 3024 {
			t.Errorf("got %+v", f)
		}
	}
	plain := addFile(t, s, b.ID, 1)
	if plain.ThumbKey != "" || plain.Width != 0 {
		t.Errorf("file without thumbnail: %+v", plain)
	}
}
