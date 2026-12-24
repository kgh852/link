package public

import (
	"context"
	"log/slog"
	"net/http"
	"net/netip"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/kgh852/link/internal/links"
	"github.com/kgh852/link/internal/metrics"
	"github.com/kgh852/link/web"
)

const robots = "User-agent: *\nDisallow: /\n"

type Resolver interface {
	Resolve(ctx context.Context, code string) (links.Link, error)
}

type Sharing interface {
	Open(ctx context.Context, l links.Link, unlocked bool) (links.Gallery, error)
	Download(ctx context.Context, l links.Link, fileID uuid.UUID, unlocked bool) (string, error)
	Thumbnail(ctx context.Context, l links.Link, fileID uuid.UUID, unlocked bool) (string, error)
	View(ctx context.Context, l links.Link, fileID uuid.UUID, unlocked bool) (string, error)
	Unlock(ctx context.Context, code, password string) (links.Link, error)
	Zip(ctx context.Context, l links.Link, unlocked bool) (links.Archive, error)
}

type Deps struct {
	Links        Resolver
	Sharing      Sharing
	Metrics      *metrics.Metrics
	Logger       *slog.Logger
	Now          func() time.Time
	HomeURL      string
	UnlockSecret []byte
	Limiter      Limiter
	ClientIP     func(*http.Request) netip.Addr
	PageRate     Rate
}

type handlers struct {
	Deps
	pages   pages
	cookies unlockCookies
}

func Mount(r chi.Router, deps Deps) {
	assets := web.MustStaticAssets()
	h := handlers{
		Deps:    deps,
		pages:   newPages(assets),
		cookies: unlockCookies{secret: deps.UnlockSecret, now: deps.Now},
	}
	r.Get("/", h.home)
	r.Get("/robots.txt", h.robots)
	r.Handle("/static/*", assets.Handler())
	pages, thumbs, unlock := h.limit(pageRule(deps.PageRate)), h.limit(thumbnailRule(deps.PageRate)), h.limit(unlockRule)
	r.With(pages).Get("/{code}", h.open)
	r.With(unlock).Post("/{code}/unlock", h.unlock)
	r.With(pages).Get("/{code}/f/{fileID}", h.download)
	r.With(thumbs).Get("/{code}/t/{fileID}", h.thumbnail)
	r.With(thumbs).Get("/{code}/i/{fileID}", h.view)
	r.With(pages).Get("/{code}/zip", h.zip)
}

func (h handlers) home(w http.ResponseWriter, r *http.Request) {
	if h.HomeURL == "" {
		h.pages.notFound(w)
		return
	}
	http.Redirect(w, r, h.HomeURL, http.StatusFound)
}

func (h handlers) robots(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write([]byte(robots))
}

func (h handlers) open(w http.ResponseWriter, r *http.Request) {
	l, err := h.Links.Resolve(r.Context(), chi.URLParam(r, "code"))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if l.Kind == links.KindBundle {
		h.gallery(w, r, l)
		return
	}
	if err := l.Viewable(h.Now()); err != nil {
		h.fail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, l.TargetURL, http.StatusFound)
	h.Metrics.Redirect(string(l.Kind))
}
