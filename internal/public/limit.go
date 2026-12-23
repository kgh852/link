package public

import (
	"context"
	"net/http"
	"net/netip"
	"time"

	"github.com/kgh852/link/internal/ratelimit"

	"github.com/kgh852/link/web"
)

const (
	thumbnailsPerPage = 10
	unlockAttempts    = 5
)

var unlockRule = ratelimit.Rule{Scope: "unlock", Count: unlockAttempts, Per: time.Minute}

type Limiter interface {
	Allow(ctx context.Context, rule ratelimit.Rule, ip netip.Addr) (bool, time.Duration)
}

type Rate struct {
	Count int
	Per   time.Duration
}

func pageRule(r Rate) ratelimit.Rule {
	return ratelimit.Rule{Scope: "page", Count: r.Count, Per: r.Per}
}

func thumbnailRule(r Rate) ratelimit.Rule {
	return ratelimit.Rule{Scope: "thumbnail", Count: r.Count * thumbnailsPerPage, Per: r.Per}
}

func (h handlers) limit(rule ratelimit.Rule) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			allowed, retry := h.Limiter.Allow(r.Context(), rule, h.ClientIP(r))
			if !allowed {
				h.Metrics.RateLimited(rule.Scope)
				h.pages.tooMany(w, retry)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

func PageLimit(deps Deps) func(http.Handler) http.Handler {
	h := handlers{Deps: deps, pages: newPages(web.MustStaticAssets())}
	return h.limit(pageRule(deps.PageRate))
}
