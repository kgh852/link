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

	"github.com/kgh852/link/internal/thumbs"
)

const (
	sniffLength    = 512
	maxNameLength  = 255
	maxThumbSource = 32 << 20
	thumbSuffix    = ".thumb.jpg"
)

var thumbnailTypes = map[string]bool{"image/jpeg": true, "image/png": true, "image/gif": true, "image/webp": true}

type File struct {
	ID          uuid.UUID `json:"id"`
	LinkID      int64     `json:"-"`
	ObjectKey   string    `json:"-"`
	Name        string    `json:"name"`
	Size        int64     `json:"size"`
	ContentType string    `json:"content_type"`
	ThumbKey    string    `json:"-"`
	Width       int       `json:"width,omitempty"`
	Height      int       `json:"height,omitempty"`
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
	OnStored       func(bytes int64)
	MakeThumbnail  func(src []byte) (thumbs.Thumbnail, error)
}

type Files struct {
	deps       FilesDeps
	thumbSlots chan struct{}
}

func NewFiles(deps FilesDeps) *Files {
	return &Files{deps: deps, thumbSlots: make(chan struct{}, 1)}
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
	capture, err := f.upload(ctx, &file, up.Body)
	if err != nil {
		return File{}, err
	}
	f.addThumbnail(ctx, &file, capture)
	created, err := f.deps.Repo.CreateFile(ctx, file)
	if err != nil {
		f.removeObjects(ctx, file)
		return File{}, fmt.Errorf("record file: %w", err)
	}
	f.deps.OnStored(created.Size)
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

func (f *Files) upload(ctx context.Context, file *File, body io.Reader) (*capture, error) {
	head := make([]byte, sniffLength)
	n, err := io.ReadFull(body, head)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return nil, fmt.Errorf("read upload: %w", err)
	}
	file.ContentType = http.DetectContentType(head[:n])
	counted := &limitedReader{r: io.MultiReader(bytes.NewReader(head[:n]), body), remaining: f.deps.MaxFileSize}
	var stream io.Reader = counted
	var kept *capture
	if thumbnailTypes[file.ContentType] {
		kept = &capture{limit: maxThumbSource}
		stream = io.TeeReader(counted, kept)
	}
	if err := f.deps.Objects.Put(ctx, file.ObjectKey, stream, file.ContentType); err != nil {
		if errors.Is(err, ErrFileTooLarge) {
			return nil, ErrFileTooLarge
		}
		return nil, fmt.Errorf("store object: %w", err)
	}
	file.Size = counted.read
	return kept, nil
}

func (f *Files) addThumbnail(ctx context.Context, file *File, kept *capture) {
	if kept == nil || kept.overflow {
		return
	}
	select {
	case f.thumbSlots <- struct{}{}:
	case <-ctx.Done():
		return
	}
	th, err := f.deps.MakeThumbnail(kept.buf.Bytes())
	<-f.thumbSlots
	if err != nil {
		return
	}
	key := file.ObjectKey + thumbSuffix
	if err := f.deps.Objects.Put(ctx, key, bytes.NewReader(th.JPEG), "image/jpeg"); err != nil {
		f.deps.OnStorageError(fmt.Errorf("thumbnail %s: %w", key, err))
		return
	}
	file.ThumbKey, file.Width, file.Height = key, th.Width, th.Height
}

func (f *Files) Delete(ctx context.Context, linkID int64, id uuid.UUID) error {
	file, err := f.deps.Repo.FileByID(ctx, linkID, id)
	if err != nil {
		return err
	}
	if err := f.deps.Repo.DeleteFile(ctx, linkID, id); err != nil {
		return fmt.Errorf("delete file row: %w", err)
	}
	f.removeObjects(ctx, file)
	return nil
}

func (f *Files) RemoveObjects(ctx context.Context, files []File) {
	for _, file := range files {
		f.removeObjects(ctx, file)
	}
}

func (f *Files) removeObjects(ctx context.Context, file File) {
	f.removeObject(ctx, file.ObjectKey)
	if file.ThumbKey != "" {
		f.removeObject(ctx, file.ThumbKey)
	}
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

type capture struct {
	buf      bytes.Buffer
	limit    int
	overflow bool
}

func (c *capture) Write(p []byte) (int, error) {
	if c.overflow {
		return len(p), nil
	}
	if c.buf.Len()+len(p) > c.limit {
		c.overflow = true
		c.buf = bytes.Buffer{}
		return len(p), nil
	}
	return c.buf.Write(p)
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
