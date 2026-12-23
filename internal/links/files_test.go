package links_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/kgh852/link/internal/links"
	"github.com/kgh852/link/internal/thumbs"
)

const bundleID = 7

type fakeFileRepo struct {
	links     map[int64]links.Link
	files     map[uuid.UUID]links.File
	createErr error
}

func (r *fakeFileRepo) LinkByID(_ context.Context, id int64) (links.Link, error) {
	l, ok := r.links[id]
	if !ok {
		return links.Link{}, links.ErrNotFound
	}
	return l, nil
}

func (r *fakeFileRepo) CountFiles(_ context.Context, linkID int64) (int, error) {
	n := 0
	for _, f := range r.files {
		if f.LinkID == linkID {
			n++
		}
	}
	return n, nil
}

func (r *fakeFileRepo) CreateFile(_ context.Context, f links.File) (links.File, error) {
	if r.createErr != nil {
		return links.File{}, r.createErr
	}
	r.files[f.ID] = f
	return f, nil
}

func (r *fakeFileRepo) FileByID(_ context.Context, linkID int64, id uuid.UUID) (links.File, error) {
	f, ok := r.files[id]
	if !ok || f.LinkID != linkID {
		return links.File{}, links.ErrNotFound
	}
	return f, nil
}

func (r *fakeFileRepo) DeleteFile(_ context.Context, linkID int64, id uuid.UUID) error {
	if _, err := r.FileByID(context.Background(), linkID, id); err != nil {
		return err
	}
	delete(r.files, id)
	return nil
}

type fakeObjects struct {
	stored    map[string][]byte
	types     map[string]string
	putErr    error
	deleteErr error
}

func (o *fakeObjects) Put(_ context.Context, key string, body io.Reader, contentType string) error {
	data, err := io.ReadAll(body)
	if err != nil {
		return fmt.Errorf("upload part: %w", err)
	}
	if o.putErr != nil {
		return o.putErr
	}
	o.stored[key], o.types[key] = data, contentType
	return nil
}

func (o *fakeObjects) Delete(_ context.Context, key string) error {
	if o.deleteErr != nil {
		return o.deleteErr
	}
	delete(o.stored, key)
	return nil
}

type filesFixture struct {
	repo          *fakeFileRepo
	objects       *fakeObjects
	files         *links.Files
	storageErrors []error
	storedBytes   []int64
	thumbInputs   [][]byte
	thumbErr      error
}

var fileID = uuid.MustParse("0190a5f4-0000-7000-8000-000000000001")

func newFilesFixture(maxFiles int, maxSize int64) *filesFixture {
	f := &filesFixture{
		repo: &fakeFileRepo{
			links: map[int64]links.Link{
				bundleID: {ID: bundleID, Kind: links.KindBundle},
				8:        {ID: 8, Kind: links.KindURL},
			},
			files: map[uuid.UUID]links.File{},
		},
		objects: &fakeObjects{stored: map[string][]byte{}, types: map[string]string{}},
	}
	f.files = links.NewFiles(links.FilesDeps{
		Repo:           f.repo,
		Objects:        f.objects,
		NewID:          func() uuid.UUID { return fileID },
		MaxFiles:       maxFiles,
		MaxFileSize:    maxSize,
		OnStorageError: func(err error) { f.storageErrors = append(f.storageErrors, err) },
		OnStored:       func(n int64) { f.storedBytes = append(f.storedBytes, n) },
		MakeThumbnail: func(src []byte) (thumbs.Thumbnail, error) {
			f.thumbInputs = append(f.thumbInputs, src)
			if f.thumbErr != nil {
				return thumbs.Thumbnail{}, f.thumbErr
			}
			return thumbs.Thumbnail{JPEG: []byte("thumb-jpeg"), Width: 4000, Height: 3000}, nil
		},
	})
	return f
}

var pngHeader = []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR")

func TestAddFileStoresObjectThenRow(t *testing.T) {
	f := newFilesFixture(50, 1<<20)

	got, err := f.files.Add(t.Context(), bundleID, links.Upload{Name: "beach.png", Body: bytes.NewReader(pngHeader)})
	if err != nil {
		t.Fatal(err)
	}
	key := fmt.Sprintf("bundles/%d/%s", bundleID, fileID)
	if got.ID != fileID || got.LinkID != bundleID || got.ObjectKey != key || got.Name != "beach.png" ||
		got.Size != int64(len(pngHeader)) || got.ContentType != "image/png" || got.Position != 0 {
		t.Errorf("got %+v", got)
	}
	if !bytes.Equal(f.objects.stored[key], pngHeader) || f.objects.types[key] != "image/png" {
		t.Errorf("object %q = %q (%s)", key, f.objects.stored[key], f.objects.types[key])
	}
	if _, ok := f.repo.files[fileID]; !ok {
		t.Error("no file row")
	}
}

