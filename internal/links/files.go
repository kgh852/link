package links

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
)

const (
	sniffLength   = 512
	maxNameLength = 255
)

type File struct {
	ID          uuid.UUID `json:"id"`
	LinkID      int64     `json:"-"`
	ObjectKey   string    `json:"-"`
	Name        string    `json:"name"`
	Size        int64     `json:"size"`
	ContentType string    `json:"content_type"`
	Position    int       `json:"position"`
	CreatedAt   time.Time `json:"created_at"`
}

type FileRepository interface {
	LinkByID(ctx context.Context, id int64) (Link, error)
	CountFiles(ctx context.Context, linkID int64) (int, error)
	CreateFile(ctx context.Context, f File) (File, error)
	FileByID(ctx context.Context, linkID int64, id uuid.UUID) (File, error)
	DeleteFile(ctx context.Context, linkID int64, id uuid.UUID) error
}

type Objects interface {
	Put(ctx context.Context, key string, body io.Reader, contentType string) error
	Delete(ctx context.Context, key string) error
}

type FilesDeps struct {
	Repo           FileRepository
	Objects        Objects
	NewID          func() uuid.UUID
	MaxFiles       int
	MaxFileSize    int64
	OnStorageError func(error)
}

type Files struct {
	deps FilesDeps
}

func NewFiles(deps FilesDeps) *Files {
	return &Files{deps: deps}
}

type Upload struct {
	Name string
	Body io.Reader
}

func (f *Files) Add(ctx context.Context, linkID int64, up Upload) (File, error) {
	name := cleanName(up.Name)
	if name == "" {
		return File{}, fmt.Errorf("%w: file name is required", ErrInvalidInput)
	}
	position, err := f.nextPosition(ctx, linkID)
	if err != nil {
		return File{}, err
	}
	file := File{ID: f.deps.NewID(), LinkID: linkID, Name: name, Position: position}
	file.ObjectKey = fmt.Sprintf("bundles/%d/%s", linkID, file.ID)
	if err := f.upload(ctx, &file, up.Body); err != nil {
		return File{}, err
	}
	created, err := f.deps.Repo.CreateFile(ctx, file)
	if err != nil {
		f.removeObject(ctx, file.ObjectKey)
		return File{}, fmt.Errorf("record file: %w", err)
	}
	return created, nil
}

func (f *Files) nextPosition(ctx context.Context, linkID int64) (int, error) {
	l, err := f.deps.Repo.LinkByID(ctx, linkID)
	if err != nil {
		return 0, err
	}
	if l.Kind != KindBundle {
		return 0, ErrNotFound
	}
	count, err := f.deps.Repo.CountFiles(ctx, linkID)
	if err != nil {
		return 0, fmt.Errorf("count files: %w", err)
	}
	if count >= f.deps.MaxFiles {
		return 0, ErrBundleFull
	}
	return count, nil
}

func (f *Files) upload(ctx context.Context, file *File, body io.Reader) error {
	head := make([]byte, sniffLength)
	n, err := io.ReadFull(body, head)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return fmt.Errorf("read upload: %w", err)
	}
	file.ContentType = http.DetectContentType(head[:n])
	counted := &limitedReader{r: io.MultiReader(bytes.NewReader(head[:n]), body), remaining: f.deps.MaxFileSize}
	if err := f.deps.Objects.Put(ctx, file.ObjectKey, counted, file.ContentType); err != nil {
		if errors.Is(err, ErrFileTooLarge) {
			return ErrFileTooLarge
		}
		return fmt.Errorf("store object: %w", err)
	}
	file.Size = counted.read
	return nil
}

func (f *Files) Delete(ctx context.Context, linkID int64, id uuid.UUID) error {
	file, err := f.deps.Repo.FileByID(ctx, linkID, id)
	if err != nil {
		return err
	}
	if err := f.deps.Repo.DeleteFile(ctx, linkID, id); err != nil {
		return fmt.Errorf("delete file row: %w", err)
	}
	f.removeObject(ctx, file.ObjectKey)
	return nil
}

func (f *Files) removeObject(ctx context.Context, key string) {
	if err := f.deps.Objects.Delete(context.WithoutCancel(ctx), key); err != nil {
		f.deps.OnStorageError(fmt.Errorf("object %s left in bucket: %w", key, err))
	}
}

func cleanName(raw string) string {
	if i := strings.LastIndexAny(raw, `/\`); i >= 0 {
		raw = raw[i+1:]
	}
	name := strings.TrimSpace(strings.Map(dropControl, raw))
	for len(name) > maxNameLength {
		_, size := utf8.DecodeLastRuneInString(name)
		name = name[:len(name)-size]
	}
	return name
}

func dropControl(r rune) rune {
	if unicode.IsControl(r) {
		return -1
	}
	return r
}

type limitedReader struct {
	r         io.Reader
	remaining int64
	read      int64
}

func (l *limitedReader) Read(p []byte) (int, error) {
	n, err := l.r.Read(p)
	l.read += int64(n)
	if l.read > l.remaining {
		return n, ErrFileTooLarge
	}
	return n, err
}
