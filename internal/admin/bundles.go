package admin

import (
	"encoding/json"
	"errors"
	"mime"
	"net/http"
	"time"

	"github.com/kgh852/link/internal/links"
)

const maxJSONBody = 64 << 10

type createBundleRequest struct {
	Title        string     `json:"title"`
	Code         string     `json:"code"`
	Password     string     `json:"password"`
	ExpiresAt    *time.Time `json:"expires_at"`
	MaxDownloads *int       `json:"max_downloads"`
}

type bundleResponse struct {
	ID           int64      `json:"id"`
	Code         string     `json:"code"`
	URL          string     `json:"url"`
	Title        string     `json:"title"`
	Locked       bool       `json:"locked"`
	ExpiresAt    *time.Time `json:"expires_at"`
	MaxDownloads *int       `json:"max_downloads"`
	CreatedAt    time.Time  `json:"created_at"`
}

func (h handlers) createBundle(w http.ResponseWriter, r *http.Request) {
	var req createBundleRequest
	if err := decodeJSON(w, r, &req); err != nil {
		h.fail(w, r, err)
		return
	}
	l, err := h.Bundles.CreateBundle(r.Context(), links.NewBundle(req))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, h.bundleResponse(l))
}

func (h handlers) bundleResponse(l links.Link) bundleResponse {
	return bundleResponse{
		ID: l.ID, Code: l.Code, URL: h.BaseURL + "/" + l.Code, Title: l.Title, Locked: l.PasswordHash != "",
		ExpiresAt: l.ExpiresAt, MaxDownloads: l.MaxDownloads, CreatedAt: l.CreatedAt,
	}
}

func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	if mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); mediaType != "application/json" {
		return requestError{status: http.StatusUnsupportedMediaType, message: "Content-Type must be application/json"}
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxJSONBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			return err
		}
		return badRequest("malformed JSON: " + err.Error())
	}
	return nil
}