func TestAddFileSniffsTypeInsteadOfTrustingTheName(t *testing.T) {
	f := newFilesFixture(50, 1<<20)

	got, err := f.files.Add(t.Context(), bundleID, links.Upload{Name: "photo.jpg", Body: strings.NewReader("<html><script>alert(1)</script>")})
	if err != nil {
		t.Fatal(err)
	}
	if got.ContentType != "text/html; charset=utf-8" {
		t.Errorf("ContentType = %q", got.ContentType)
	}
}

func TestAddFilePositionFollowsExistingFiles(t *testing.T) {
	f := newFilesFixture(50, 1<<20)
	f.repo.files[uuid.New()] = links.File{LinkID: bundleID}
	f.repo.files[uuid.New()] = links.File{LinkID: bundleID}

	got, err := f.files.Add(t.Context(), bundleID, links.Upload{Name: "c.txt", Body: strings.NewReader("c")})
	if err != nil {
		t.Fatal(err)
	}
	if got.Position != 2 {
		t.Errorf("Position = %d, want 2", got.Position)
	}
}

func TestAddFileCleansName(t *testing.T) {
	cases := map[string]string{
		`C:\Users\me\photo.jpg`:  "photo.jpg",
		"../../etc/passwd":       "passwd",
		"a\x00b\nc.txt":          "abc.txt",
		"  spaced.txt  ":         "spaced.txt",
		strings.Repeat("가", 100): strings.Repeat("가", 85),
		"한글 파일.pdf":              "한글 파일.pdf",
	}
	for in, want := range cases {
		f := newFilesFixture(50, 1<<20)
		got, err := f.files.Add(t.Context(), bundleID, links.Upload{Name: in, Body: strings.NewReader("x")})
		if err != nil {
			t.Fatalf("%q: %v", in, err)
		}
		if got.Name != want {
			t.Errorf("%q: Name = %q, want %q", in, got.Name, want)
		}
	}
}

func TestAddFileAcceptsExactLimit(t *testing.T) {
	f := newFilesFixture(50, 4)
	if _, err := f.files.Add(t.Context(), bundleID, links.Upload{Name: "four", Body: strings.NewReader("1234")}); err != nil {
		t.Error(err)
	}
}

func TestAddFileRejections(t *testing.T) {
	cases := []struct {
		name   string
		linkID int64
		upload links.Upload
		want   error
	}{
		{"too large", bundleID, links.Upload{Name: "big", Body: strings.NewReader("12345")}, links.ErrFileTooLarge},
		{"no name", bundleID, links.Upload{Name: " /\x00 ", Body: strings.NewReader("x")}, links.ErrInvalidInput},
		{"unknown bundle", 99, links.Upload{Name: "a", Body: strings.NewReader("x")}, links.ErrNotFound},
		{"url link", 8, links.Upload{Name: "a", Body: strings.NewReader("x")}, links.ErrNotFound},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFilesFixture(50, 4)
			_, err := f.files.Add(t.Context(), tc.linkID, tc.upload)
			if !errors.Is(err, tc.want) {
				t.Errorf("err = %v, want %v", err, tc.want)
			}
			if len(f.objects.stored) != 0 || len(f.repo.files) != 0 {
				t.Error("rejected upload left an object or a row")
			}
		})
	}
}

func TestAddFileRefusesFullBundle(t *testing.T) {
	f := newFilesFixture(2, 1<<20)
	f.repo.files[uuid.New()] = links.File{LinkID: bundleID}
	f.repo.files[uuid.New()] = links.File{LinkID: bundleID}

	_, err := f.files.Add(t.Context(), bundleID, links.Upload{Name: "third", Body: strings.NewReader("x")})

	if !errors.Is(err, links.ErrBundleFull) {
		t.Errorf("err = %v, want ErrBundleFull", err)
	}
}

func TestAddFileRemovesObjectWhenRowFails(t *testing.T) {
	f := newFilesFixture(50, 1<<20)
	f.repo.createErr = errors.New("db down")

	_, err := f.files.Add(t.Context(), bundleID, links.Upload{Name: "a", Body: strings.NewReader("x")})

	if err == nil || !strings.Contains(err.Error(), "db down") {
		t.Errorf("err = %v", err)
	}
	if len(f.objects.stored) != 0 {
		t.Error("object left behind without a row")
	}
}

