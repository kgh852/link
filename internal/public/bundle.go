package public

import (
	"context"
	"errors"
	"mime"
	"net/http"
	"net/url"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/kgh852/link/internal/links"
)

const maxUnlockForm = 4 << 10

func (h handlers) gallery(w http.ResponseWriter, r *http.Request, l links.Link) {
	g, err := h.Sharing.Open(r.Context(), l, h.cookies.valid(r, l))
	if errors.Is(err, links.ErrLocked) {
		h.pages.locked(w, http.StatusOK, l.Code, false)
		return
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	h.pages.gallery(w, g)
	h.Metrics.Redirect(string(links.KindBundle))
}

func (h handlers) unlock(w http.ResponseWriter, r *http.Request) {
	code := chi.URLParam(r, "code")
	r.Body = http.MaxBytesReader(w, r.Body, maxUnlockForm)
	if err := r.ParseForm(); err != nil {
		h.badForm(w, err)
		return
	}
	l, err := h.Sharing.Unlock(r.Context(), code, r.PostFormValue("password"))
	if errors.Is(err, links.ErrWrongPassword) {
		h.pages.locked(w, http.StatusForbidden, code, true)
		return
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	h.cookies.issue(w, l)
	http.Redirect(w, r, bundlePath(l), http.StatusSeeOther)
}

func (h handlers) badForm(w http.ResponseWriter, err error) {
	var tooBig *http.MaxBytesError
	if errors.As(err, &tooBig) {
		h.pages.message(w, http.StatusRequestEntityTooLarge, "요청이 너무 큽니다", "비밀번호를 다시 입력해 주세요.")
		return
	}
	h.pages.message(w, http.StatusBadRequest, "잘못된 요청입니다", "비밀번호를 다시 입력해 주세요.")
}

func (h handlers) download(w http.ResponseWriter, r *http.Request) {
	code := chi.URLParam(r, "code")
	fileID, err := uuid.Parse(chi.URLParam(r, "fileID"))
	if err != nil {
		h.pages.notFound(w)
		return
	}
	l, err := h.Links.Resolve(r.Context(), code)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	url, err := h.Sharing.Download(r.Context(), l, fileID, h.cookies.valid(r, l))
	if errors.Is(err, links.ErrLocked) {
		http.Redirect(w, r, bundlePath(l), http.StatusSeeOther)
		return
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, url, http.StatusFound)
	h.Metrics.Download("file")
}

func bundlePath(l links.Link) string {
	return "/" + url.PathEscape(l.Code)
}

type imageURL func(ctx context.Context, l links.Link, fileID uuid.UUID, unlocked bool) (string, error)

func (h handlers) thumbnail(w http.ResponseWriter, r *http.Request) {
	h.redirectToImage(w, r, h.Sharing.Thumbnail, func(http.ResponseWriter, links.Link) { h.pages.notFound(w) })
}

func (h handlers) view(w http.ResponseWriter, r *http.Request) {
	h.redirectToImage(w, r, h.Sharing.View, func(w http.ResponseWriter, l links.Link) {
		http.Redirect(w, r, bundlePath(l), http.StatusSeeOther)
	})
}

func (h handlers) redirectToImage(w http.ResponseWriter, r *http.Request, image imageURL, locked func(http.ResponseWriter, links.Link)) {
	fileID, err := uuid.Parse(chi.URLParam(r, "fileID"))
	if err != nil {
		h.pages.notFound(w)
		return
	}
	l, err := h.Links.Resolve(r.Context(), chi.URLParam(r, "code"))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	url, err := image(r.Context(), l, fileID, h.cookies.valid(r, l))
	if errors.Is(err, links.ErrLocked) {
		locked(w, l)
		return
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, url, http.StatusFound)
}

func (h handlers) zip(w http.ResponseWriter, r *http.Request) {
	l, err := h.Links.Resolve(r.Context(), chi.URLParam(r, "code"))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	archive, err := h.Sharing.Zip(r.Context(), l, h.cookies.valid(r, l))
	if errors.Is(err, links.ErrLocked) {
		http.Redirect(w, r, bundlePath(l), http.StatusSeeOther)
		return
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": archive.Name}))
	w.Header().Set("Cache-Control", "no-store")
	h.Metrics.Download("zip")
	if err := archive.Write(r.Context(), w); err != nil {
		h.abortZip(r, err)
	}
}

func (h handlers) abortZip(r *http.Request, err error) {
	if r.Context().Err() == nil {
		h.Metrics.DependencyError("s3")
		h.Logger.Warn("zip download aborted", "error", err)
	}
	panic(http.ErrAbortHandler)
}

func (h handlers) fail(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, links.ErrNotFound):
		h.pages.notFound(w)
	case errors.Is(err, links.ErrGone):
		h.pages.gone(w)
	default:
		h.Logger.ErrorContext(r.Context(), "public request", "path", r.URL.Path, "error", err)
		h.pages.message(w, http.StatusInternalServerError, "문제가 생겼습니다", "잠시 후 다시 시도해 주세요.")
	}
}
