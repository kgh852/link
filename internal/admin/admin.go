package admin

import (
	"context"
	"log/slog"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/kgh852/link/internal/links"
)

type Bundles interface {
	CreateBundle(ctx context.Context, in links.NewBundle) (links.Link, error)
}

type Files interface {
	Add(ctx context.Context, linkID int64, up links.Upload) (links.File, error)
	Delete(ctx context.Context, linkID int64, id uuid.UUID) error
}

type Deps struct {
	Bundles        Bundles
	Files          Files
	Logger         *slog.Logger
	BaseURL        string
	MaxUploadBytes int64
}

type handlers struct {
	Deps
}

func Mount(r chi.Router, deps Deps) {
	h := handlers{deps}
	r.Route("/api/bundles", func(r chi.Router) {
		r.Post("/", h.createBundle)
		r.Post("/{id}/files", h.uploadFile)
		r.Delete("/{id}/files/{fileID}", h.deleteFile)
	})
}
