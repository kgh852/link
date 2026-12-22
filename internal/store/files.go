package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/kgh852/link/internal/links"
)

const foreignKeyViolation = "23503"

const fileColumns = `id, link_id, object_key, COALESCE(thumb_key, ''), COALESCE(width, 0), COALESCE(height, 0),
	name, size, content_type, position, created_at`

func (s *Store) LinkByID(ctx context.Context, id int64) (links.Link, error) {
	row := s.pool.QueryRow(ctx, `SELECT `+linkColumns+` FROM links WHERE id = $1`, id)
	l, err := scanLink(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return links.Link{}, links.ErrNotFound
	}
	if err != nil {
		return links.Link{}, fmt.Errorf("link by id: %w", err)
	}
	return l, nil
}

func (s *Store) CountFiles(ctx context.Context, linkID int64) (int, error) {
	var n int
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM files WHERE link_id = $1`, linkID).Scan(&n); err != nil {
		return 0, fmt.Errorf("count files: %w", err)
	}
	return n, nil
}

func (s *Store) CreateFile(ctx context.Context, f links.File) (links.File, error) {
	row := s.pool.QueryRow(ctx, `
		INSERT INTO files (id, link_id, object_key, thumb_key, width, height, name, size, content_type, position)
		VALUES ($1, $2, $3, NULLIF($4, ''), NULLIF($5, 0), NULLIF($6, 0), $7, $8, $9, $10)
		RETURNING `+fileColumns,
		f.ID, f.LinkID, f.ObjectKey, f.ThumbKey, f.Width, f.Height, f.Name, f.Size, f.ContentType, f.Position)
	created, err := scanFile(row)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == foreignKeyViolation {
		return links.File{}, links.ErrNotFound
	}
	if err != nil {
		return links.File{}, fmt.Errorf("create file: %w", err)
	}
	return created, nil
}

func (s *Store) FileByID(ctx context.Context, linkID int64, id uuid.UUID) (links.File, error) {
	row := s.pool.QueryRow(ctx, `SELECT `+fileColumns+` FROM files WHERE link_id = $1 AND id = $2`, linkID, id)
	f, err := scanFile(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return links.File{}, links.ErrNotFound
	}
	if err != nil {
		return links.File{}, fmt.Errorf("file by id: %w", err)
	}
	return f, nil
}

func (s *Store) DeleteFile(ctx context.Context, linkID int64, id uuid.UUID) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM files WHERE link_id = $1 AND id = $2`, linkID, id)
	if err != nil {
		return fmt.Errorf("delete file: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return links.ErrNotFound
	}
	return nil
}

func scanFile(row pgx.Row) (links.File, error) {
	var f links.File
	err := row.Scan(&f.ID, &f.LinkID, &f.ObjectKey, &f.ThumbKey, &f.Width, &f.Height,
		&f.Name, &f.Size, &f.ContentType, &f.Position, &f.CreatedAt)
	return f, err
}

func (s *Store) FilesByLink(ctx context.Context, linkID int64) ([]links.File, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+fileColumns+` FROM files WHERE link_id = $1 ORDER BY position, created_at`, linkID)
	if err != nil {
		return nil, fmt.Errorf("files by link: %w", err)
	}
	files, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (links.File, error) { return scanFile(row) })
	if err != nil {
		return nil, fmt.Errorf("files by link: %w", err)
	}
	return files, nil
}

func (s *Store) CountDownload(ctx context.Context, linkID int64) (links.Link, error) {
	row := s.pool.QueryRow(ctx, `
		UPDATE links SET download_count = download_count + 1
		WHERE id = $1 AND (max_downloads IS NULL OR download_count < max_downloads)
		RETURNING `+linkColumns, linkID)
	l, err := scanLink(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return links.Link{}, s.whyNotCounted(ctx, linkID)
	}
	if err != nil {
		return links.Link{}, fmt.Errorf("count download: %w", err)
	}
	return l, nil
}

func (s *Store) whyNotCounted(ctx context.Context, linkID int64) error {
	if _, err := s.LinkByID(ctx, linkID); err != nil {
		return err
	}
	return links.ErrDownloadLimit
}
