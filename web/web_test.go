package web_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/kgh852/link/web"
)

func TestHumanBytes(t *testing.T) {
	cases := map[int64]string{0: "0 B", 1023: "1023 B", 1024: "1.0 KiB", 1 << 20: "1.0 MiB", 3 << 20: "3.0 MiB", 5 << 30: "5.0 GiB", 3000 << 30: "3000.0 GiB"}
	for n, want := range cases {
		if got := web.HumanBytes(n); got != want {
			t.Errorf("%d: %q, want %q", n, got, want)
		}
	}
}

func TestAssetPathsChangeWithContent(t *testing.T) {
	v1, _ := web.NewAssets(fstest.MapFS{"site.css": {Data: []byte("a{}")}})
	v2, _ := web.NewAssets(fstest.MapFS{"site.css": {Data: []byte("b{}")}})

	p1, p2 := v1.Path("site.css"), v2.Path("site.css")

	if !strings.HasPrefix(p1, "/static/site.css?v=") || p1 == p2 {
		t.Errorf("paths %q and %q, want versioned and different", p1, p2)
	}
	if again, _ := web.NewAssets(fstest.MapFS{"site.css": {Data: []byte("a{}")}}); again.Path("site.css") != p1 {
		t.Error("same content, different version")
	}
}

func TestVersionedAssetsAreCachedForever(t *testing.T) {
	assets, _ := web.NewAssets(fstest.MapFS{"site.css": {Data: []byte("a{}")}})
	cases := map[string]string{
		assets.Path("site.css"):     "public, max-age=31536000, immutable",
		"/static/site.css":          "no-cache",
		"/static/site.css?v=stale1": "no-cache",
	}
	for target, want := range cases {
		rec := httptest.NewRecorder()
		assets.Handler().ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, target, nil))
		if rec.Code != http.StatusOK || rec.Body.String() != "a{}" || rec.Header().Get("Cache-Control") != want {
			t.Errorf("%s: %d %q cache %q, want %q", target, rec.Code, rec.Body.String(), rec.Header().Get("Cache-Control"), want)
		}
	}
}

func TestEmbeddedAssetsAreVersioned(t *testing.T) {
	assets, err := web.StaticAssets()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"site.css", "admin.js"} {
		if !strings.Contains(assets.Path(name), "?v=") {
			t.Errorf("%s not versioned", name)
		}
	}
}
