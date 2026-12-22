package admin

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/kgh852/link/internal/links"
)

var errMissingFile = errors.New("multipart field \"file\" is required")

type requestError struct {
	status  int
	message string
}

func (e requestError) Error() string { return e.message }

func badRequest(message string) error {
	return requestError{status: http.StatusBadRequest, message: message}
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func (h handlers) fail(w http.ResponseWriter, r *http.Request, err error) {
	status, message := classify(err)
	if status == http.StatusInternalServerError {
		h.Logger.ErrorContext(r.Context(), "admin request", "path", r.URL.Path, "error", err)
	}
	writeJSON(w, status, map[string]string{"error": message})
}

func classify(err error) (int, string) {
	var reqErr requestError
	var tooBig *http.MaxBytesError
	switch {
	case errors.As(err, &reqErr):
		return reqErr.status, reqErr.message
	case errors.As(err, &tooBig), errors.Is(err, links.ErrFileTooLarge):
		return http.StatusRequestEntityTooLarge, "request body is larger than the limit"
	case errors.Is(err, links.ErrInvalidInput):
		return http.StatusBadRequest, err.Error()
	case errors.Is(err, links.ErrNotFound):
		return http.StatusNotFound, "not found"
	case errors.Is(err, links.ErrCodeTaken), errors.Is(err, links.ErrBundleFull):
		return http.StatusConflict, err.Error()
	default:
		return http.StatusInternalServerError, http.StatusText(http.StatusInternalServerError)
	}
}
