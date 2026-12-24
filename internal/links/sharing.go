package links

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
)

type LinkResolver interface {
	Resolve(ctx context.Context, code string) (Link, error)
}

type SharingRepository interface {
	FilesByLink(ctx context.Context, linkID int64) ([]File, error)
	FileByID(ctx context.Context, linkID int64, id uuid.UUID) (File, error)
	CountDownload(ctx context.Context, linkID int64) (Link, error)
}

type Presigner interface {
	PresignDownload(ctx context.Context, key, filename string) (string, error)
	PresignView(ctx context.Context, key string) (string, error)
}

type SharingDeps struct {
	Links     LinkResolver
	Repo      SharingRepository
	Presigner Presigner
	Objects   ObjectReader
	Now       func() time.Time
}

type Sharing struct {
	deps SharingDeps
}

func NewSharing(deps SharingDeps) *Sharing {
	return &Sharing{deps: deps}
}

type Gallery struct {
	Link  Link
	Files []File
}

func (s *Sharing) Open(ctx context.Context, l Link, unlocked bool) (Gallery, error) {
	if err := requireBundle(l); err != nil {
		return Gallery{}, err
	}
	if err := l.Viewable(s.deps.Now()); err != nil {
		return Gallery{}, err
	}
	if err := checkUnlocked(l, unlocked); err != nil {
		return Gallery{}, err
	}
	files, err := s.deps.Repo.FilesByLink(ctx, l.ID)
	if err != nil {
		return Gallery{}, fmt.Errorf("list files: %w", err)
	}
	return Gallery{Link: l, Files: files}, nil
}

func (s *Sharing) Download(ctx context.Context, l Link, fileID uuid.UUID, unlocked bool) (string, error) {
	if err := requireBundle(l); err != nil {
		return "", err
	}
	if err := l.Downloadable(s.deps.Now()); err != nil {
		return "", err
	}
	if err := checkUnlocked(l, unlocked); err != nil {
		return "", err
	}
	file, err := s.deps.Repo.FileByID(ctx, l.ID, fileID)
	if err != nil {
		return "", err
	}
	if _, err := s.deps.Repo.CountDownload(ctx, l.ID); err != nil {
		return "", err
	}
	url, err := s.deps.Presigner.PresignDownload(ctx, file.ObjectKey, file.Name)
	if err != nil {
		return "", fmt.Errorf("presign download: %w", err)
	}
	return url, nil
}

func (s *Sharing) Thumbnail(ctx context.Context, l Link, fileID uuid.UUID, unlocked bool) (string, error) {
	file, err := s.viewableImage(ctx, l, fileID, unlocked)
	if err != nil {
		return "", err
	}
	url, err := s.deps.Presigner.PresignView(ctx, file.ThumbKey)
	if err != nil {
		return "", fmt.Errorf("presign thumbnail: %w", err)
	}
	return url, nil
}

func (s *Sharing) View(ctx context.Context, l Link, fileID uuid.UUID, unlocked bool) (string, error) {
	file, err := s.viewableImage(ctx, l, fileID, unlocked)
	if err != nil {
		return "", err
	}
	url, err := s.deps.Presigner.PresignView(ctx, file.ObjectKey)
	if err != nil {
		return "", fmt.Errorf("presign view: %w", err)
	}
	return url, nil
}

func (s *Sharing) viewableImage(ctx context.Context, l Link, fileID uuid.UUID, unlocked bool) (File, error) {
	if err := requireBundle(l); err != nil {
		return File{}, err
	}
	if err := l.Viewable(s.deps.Now()); err != nil {
		return File{}, err
	}
	if err := checkUnlocked(l, unlocked); err != nil {
		return File{}, err
	}
	file, err := s.deps.Repo.FileByID(ctx, l.ID, fileID)
	if err != nil {
		return File{}, err
	}
	if file.ThumbKey == "" {
		return File{}, ErrNotFound
	}
	return file, nil
}

func (s *Sharing) Unlock(ctx context.Context, code, password string) (Link, error) {
	l, err := s.bundle(ctx, code)
	if err != nil {
		return Link{}, err
	}
	if err := l.Viewable(s.deps.Now()); err != nil {
		return Link{}, err
	}
	if l.PasswordHash == "" {
		return Link{}, ErrNotFound
	}
	if !VerifyPassword(l.PasswordHash, password) {
		return Link{}, ErrWrongPassword
	}
	return l, nil
}

func (s *Sharing) bundle(ctx context.Context, code string) (Link, error) {
	l, err := s.deps.Links.Resolve(ctx, code)
	if err != nil {
		return Link{}, err
	}
	return l, requireBundle(l)
}

func requireBundle(l Link) error {
	if l.Kind != KindBundle {
		return ErrNotFound
	}
	return nil
}

func checkUnlocked(l Link, unlocked bool) error {
	if l.PasswordHash != "" && !unlocked {
		return ErrLocked
	}
	return nil
}
