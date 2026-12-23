package admin

import (
	"bytes"
	"errors"
	"html/template"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/kgh852/link/internal/links"
	"github.com/kgh852/link/web"
)

type pageFrame struct {
	Title string
	User  string
	CSRF  string
	Tab   string
}

type tab struct {
	name     string
	path     string
	title    string
	kind     links.Kind
	template string
}

func linksTab() tab {
	return tab{name: "links", path: "/admin/links", title: "링크", kind: links.KindURL, template: "links.html"}
}

func sharesTab() tab {
	return tab{name: "shares", path: "/admin/shares", title: "파일 공유", kind: links.KindBundle, template: "shares.html"}
}

func tabOf(kind links.Kind) tab {
	if kind == links.KindBundle {
		return sharesTab()
	}
	return linksTab()
}

type row struct {
	links.Summary
	URL    string
	Status status
}

type status struct {
	Label string
	Class string
}

type listView struct {
	pageFrame
	Rows  []row
	Query string
	Path  string
	Next  string
}

type fileView struct {
	links.File
	ThumbURL string
}

type detailView struct {
	pageFrame
	Link   links.Link
	URL    string
	Status status
	Files  []fileView
}

type pages struct {
	tmpl *template.Template
}

func newPages(assets *web.Assets) pages {
	funcs := template.FuncMap{"bytes": web.HumanBytes, "iso": isoTime, "asset": assets.Path, "kind": FileKind}
	return pages{tmpl: template.Must(template.New("").Funcs(funcs).ParseFS(web.FS, "templates/admin/*.html"))}
}

func FileKind(name string) string {
	ext := strings.TrimPrefix(path.Ext(name), ".")
	if ext == "" {
		return "파일"
	}
	return strings.ToUpper(ext) + " 파일"
}

func isoTime(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

func MountPages(r chi.Router, deps Deps) {
	h := handlers{deps}
	p := newPages(web.MustStaticAssets())
	r.Get("/admin", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, sharesTab().path, http.StatusFound)
	})
	for _, t := range []tab{linksTab(), sharesTab()} {
		r.Get(t.path, h.listPage(p, t))
	}
	r.Get("/admin/links/{id}", h.detailPage(p))
	r.Get("/admin/links/{id}/files/{fileID}/thumbnail", h.adminThumbnail)
}

func (h handlers) frame(r *http.Request, title, tabName string) pageFrame {
	user, csrf := h.Session(r.Context())
	return pageFrame{Title: title, User: user, CSRF: csrf, Tab: tabName}
}

func (h handlers) listPage(p pages, t tab) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		filter, err := listFilter(r)
		if err != nil {
			p.message(w, http.StatusBadRequest, "잘못된 요청입니다")
			return
		}
		filter.Kind = t.kind
		result, err := h.Links.ListLinks(r.Context(), filter)
		if err != nil {
			h.pageFail(w, r, p, err)
			return
		}
		view := listView{pageFrame: h.frame(r, t.title, t.name), Query: filter.Query, Path: t.path}
		for _, s := range result.Links {
			view.Rows = append(view.Rows, row{Summary: s, URL: h.BaseURL + "/" + s.Code, Status: h.status(s.Link)})
		}
		if result.Next != 0 {
			view.Next = nextPage(t.path, filter.Query, result.Next)
		}
		p.render(w, http.StatusOK, t.template, view)
	}
}

func nextPage(path, query string, before int64) string {
	q := url.Values{"before": {strconv.FormatInt(before, 10)}}
	if query != "" {
		q.Set("q", query)
	}
	return path + "?" + q.Encode()
}

func (h handlers) detailPage(p pages) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := pathID(r)
		if err != nil {
			p.message(w, http.StatusNotFound, "링크를 찾을 수 없습니다")
			return
		}
		l, files, err := h.Links.LinkDetail(r.Context(), id)
		if err != nil {
			h.pageFail(w, r, p, err)
			return
		}
		view := detailView{pageFrame: h.frame(r, l.Code, tabOf(l.Kind).name), Link: l, URL: h.BaseURL + "/" + l.Code, Status: h.status(l)}
		for _, f := range files {
			fv := fileView{File: f}
			if f.ThumbKey != "" {
				fv.ThumbURL = "/admin/links/" + strconv.FormatInt(l.ID, 10) + "/files/" + f.ID.String() + "/thumbnail"
			}
			view.Files = append(view.Files, fv)
		}
		p.render(w, http.StatusOK, "detail.html", view)
	}
}

func (h handlers) adminThumbnail(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	fileID, err := uuid.Parse(chi.URLParam(r, "fileID"))
	if err != nil {
		h.fail(w, r, links.ErrNotFound)
		return
	}
	_, files, err := h.Links.LinkDetail(r.Context(), id)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	for _, f := range files {
		if f.ID == fileID && f.ThumbKey != "" {
			h.redirectToView(w, r, f.ThumbKey)
			return
		}
	}
	h.fail(w, r, links.ErrNotFound)
}

func (h handlers) redirectToView(w http.ResponseWriter, r *http.Request, key string) {
	target, err := h.Presigner.PresignView(r.Context(), key)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, target, http.StatusFound)
}

func (h handlers) status(l links.Link) status {
	err := l.Downloadable(h.Now())
	switch {
	case errors.Is(err, links.ErrDisabled):
		return status{"비활성", "off"}
	case errors.Is(err, links.ErrExpired):
		return status{"만료", "off"}
	case errors.Is(err, links.ErrDownloadLimit):
		return status{"횟수 소진", "warn"}
	}
	return status{"활성", "on"}
}

func (h handlers) pageFail(w http.ResponseWriter, r *http.Request, p pages, err error) {
	if errors.Is(err, links.ErrNotFound) {
		p.message(w, http.StatusNotFound, "링크를 찾을 수 없습니다")
		return
	}
	h.Logger.ErrorContext(r.Context(), "admin page", "path", r.URL.Path, "error", err)
	p.message(w, http.StatusInternalServerError, "일시적인 오류가 발생했습니다")
}

func (p pages) message(w http.ResponseWriter, code int, text string) {
	p.render(w, code, "message.html", pageFrame{Title: text})
}

func (p pages) render(w http.ResponseWriter, code int, name string, data any) {
	var buf bytes.Buffer
	if err := p.tmpl.ExecuteTemplate(&buf, name, data); err != nil {
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_, _ = buf.WriteTo(w)
}
