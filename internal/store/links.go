package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/kgh852/link/internal/links"
)

const uniqueViolation = "23505"

const linkColumns = `id, code, kind, COALESCE(target_url, ''), title, COALESCE(password_hash, ''),
	expires_at, max_downloads, download_count, disabled, created_at, updated_at`

func (s *Store) CreateLink(ctx context.Context, l links.Link) (links.Link, error) {
	row := s.pool.QueryRow(ctx, `
		INSERT INTO links (code, kind, target_url, title, password_hash, expires_at, max_downloads)
		VALUES ($1, $2, NULLIF($3, ''), $4, NULLIF($5, ''), $6, $7)
		RETURNING `+linkColumns,
		l.Code, l.Kind, l.TargetURL, l.Title, l.PasswordHash, l.ExpiresAt, l.MaxDownloads)
	created, err := scanLink(row)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == uniqueViolation {
		return links.Link{}, links.ErrCodeTaken
	}
	if err != nil {
		return links.Link{}, fmt.Errorf("create link: %w", err)
	}
	return created, nil
}

func (s *Store) LinkByCode(ctx context.Context, code string) (links.Link, error) {
	row := s.pool.QueryRow(ctx, `SELECT `+linkColumns+` FROM links WHERE code = $1`, code)
	l, err := scanLink(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return links.Link{}, links.ErrNotFound
	}
	if err != nil {
		return links.Link{}, fmt.Errorf("link by code: %w", err)
	}
	return l, nil
}

func scanLink(row pgx.Row) (links.Link, error) {
	var l links.Link
	err := row.Scan(&l.ID, &l.Code, &l.Kind, &l.TargetURL, &l.Title, &l.PasswordHash,
		&l.ExpiresAt, &l.MaxDownloads, &l.DownloadCount, &l.Disabled, &l.CreatedAt, &l.UpdatedAt)
	return l, err
}
