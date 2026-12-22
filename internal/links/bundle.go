package links

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	maxTitleRunes     = 200
	maxPasswordLength = 1024
)

type NewBundle struct {
	Title        string
	Code         string
	Password     string
	ExpiresAt    *time.Time
	MaxDownloads *int
}

func (s *Service) CreateBundle(ctx context.Context, in NewBundle) (Link, error) {
	in.Title = strings.TrimSpace(in.Title)
	if err := s.validateBundle(in); err != nil {
		return Link{}, err
	}
	l := Link{Kind: KindBundle, Title: in.Title, ExpiresAt: s.bundleExpiry(in.ExpiresAt), MaxDownloads: in.MaxDownloads}
	if in.Password != "" {
		hash, err := s.deps.HashPassword(in.Password)
		if err != nil {
			return Link{}, fmt.Errorf("hash password: %w", err)
		}
		l.PasswordHash = hash
	}
	if in.Code != "" {
		l.Code = in.Code
		return s.insert(ctx, l)
	}
	return s.insertWithGeneratedCode(ctx, l)
}

func (s *Service) validateBundle(in NewBundle) error {
	switch {
	case in.Title == "":
		return fmt.Errorf("%w: title is required", ErrInvalidInput)
	case utf8.RuneCountInString(in.Title) > maxTitleRunes:
		return fmt.Errorf("%w: title is longer than %d characters", ErrInvalidInput, maxTitleRunes)
	case len(in.Password) > maxPasswordLength:
		return fmt.Errorf("%w: password is longer than %d bytes", ErrInvalidInput, maxPasswordLength)
	case in.MaxDownloads != nil && *in.MaxDownloads < 1:
		return fmt.Errorf("%w: max downloads must be at least 1", ErrInvalidInput)
	case in.ExpiresAt != nil && !in.ExpiresAt.After(s.deps.Now()):
		return fmt.Errorf("%w: expiry must be in the future", ErrInvalidInput)
	case in.Code != "":
		return ValidateCode(in.Code)
	}
	return nil
}

func (s *Service) bundleExpiry(requested *time.Time) *time.Time {
	if requested != nil || s.deps.DefaultBundleExpiry == 0 {
		return requested
	}
	expires := s.deps.Now().Add(s.deps.DefaultBundleExpiry)
	return &expires
}
