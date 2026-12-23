package links

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"time"
)

const codeAttempts = 5

type Repository interface {
	CreateLink(ctx context.Context, l Link) (Link, error)
	LinkByCode(ctx context.Context, code string) (Link, error)
	LinkByID(ctx context.Context, id int64) (Link, error)
	ListLinks(ctx context.Context, f ListFilter) ([]Summary, error)
	FilesByLink(ctx context.Context, linkID int64) ([]File, error)
	UpdateLink(ctx context.Context, id int64, c Change) (Link, error)
	DeleteLink(ctx context.Context, id int64) (Link, []File, error)
}

type Cache interface {
	Get(ctx context.Context, code string) (Link, bool, error)
	Set(ctx context.Context, l Link) error
	Delete(ctx context.Context, code string) error
}

type Deps struct {
	Repo                Repository
	Cache               Cache
	Now                 func() time.Time
	NewCode             func() (string, error)
	OnCacheError        func(error)
	DefaultBundleExpiry time.Duration
	HashPassword        func(string) (string, error)
}

type Service struct {
	deps Deps
}

func NewService(deps Deps) *Service {
	return &Service{deps: deps}
}

type NewURLLink struct {
	TargetURL string
	Code      string
	ExpiresAt *time.Time
}

func (s *Service) CreateURLLink(ctx context.Context, in NewURLLink) (Link, error) {
	if err := s.validateURLLink(in); err != nil {
		return Link{}, err
	}
	l := Link{Kind: KindURL, TargetURL: in.TargetURL, ExpiresAt: in.ExpiresAt}
	if in.Code != "" {
		l.Code = in.Code
		return s.insert(ctx, l)
	}
	return s.insertWithGeneratedCode(ctx, l)
}

func (s *Service) validateURLLink(in NewURLLink) error {
	if err := validateTargetURL(in.TargetURL); err != nil {
		return err
	}
	if in.ExpiresAt != nil && !in.ExpiresAt.After(s.deps.Now()) {
		return fmt.Errorf("%w: expiry must be in the future", ErrInvalidInput)
	}
	if in.Code == "" {
		return nil
	}
	return ValidateCode(in.Code)
}

func validateTargetURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("%w: target must be an absolute http(s) URL", ErrInvalidInput)
	}
	return nil
}

func (s *Service) insertWithGeneratedCode(ctx context.Context, l Link) (Link, error) {
	for range codeAttempts {
		code, err := s.deps.NewCode()
		if err != nil {
			return Link{}, fmt.Errorf("generate code: %w", err)
		}
		l.Code = code
		created, err := s.insert(ctx, l)
		if !errors.Is(err, ErrCodeTaken) {
			return created, err
		}
	}
	return Link{}, ErrCodeTaken
}

func (s *Service) insert(ctx context.Context, l Link) (Link, error) {
	created, err := s.deps.Repo.CreateLink(ctx, l)
	if err != nil {
		return Link{}, err
	}
	s.reportCacheError(s.deps.Cache.Delete(ctx, created.Code))
	return created, nil
}

func (s *Service) Resolve(ctx context.Context, code string) (Link, error) {
	cached, hit, err := s.deps.Cache.Get(ctx, code)
	s.reportCacheError(err)
	if hit {
		return cached, nil
	}
	l, err := s.deps.Repo.LinkByCode(ctx, code)
	if err != nil {
		return Link{}, err
	}
	s.reportCacheError(s.deps.Cache.Set(ctx, l))
	return l, nil
}

func (s *Service) reportCacheError(err error) {
	if err != nil {
		s.deps.OnCacheError(err)
	}
}
