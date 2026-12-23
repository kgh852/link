package public

import (
	"bytes"
	"fmt"
	"html/template"
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/kgh852/link/internal/links"
	"github.com/kgh852/link/web"
)

type pages struct {
	tmpl *template.Template
}

func newPages() pages {
	funcs := template.FuncMap{"bytes": humanBytes}
	return pages{tmpl: template.Must(template.New("").Funcs(funcs).ParseFS(web.FS, "templates/*.html"))}
}

type galleryView struct {
	Link          links.Link
	Files         []links.File
	DownloadsLeft int
}

func (p pages) gallery(w http.ResponseWriter, g links.Gallery) {
	view := galleryView{Link: g.Link, Files: g.Files}
	if g.Link.MaxDownloads != nil {
		view.DownloadsLeft = *g.Link.MaxDownloads - g.Link.DownloadCount
	}
	p.render(w, http.StatusOK, "gallery.html", view)
}

func (p pages) locked(w http.ResponseWriter, status int, code string, wrong bool) {
	p.render(w, status, "locked.html", struct {
		Code  string
		Wrong bool
	}{code, wrong})
}

func (p pages) notFound(w http.ResponseWriter) {
	p.message(w, http.StatusNotFound, "링크를 찾을 수 없습니다", "주소가 맞는지 확인해 주세요.")
}

func (p pages) gone(w http.ResponseWriter) {
	p.message(w, http.StatusGone, "더 이상 열 수 없습니다", "만료되었거나 비활성화되었거나 다운로드 횟수를 다 쓴 링크입니다.")
}

func (p pages) tooMany(w http.ResponseWriter, retry time.Duration) {
	seconds := int(math.Ceil(retry.Seconds()))
	w.Header().Set("Retry-After", strconv.Itoa(seconds))
	p.message(w, http.StatusTooManyRequests, "요청이 너무 많습니다", fmt.Sprintf("%d초 뒤에 다시 시도해 주세요.", seconds))
}

func (p pages) message(w http.ResponseWriter, status int, title, text string) {
	p.render(w, status, "message.html", struct{ Title, Text string }{title, text})
}

func (p pages) render(w http.ResponseWriter, status int, name string, data any) {
	var buf bytes.Buffer
	if err := p.tmpl.ExecuteTemplate(&buf, name, data); err != nil {
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = buf.WriteTo(w)
}

func humanBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	value, suffix := float64(n)/unit, "KiB"
	for _, next := range []string{"MiB", "GiB"} {
		if value < unit {
			break
		}
		value, suffix = value/unit, next
	}
	return fmt.Sprintf("%.1f %s", value, suffix)
}
