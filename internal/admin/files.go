package admin

import (
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/kgh852/link/internal/links"
)

const fileField = "file"

func (h handlers) uploadFile(w http.ResponseWriter, r *http.Request) {
	linkID, err := pathID(r)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, h.MaxUploadBytes)
	part, err := filePart(r)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	defer func() { _ = part.Close() }()
	file, err := h.Files.Add(r.Context(), linkID, links.Upload{Name: part.FileName(), Body: part})
	if err != nil {
		h.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, file)
}

func filePart(r *http.Request) (*multipart.Part, error) {
	reader, err := r.MultipartReader()
	if err != nil {
		return nil, badRequest("body must be multipart/form-data")
	}
	for {
		part, err := reader.NextPart()
		if errors.Is(err, io.EOF) {
			return nil, badRequest(errMissingFile.Error())
		}
		if err != nil {
			return nil, err
		}
		if part.FormName() == fileField {
			return part, nil
		}
		_ = part.Close()
	}
}

func (h handlers) deleteFile(w http.ResponseWriter, r *http.Request) {
	linkID, err := pathID(r)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	fileID, err := uuid.Parse(chi.URLParam(r, "fileID"))
	if err != nil {
		h.fail(w, r, links.ErrNotFound)
		return
	}
	if err := h.Files.Delete(r.Context(), linkID, fileID); err != nil {
		h.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func pathID(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		return 0, links.ErrNotFound
	}
	return id, nil
}