func TestAddFileReportsObjectLeftBehind(t *testing.T) {
	f := newFilesFixture(50, 1<<20)
	f.repo.createErr = errors.New("db down")
	f.objects.deleteErr = errors.New("s3 down")

	_, _ = f.files.Add(t.Context(), bundleID, links.Upload{Name: "a", Body: strings.NewReader("x")})

	if len(f.storageErrors) != 1 || !strings.Contains(f.storageErrors[0].Error(), "bundles/7/") {
		t.Errorf("storage errors = %v, want one naming the orphaned key", f.storageErrors)
	}
}

func TestAddFileFailsWhenUploadFails(t *testing.T) {
	f := newFilesFixture(50, 1<<20)
	f.objects.putErr = errors.New("s3 down")

	_, err := f.files.Add(t.Context(), bundleID, links.Upload{Name: "a", Body: strings.NewReader("x")})

	if err == nil || len(f.repo.files) != 0 {
		t.Errorf("err = %v, rows = %d", err, len(f.repo.files))
	}
}

func TestDeleteFileRemovesRowAndObject(t *testing.T) {
	f := newFilesFixture(50, 1<<20)
	added, _ := f.files.Add(t.Context(), bundleID, links.Upload{Name: "a", Body: strings.NewReader("x")})

	if err := f.files.Delete(t.Context(), bundleID, added.ID); err != nil {
		t.Fatal(err)
	}
	if len(f.repo.files) != 0 || len(f.objects.stored) != 0 {
		t.Errorf("rows %d objects %d", len(f.repo.files), len(f.objects.stored))
	}
}

func TestDeleteFileSucceedsAndReportsWhenObjectDeleteFails(t *testing.T) {
	f := newFilesFixture(50, 1<<20)
	added, _ := f.files.Add(t.Context(), bundleID, links.Upload{Name: "a", Body: strings.NewReader("x")})
	f.objects.deleteErr = errors.New("s3 down")

	if err := f.files.Delete(t.Context(), bundleID, added.ID); err != nil {
		t.Fatal(err)
	}
	if len(f.repo.files) != 0 || len(f.storageErrors) != 1 {
		t.Errorf("rows %d storage errors %v", len(f.repo.files), f.storageErrors)
	}
}

func TestDeleteFileOfAnotherBundle(t *testing.T) {
	f := newFilesFixture(50, 1<<20)
	added, _ := f.files.Add(t.Context(), bundleID, links.Upload{Name: "a", Body: strings.NewReader("x")})

	if err := f.files.Delete(t.Context(), 8, added.ID); !errors.Is(err, links.ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
	if len(f.objects.stored) != 1 {
		t.Error("object of another bundle deleted")
	}
}

func TestAddImageStoresThumbnailAndSize(t *testing.T) {
	f := newFilesFixture(50, 1<<20)

	got, err := f.files.Add(t.Context(), bundleID, links.Upload{Name: "beach.png", Body: bytes.NewReader(pngHeader)})
	if err != nil {
		t.Fatal(err)
	}

	thumbKey := got.ObjectKey + ".thumb.jpg"
	if got.ThumbKey != thumbKey || got.Width != 4000 || got.Height != 3000 {
		t.Errorf("got %+v", got)
	}
	if string(f.objects.stored[thumbKey]) != "thumb-jpeg" || f.objects.types[thumbKey] != "image/jpeg" {
		t.Errorf("thumbnail object %q (%s)", f.objects.stored[thumbKey], f.objects.types[thumbKey])
	}
	if len(f.thumbInputs) != 1 || !bytes.Equal(f.thumbInputs[0], pngHeader) {
		t.Errorf("thumbnailer got %q, want the whole uploaded image", f.thumbInputs)
	}
	if f.repo.files[fileID].ThumbKey != thumbKey {
		t.Error("thumbnail key not recorded in the row")
	}
}

func TestAddWithoutThumbnail(t *testing.T) {
	big := append(append([]byte{}, pngHeader...), make([]byte, 33<<20)...)
	cases := map[string]struct {
		body     []byte
		thumbErr error
		wantCall bool
	}{
		"not an image":     {[]byte("%PDF-1.7"), nil, false},
		"image over 32MiB": {big, nil, false},
		"decode fails":     {pngHeader, errors.New("corrupt"), true},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFilesFixture(50, 64<<20)
			f.thumbErr = tc.thumbErr

			got, err := f.files.Add(t.Context(), bundleID, links.Upload{Name: "a", Body: bytes.NewReader(tc.body)})

			if err != nil {
				t.Fatalf("upload failed because of the thumbnail: %v", err)
			}
			if got.ThumbKey != "" || got.Width != 0 || len(f.objects.stored) != 1 {
				t.Errorf("got %+v, objects %d", got, len(f.objects.stored))
			}
			if (len(f.thumbInputs) == 1) != tc.wantCall {
				t.Errorf("thumbnailer called %d times", len(f.thumbInputs))
			}
		})
	}
}

