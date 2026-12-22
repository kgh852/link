package links

import (
	"archive/zip"
	"context"
	"fmt"
	"io"
	"path"
	"strings"
)

const fallbackEntryName = "file"

type ObjectReader interface {
	Get(ctx context.Context, key string) (io.ReadCloser, error)
}

type Archive struct {
	Name    string
	files   []File
	objects ObjectReader
}

func (s *Sharing) Zip(ctx context.Context, code string, unlocked bool) (Archive, error) {
	l, err := s.bundle(ctx, code)
	if err != nil {
		return Archive{}, err
	}
	if err := l.Downloadable(s.deps.Now()); err != nil {
		return Archive{}, err
	}
	if err := checkUnlocked(l, unlocked); err != nil {
		return Archive{}, err
	}
	files, err := s.deps.Repo.FilesByLink(ctx, l.ID)
	if err != nil {
		return Archive{}, fmt.Errorf("list files: %w", err)
	}
	if len(files) == 0 {
		return Archive{}, ErrNotFound
	}
	if _, err := s.deps.Repo.CountDownload(ctx, l.ID); err != nil {
		return Archive{}, err
	}
	return Archive{Name: archiveName(l), files: files, objects: s.deps.Objects}, nil
}

func archiveName(l Link) string {
	if l.Title != "" {
		return l.Title + ".zip"
	}
	return l.Code + ".zip"
}

func (a Archive) Write(ctx context.Context, w io.Writer) error {
	zw := zip.NewWriter(w)
	names := entryNames{}
	for _, f := range a.files {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := a.writeEntry(ctx, zw, names.unique(f.Name), f); err != nil {
			return err
		}
	}
	if err := zw.Close(); err != nil {
		return fmt.Errorf("finish zip: %w", err)
	}
	return nil
}

func (a Archive) writeEntry(ctx context.Context, zw *zip.Writer, name string, f File) error {
	body, err := a.objects.Get(ctx, f.ObjectKey)
	if err != nil {
		return fmt.Errorf("open %s: %w", f.ObjectKey, err)
	}
	defer func() { _ = body.Close() }()
	entry, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store, Modified: f.CreatedAt})
	if err != nil {
		return fmt.Errorf("zip entry %s: %w", f.ObjectKey, err)
	}
	if _, err := io.Copy(entry, body); err != nil {
		return fmt.Errorf("copy %s: %w", f.ObjectKey, err)
	}
	return nil
}

type entryNames map[string]bool

func (n entryNames) unique(raw string) string {
	name := raw
	if name == "" || name == "." || name == ".." {
		name = fallbackEntryName
	}
	ext := path.Ext(name)
	base := strings.TrimSuffix(name, ext)
	candidate := name
	for i := 2; n[strings.ToLower(candidate)]; i++ {
		candidate = fmt.Sprintf("%s (%d)%s", base, i, ext)
	}
	n[strings.ToLower(candidate)] = true
	return candidate
}
