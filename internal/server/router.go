package server

import (
	"encoding/json"
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"github.com/kgh852/link/internal/metrics"
)

type Options struct {
	Logger       *slog.Logger
	Metrics      *metrics.Metrics
	Readiness    *Readiness
	Version      string
	ImageOrigins []string
	HSTS         bool
}

func NewRouter(opts Options) chi.Router {
	r := chi.NewRouter()
	r.Use(
		middleware.RequestID,
		observe(opts.Logger, opts.Metrics),
		recoverPanics(opts.Logger),
		securityHeaders(contentSecurityPolicy(opts.ImageOrigins), opts.HSTS),
	)
	r.Get("/healthz", healthz(opts.Version))
	r.Get("/readyz", readyz(opts.Readiness, opts.Logger))
	return r
}

func healthz(version string) http.HandlerFunc {
	body, _ := json.Marshal(map[string]string{"status": "ok", "version": version})
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
	}
}

func readyz(readiness *Readiness, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := readiness.Ready(r.Context()); err != nil {
			logger.WarnContext(r.Context(), "not ready", "error", err)
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte("ok"))
	}
}
