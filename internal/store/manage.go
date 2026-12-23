package store

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/kgh852/link/internal/links"
)

var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

func (s *Store) ListLinks(ctx context.Context, f links.ListFilter) ([]links.Summary, error) {
	pattern := ""
	if f.Query != "" {
		pattern = "%" + likeEscaper.Replace(f.Query) + "%"
	}
	rows, err := s.pool.Query(ctx, `
		SELECT `+linkColumns+`, totals.n, totals.bytes
		FROM links
		LEFT JOIN LATERAL (
			SELECT count(*) AS n, COALESCE(sum(size), 0) AS bytes FROM files WHERE files.link_id = links.id
		) totals ON true
		WHERE ($1 = '' OR code ILIKE $1 OR title ILIKE $1 OR target_url ILIKE $1)
		  AND ($2 = '' OR kind = $2)
		  AND ($3 = 0 OR id < $3)
		ORDER BY id DESC
		LIMIT $4`,
		pattern, string(f.Kind), f.Before, f.Limit)
	if err != nil {
		return nil, fmt.Errorf("list links: %w", err)
	}
	items, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (links.Summary, error) {
		var it links.Summary
		l := &it.Link
		err := row.Scan(&l.ID, &l.Code, &l.Kind, &l.TargetURL, &l.Title, &l.PasswordHash,
			&l.ExpiresAt, &l.MaxDownloads, &l.DownloadCount, &l.Disabled, &l.CreatedAt, &l.UpdatedAt,
			&it.FileCount, &it.TotalSize)
		return it, err
	})
	if err != nil {
		return nil, fmt.Errorf("list links: %w", err)
	}
	return items, nil
}

func (s *Store) UpdateLink(ctx context.Context, id int64, c links.Change) (links.Link, error) {
	row := s.pool.QueryRow(ctx, `
		UPDATE links SET
			title         = CASE WHEN $2  THEN $3 ELSE title END,
			expires_at    = CASE WHEN $4  THEN $5 ELSE expires_at END,
			disabled      = CASE WHEN $6  THEN $7 ELSE disabled END,
			password_hash = CASE WHEN $8  THEN NULLIF($9, '') ELSE password_hash END,
			max_downloads = CASE WHEN $10 THEN $11 ELSE max_downloads END,
			target_url    = CASE WHEN $12 THEN $13 ELSE target_url END,
			updated_at    = now()
		WHERE id = $1
		RETURNING `+linkColumns,
		id,
		c.Title.Present, c.Title.Value,
		c.ExpiresAt.Present, c.ExpiresAt.Value,
		c.Disabled.Present, c.Disabled.Value,
		c.PasswordHash.Present, c.PasswordHash.Value,
		c.MaxDownloads.Present, c.MaxDownloads.Value,
		c.TargetURL.Present, c.TargetURL.Value)
	l, err := scanLink(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return links.Link{}, links.ErrNotFound
	}
	if err != nil {
		return links.Link{}, fmt.Errorf("update link: %w", err)
	}
	return l, nil
}

func (s *Store) DeleteLink(ctx context.Context, id int64) (links.Link, []links.File, error) {
	var gone links.Link
	var files []links.File
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT `+fileColumns+` FROM files WHERE link_id = $1 ORDER BY position, created_at FOR UPDATE`, id)
		if err != nil {
			return err
		}
		files, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (links.File, error) { return scanFile(row) })
		if err != nil {
			return err
		}
		gone, err = scanLink(tx.QueryRow(ctx, `DELETE FROM links WHERE id = $1 RETURNING `+linkColumns, id))
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return links.Link{}, nil, links.ErrNotFound
	}
	if err != nil {
		return links.Link{}, nil, fmt.Errorf("delete link: %w", err)
	}
	return gone, files, nil
}
