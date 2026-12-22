package links_test

import (
	"errors"
	"testing"
	"time"

	"github.com/kgh852/link/internal/links"
)

var now = time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)

func ptr[T any](v T) *T { return &v }

func TestViewable(t *testing.T) {
	cases := []struct {
		name string
		link links.Link
		want error
	}{
		{"active", links.Link{}, nil},
		{"future expiry", links.Link{ExpiresAt: ptr(now.Add(time.Minute))}, nil},
		{"expired", links.Link{ExpiresAt: ptr(now.Add(-time.Minute))}, links.ErrExpired},
		{"expires exactly now", links.Link{ExpiresAt: ptr(now)}, links.ErrExpired},
		{"disabled", links.Link{Disabled: true}, links.ErrDisabled},
		{"download limit does not block viewing", links.Link{MaxDownloads: ptr(1), DownloadCount: 1}, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := c.link.Viewable(now)
			if !errors.Is(err, c.want) {
				t.Errorf("Viewable = %v, want %v", err, c.want)
			}
			if c.want != nil && !errors.Is(err, links.ErrGone) {
				t.Errorf("%v does not wrap ErrGone", err)
			}
		})
	}
}

func TestDownloadable(t *testing.T) {
	cases := []struct {
		name string
		link links.Link
		want error
	}{
		{"no limit", links.Link{DownloadCount: 1000}, nil},
		{"below limit", links.Link{MaxDownloads: ptr(3), DownloadCount: 2}, nil},
		{"at limit", links.Link{MaxDownloads: ptr(3), DownloadCount: 3}, links.ErrDownloadLimit},
		{"expired wins", links.Link{ExpiresAt: ptr(now.Add(-time.Second))}, links.ErrExpired},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := c.link.Downloadable(now)
			if !errors.Is(err, c.want) {
				t.Errorf("Downloadable = %v, want %v", err, c.want)
			}
			if c.want != nil && !errors.Is(err, links.ErrGone) {
				t.Errorf("%v does not wrap ErrGone", err)
			}
		})
	}
}
