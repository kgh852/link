package public

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/kgh852/link/internal/links"
	"github.com/kgh852/link/internal/metrics"
)

const robots = "User-agent: *\nDisallow: /\n"

type Resolver interface {
	Resolve(ctx context.Context, code string) (links.Link, error)
}

type Deps struct {
	Links   Resolver
	Metrics *metrics.Metrics
	Logger  *slog.Logger
	Now     func() time.Time
	HomeURL string
}

type handlers struct {
	Deps
}

func Mount(r chi.Router, deps Deps) {
	h := handlers{deps}
	r.Get("/", h.home)
	r.Get("/robots.txt", h.robots)
	r.Get("/{code}", h.open)
}

func (h handlers) home(w http.ResponseWriter, r *http.Request) {
	if h.HomeURL == "" {
		http.NotFound(w, r)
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
	if err == nil {
		err = l.Viewable(h.Now())
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	switch l.Kind {
	case links.KindURL:
		h.redirect(w, r, l)
	default:
		http.NotFound(w, r)
	}
}

func (h handlers) redirect(w http.ResponseWriter, r *http.Request, l links.Link) {
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, l.TargetURL, http.StatusFound)
	h.Metrics.Redirect(string(l.Kind))
}

func (h handlers) fail(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, links.ErrNotFound):
		http.NotFound(w, r)
	case errors.Is(err, links.ErrGone):
		http.Error(w, "This link is no longer available.", http.StatusGone)
	default:
		h.Logger.ErrorContext(r.Context(), "resolve link", "error", err)
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
	}
}
