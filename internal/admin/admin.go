package admin

import (
	"context"
	"log/slog"
	"time"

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
	RemoveObjects(ctx context.Context, files []links.File)
}

type Links interface {
	ListLinks(ctx context.Context, f links.ListFilter) (links.Page, error)
	LinkDetail(ctx context.Context, id int64) (links.Link, []links.File, error)
	CreateURLLink(ctx context.Context, in links.NewURLLink) (links.Link, error)
	UpdateLink(ctx context.Context, id int64, p links.Patch) (links.Link, error)
	DeleteLink(ctx context.Context, id int64) ([]links.File, error)
}

type Deps struct {
	Bundles        Bundles
	Links          Links
	Files          Files
	Logger         *slog.Logger
	BaseURL        string
	MaxUploadBytes int64
	Presigner      Presigner
	Now            func() time.Time
	Session        func(ctx context.Context) (user, csrf string)
}

type Presigner interface {
	PresignView(ctx context.Context, key string) (string, error)
}

type handlers struct {
	Deps
}

func Mount(r chi.Router, deps Deps) {
	h := handlers{deps}
	r.Route("/api/links", func(r chi.Router) {
		r.Get("/", h.listLinks)
		r.Post("/", h.createURLLink)
		r.Get("/{id}", h.linkDetail)
		r.Patch("/{id}", h.updateLink)
		r.Delete("/{id}", h.deleteLink)
	})
	r.Route("/api/bundles", func(r chi.Router) {
		r.Post("/", h.createBundle)
		r.Post("/{id}/files", h.uploadFile)
		r.Delete("/{id}/files/{fileID}", h.deleteFile)
	})
}
