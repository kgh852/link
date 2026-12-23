package links

import (
	"context"
	"fmt"
	"time"
	"unicode/utf8"
)

type Field[T any] struct {
	Present bool
	Value   T
}

func Set[T any](v T) Field[T] {
	return Field[T]{Present: true, Value: v}
}

type ListFilter struct {
	Query  string
	Kind   Kind
	Before int64
	Limit  int
}

type Summary struct {
	Link
	FileCount int
	TotalSize int64
}

type Change struct {
	Title        Field[string]
	ExpiresAt    Field[*time.Time]
	Disabled     Field[bool]
	PasswordHash Field[string]
	MaxDownloads Field[*int]
	TargetURL    Field[string]
}

const (
	defaultPageSize = 50
	maxPageSize     = 100
)

type Page struct {
	Links []Summary
	Next  int64
}

type Patch struct {
	Title        Field[string]
	ExpiresAt    Field[*time.Time]
	Disabled     Field[bool]
	Password     Field[string]
	MaxDownloads Field[*int]
	TargetURL    Field[string]
}

func (p Patch) empty() bool {
	return !p.Title.Present && !p.ExpiresAt.Present && !p.Disabled.Present &&
		!p.Password.Present && !p.MaxDownloads.Present && !p.TargetURL.Present
}

func (s *Service) ListLinks(ctx context.Context, f ListFilter) (Page, error) {
	if f.Kind != "" && f.Kind != KindURL && f.Kind != KindBundle {
		return Page{}, fmt.Errorf("%w: kind must be url or bundle", ErrInvalidInput)
	}
	size := f.Limit
	if size <= 0 {
		size = defaultPageSize
	}
	size = min(size, maxPageSize)
	f.Limit = size + 1
	items, err := s.deps.Repo.ListLinks(ctx, f)
	if err != nil {
		return Page{}, err
	}
	if len(items) <= size {
		return Page{Links: items}, nil
	}
	items = items[:size]
	return Page{Links: items, Next: items[size-1].ID}, nil
}

func (s *Service) LinkDetail(ctx context.Context, id int64) (Link, []File, error) {
	l, err := s.deps.Repo.LinkByID(ctx, id)
	if err != nil {
		return Link{}, nil, err
	}
	files, err := s.deps.Repo.FilesByLink(ctx, id)
	if err != nil {
		return Link{}, nil, err
	}
	return l, files, nil
}

func (s *Service) UpdateLink(ctx context.Context, id int64, p Patch) (Link, error) {
	if p.empty() {
		return Link{}, fmt.Errorf("%w: nothing to change", ErrInvalidInput)
	}
	current, err := s.deps.Repo.LinkByID(ctx, id)
	if err != nil {
		return Link{}, err
	}
	if err := s.validatePatch(current, p); err != nil {
		return Link{}, err
	}
	change, err := s.change(p)
	if err != nil {
		return Link{}, err
	}
	updated, err := s.deps.Repo.UpdateLink(ctx, id, change)
	if err != nil {
		return Link{}, err
	}
	s.reportCacheError(s.deps.Cache.Delete(ctx, updated.Code))
	return updated, nil
}

func (s *Service) DeleteLink(ctx context.Context, id int64) ([]File, error) {
	gone, files, err := s.deps.Repo.DeleteLink(ctx, id)
	if err != nil {
		return nil, err
	}
	s.reportCacheError(s.deps.Cache.Delete(ctx, gone.Code))
	return files, nil
}

func (s *Service) validatePatch(l Link, p Patch) error {
	bundle := l.Kind == KindBundle
	switch {
	case !bundle && (p.Password.Present || p.MaxDownloads.Present):
		return fmt.Errorf("%w: password and max downloads apply to bundles only", ErrInvalidInput)
	case bundle && p.TargetURL.Present:
		return fmt.Errorf("%w: target URL applies to URL links only", ErrInvalidInput)
	case p.TargetURL.Present:
		return validateTargetURL(p.TargetURL.Value)
	case p.Title.Present && bundle && p.Title.Value == "":
		return fmt.Errorf("%w: title is required", ErrInvalidInput)
	case utf8.RuneCountInString(p.Title.Value) > maxTitleRunes:
		return fmt.Errorf("%w: title is longer than %d characters", ErrInvalidInput, maxTitleRunes)
	case len(p.Password.Value) > maxPasswordLength:
		return fmt.Errorf("%w: password is longer than %d bytes", ErrInvalidInput, maxPasswordLength)
	case p.MaxDownloads.Value != nil && *p.MaxDownloads.Value < 1:
		return fmt.Errorf("%w: max downloads must be at least 1", ErrInvalidInput)
	case p.ExpiresAt.Value != nil && !p.ExpiresAt.Value.After(s.deps.Now()):
		return fmt.Errorf("%w: expiry must be in the future", ErrInvalidInput)
	}
	return nil
}

func (s *Service) change(p Patch) (Change, error) {
	c := Change{Title: p.Title, ExpiresAt: p.ExpiresAt, Disabled: p.Disabled, MaxDownloads: p.MaxDownloads, TargetURL: p.TargetURL}
	if !p.Password.Present || p.Password.Value == "" {
		c.PasswordHash = p.Password
		return c, nil
	}
	hash, err := s.deps.HashPassword(p.Password.Value)
	if err != nil {
		return Change{}, fmt.Errorf("hash password: %w", err)
	}
	c.PasswordHash = Set(hash)
	return c, nil
}
