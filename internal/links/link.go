package links

import "time"

type Kind string

const (
	KindURL    Kind = "url"
	KindBundle Kind = "bundle"
)

type Link struct {
	ID            int64      `json:"id"`
	Code          string     `json:"code"`
	Kind          Kind       `json:"kind"`
	TargetURL     string     `json:"target_url,omitempty"`
	Title         string     `json:"title,omitempty"`
	PasswordHash  string     `json:"password_hash,omitempty"`
	ExpiresAt     *time.Time `json:"expires_at,omitempty"`
	MaxDownloads  *int       `json:"max_downloads,omitempty"`
	DownloadCount int        `json:"download_count"`
	Disabled      bool       `json:"disabled"`
	CreatedAt     time.Time  `json:"created_at"`
	UpdatedAt     time.Time  `json:"updated_at"`
}

func (l Link) Viewable(now time.Time) error {
	if l.Disabled {
		return ErrDisabled
	}
	if l.ExpiresAt != nil && !now.Before(*l.ExpiresAt) {
		return ErrExpired
	}
	return nil
}

func (l Link) Downloadable(now time.Time) error {
	if err := l.Viewable(now); err != nil {
		return err
	}
	if l.MaxDownloads != nil && l.DownloadCount >= *l.MaxDownloads {
		return ErrDownloadLimit
	}
	return nil
}