func TestAddImageRemovesBothObjectsWhenRowFails(t *testing.T) {
	f := newFilesFixture(50, 1<<20)
	f.repo.createErr = errors.New("db down")

	_, _ = f.files.Add(t.Context(), bundleID, links.Upload{Name: "a.png", Body: bytes.NewReader(pngHeader)})

	if len(f.objects.stored) != 0 {
		t.Errorf("left behind: %v", keys(f.objects.stored))
	}
}

func TestDeleteImageRemovesThumbnailToo(t *testing.T) {
	f := newFilesFixture(50, 1<<20)
	added, _ := f.files.Add(t.Context(), bundleID, links.Upload{Name: "a.png", Body: bytes.NewReader(pngHeader)})

	if err := f.files.Delete(t.Context(), bundleID, added.ID); err != nil {
		t.Fatal(err)
	}
	if len(f.objects.stored) != 0 {
		t.Errorf("left behind: %v", keys(f.objects.stored))
	}
}

func keys(m map[string][]byte) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func TestThumbnailsAreMadeOneAtATime(t *testing.T) {
	var mu sync.Mutex
	running, peak := 0, 0
	repo := &lockedRepo{fakeFileRepo: &fakeFileRepo{links: map[int64]links.Link{bundleID: {ID: bundleID, Kind: links.KindBundle}}, files: map[uuid.UUID]links.File{}}}
	files := links.NewFiles(links.FilesDeps{
		Repo:           repo,
		Objects:        &lockedObjects{fakeObjects: &fakeObjects{stored: map[string][]byte{}, types: map[string]string{}}},
		NewID:          uuid.New,
		MaxFiles:       50,
		MaxFileSize:    1 << 20,
		OnStorageError: func(error) {},
		OnStored:       func(int64) {},
		MakeThumbnail: func([]byte) (thumbs.Thumbnail, error) {
			mu.Lock()
			running++
			peak = max(peak, running)
			mu.Unlock()
			time.Sleep(50 * time.Millisecond)
			mu.Lock()
			running--
			mu.Unlock()
			return thumbs.Thumbnail{JPEG: []byte("t"), Width: 1, Height: 1}, nil
		},
	})

	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			if _, err := files.Add(t.Context(), bundleID, links.Upload{Name: "a.png", Body: bytes.NewReader(pngHeader)}); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()

	if peak != 1 {
		t.Errorf("%d thumbnails made at once, want 1", peak)
	}
}

type lockedRepo struct {
	mu sync.Mutex
	*fakeFileRepo
}

func (r *lockedRepo) CountFiles(ctx context.Context, id int64) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.fakeFileRepo.CountFiles(ctx, id)
}

func (r *lockedRepo) CreateFile(ctx context.Context, f links.File) (links.File, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.fakeFileRepo.CreateFile(ctx, f)
}

type lockedObjects struct {
	mu sync.Mutex
	*fakeObjects
}

func (o *lockedObjects) Put(ctx context.Context, key string, body io.Reader, contentType string) error {
	data, err := io.ReadAll(body)
	if err != nil {
		return err
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.fakeObjects.Put(ctx, key, bytes.NewReader(data), contentType)
}

func TestRemoveObjectsDeletesOriginalsAndThumbnails(t *testing.T) {
	f := newFilesFixture(50, 1<<20)
	img, _ := f.files.Add(t.Context(), bundleID, links.Upload{Name: "a.png", Body: bytes.NewReader(pngHeader)})
	fileID2 := uuid.New()
	f.objects.stored["bundles/1/doc"] = []byte("pdf")

	f.files.RemoveObjects(t.Context(), []links.File{img, {ID: fileID2, ObjectKey: "bundles/1/doc"}})

	if len(f.objects.stored) != 0 {
		t.Errorf("left behind: %v", keys(f.objects.stored))
	}
}

func TestStoredBytesReportedOnlyForKeptFiles(t *testing.T) {
	f := newFilesFixture(50, 1<<20)
	if _, err := f.files.Add(t.Context(), bundleID, links.Upload{Name: "a.txt", Body: strings.NewReader("hello")}); err != nil {
		t.Fatal(err)
	}
	f.repo.createErr = errors.New("insert failed")
	_, _ = f.files.Add(t.Context(), bundleID, links.Upload{Name: "b.txt", Body: strings.NewReader("lost")})
	f.repo.createErr = nil
	_, _ = f.files.Add(t.Context(), bundleID, links.Upload{Name: "c.txt", Body: strings.NewReader(strings.Repeat("x", 2<<20))})

	if len(f.storedBytes) != 1 || f.storedBytes[0] != 5 {
		t.Errorf("reported %v, want [5]", f.storedBytes)
	}
}
