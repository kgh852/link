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
	writeJSON(w, http.StatusCreated, h.linkResponse(l))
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
