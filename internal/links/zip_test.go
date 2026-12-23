package links_test

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io"
	"testing"

	"github.com/google/uuid"

	"github.com/kgh852/link/internal/links"
)

func readZip(t *testing.T, data []byte) map[string]string {
	t.Helper()
	r, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("not a zip: %v", err)
	}
	out := map[string]string{}
	for _, f := range r.File {
		if f.Method != zip.Store {
			t.Errorf("%s compressed with method %d, want store", f.Name, f.Method)
		}
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			t.Fatalf("%s: %v", f.Name, err)
		}
		out[f.Name] = string(body)
	}
	return out
}

func TestZipCountsOnceAndStreamsEveryFile(t *testing.T) {
	f := newSharingFixture()
	f.repo.files[1] = append(f.repo.files[1], links.File{ID: uuid.New(), LinkID: 1, ObjectKey: "bundles/1/doc", Name: "계약서.pdf"})
	f.objects["bundles/1/doc"] = "pdf bytes"

	archive, err := f.sharing.Zip(t.Context(), f.link("trip"), false)
	if err != nil {
		t.Fatal(err)
	}
	if f.repo.counted[1] != 1 {
		t.Errorf("counted %d, want 1 before streaming", f.repo.counted[1])
	}
	var out bytes.Buffer
	if err := archive.Write(t.Context(), &out); err != nil {
		t.Fatal(err)
	}

	got := readZip(t, out.Bytes())
	if archive.Name != "Trip.zip" || len(got) != 2 || got["바다.jpg"] != "jpeg bytes" || got["계약서.pdf"] != "pdf bytes" {
		t.Errorf("name %q entries %v", archive.Name, got)
	}
}

func TestZipEntryNamesAreUniqueAndSafe(t *testing.T) {
	f := newSharingFixture()
	names := []string{"a.jpg", "A.JPG", "a.jpg", "..", ".", "", "noext", "noext"}
	f.repo.files[1] = nil
	for i, n := range names {
		key := "k" + string(rune('0'+i))
		f.objects[key] = n
		f.repo.files[1] = append(f.repo.files[1], links.File{ID: uuid.New(), LinkID: 1, ObjectKey: key, Name: n})
	}

	archive, _ := f.sharing.Zip(t.Context(), f.link("trip"), false)
	var out bytes.Buffer
	if err := archive.Write(t.Context(), &out); err != nil {
		t.Fatal(err)
	}

	got := readZip(t, out.Bytes())
	want := map[string]string{
		"a.jpg": "a.jpg", "A (2).JPG": "A.JPG", "a (3).jpg": "a.jpg",
		"file": "..", "file (2)": ".", "file (3)": "", "noext": "noext", "noext (2)": "noext",
	}
	if len(got) != len(want) {
		t.Fatalf("entries %v, want %v", got, want)
	}
	for name, body := range want {
		if got[name] != body {
			t.Errorf("entry %q = %q, want %q (all: %v)", name, got[name], body, got)
		}
	}
}

func TestZipNameFallsBackToCode(t *testing.T) {
	f := newSharingFixture()
	f.repo.files[4] = []links.File{{ID: photoID, LinkID: 4, ObjectKey: "bundles/1/photo", Name: "x"}}

	archive, err := f.sharing.Zip(t.Context(), f.link("secret"), true)
	if err != nil || archive.Name != "secret.zip" {
		t.Errorf("name %q err %v", archive.Name, err)
	}
}

func TestZipRejectionsDoNotCount(t *testing.T) {
	cases := []struct {
		code     string
		unlocked bool
		want     error
	}{
		{"secret", false, links.ErrLocked},
		{"old", false, links.ErrExpired},
		{"used", false, links.ErrDownloadLimit},
		{"off", false, links.ErrDisabled},
		{"blog", false, links.ErrNotFound},
		{"empty", false, links.ErrNotFound},
	}
	for _, tc := range cases {
		f := newSharingFixture()
		_, err := f.sharing.Zip(t.Context(), f.link(tc.code), tc.unlocked)
		if !errors.Is(err, tc.want) {
			t.Errorf("%s: err = %v, want %v", tc.code, err, tc.want)
		}
		if len(f.repo.counted) != 0 {
			t.Errorf("%s: counted %v", tc.code, f.repo.counted)
		}
	}
}

func TestZipStopsAtTheDownloadLimit(t *testing.T) {
	f := newSharingFixture()
	f.repo.limit[1] = 1

	if _, err := f.sharing.Zip(t.Context(), f.link("trip"), false); err != nil {
		t.Fatal(err)
	}
	if _, err := f.sharing.Zip(t.Context(), f.link("trip"), false); !errors.Is(err, links.ErrDownloadLimit) {
		t.Errorf("second zip: %v", err)
	}
}

func TestZipWriteFailsWhenAnObjectIsMissing(t *testing.T) {
	f := newSharingFixture()
	delete(f.objects, "bundles/1/photo")

	archive, _ := f.sharing.Zip(t.Context(), f.link("trip"), false)
	if err := archive.Write(t.Context(), io.Discard); err == nil {
		t.Error("want an error for a missing object")
	}
}

func TestZipWriteStopsWhenTheRequestEnds(t *testing.T) {
	f := newSharingFixture()
	archive, _ := f.sharing.Zip(t.Context(), f.link("trip"), false)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	if err := archive.Write(ctx, io.Discard); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled", err)
	}
}

func TestZipWriteFailsWhenAnObjectBreaksMidway(t *testing.T) {
	f := newSharingFixture()
	f.objects["bundles/1/photo"] = brokenBody

	archive, _ := f.sharing.Zip(t.Context(), f.link("trip"), false)
	if err := archive.Write(t.Context(), io.Discard); err == nil {
		t.Error("want an error when reading an object fails")
	}
}
