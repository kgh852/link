package web

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"net/http"
	"strings"
)

const (
	staticPrefix  = "/static/"
	versionLength = 12
	cacheForever  = "public, max-age=31536000, immutable"
)

type Assets struct {
	files    fs.FS
	versions map[string]string
}

func StaticAssets() (*Assets, error) {
	static, err := fs.Sub(FS, "static")
	if err != nil {
		return nil, fmt.Errorf("static assets: %w", err)
	}
	return NewAssets(static)
}

func NewAssets(files fs.FS) (*Assets, error) {
	a := &Assets{files: files, versions: map[string]string{}}
	err := fs.WalkDir(files, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := fs.ReadFile(files, name)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(data)
		a.versions[name] = hex.EncodeToString(sum[:])[:versionLength]
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("hash assets: %w", err)
	}
	return a, nil
}

func (a *Assets) Path(name string) string {
	return staticPrefix + name + "?v=" + a.versions[name]
}

func (a *Assets) Handler() http.Handler {
	files := http.StripPrefix(staticPrefix, http.FileServerFS(a.files))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, staticPrefix)
		version, known := a.versions[name]
		if known && r.URL.Query().Get("v") == version {
			w.Header().Set("Cache-Control", cacheForever)
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		files.ServeHTTP(w, r)
	})
}

func MustStaticAssets() *Assets {
	a, err := StaticAssets()
	if err != nil {
		panic(err)
	}
	return a
}
