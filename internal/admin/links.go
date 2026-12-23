package admin

import (
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"

	"github.com/kgh852/link/internal/links"
)

type linkResponse struct {
	ID            int64          `json:"id"`
	Code          string         `json:"code"`
	URL           string         `json:"url"`
	Kind          links.Kind     `json:"kind"`
	Title         string         `json:"title"`
	TargetURL     string         `json:"target_url,omitempty"`
	Locked        bool           `json:"locked"`
	ExpiresAt     *time.Time     `json:"expires_at"`
	MaxDownloads  *int           `json:"max_downloads"`
	DownloadCount int            `json:"download_count"`
	Disabled      bool           `json:"disabled"`
	CreatedAt     time.Time      `json:"created_at"`
	UpdatedAt     time.Time      `json:"updated_at"`
	FileCount     *int           `json:"file_count,omitempty"`
	TotalSize     *int64         `json:"total_size,omitempty"`
	Files         []fileResponse `json:"files,omitempty"`
}

type fileResponse struct {
	ID          uuid.UUID `json:"id"`
	Name        string    `json:"name"`
	Size        int64     `json:"size"`
	ContentType string    `json:"content_type"`
	Thumbnail   bool      `json:"thumbnail"`
	Width       int       `json:"width,omitempty"`
	Height      int       `json:"height,omitempty"`
	Position    int       `json:"position"`
	CreatedAt   time.Time `json:"created_at"`
}

type listResponse struct {
	Links []linkResponse `json:"links"`
	Next  *string        `json:"next"`
}

type createURLRequest struct {
	TargetURL string     `json:"target_url"`
	Code      string     `json:"code"`
	ExpiresAt *time.Time `json:"expires_at"`
}

func (h handlers) linkResponse(l links.Link) linkResponse {
	return linkResponse{
		ID: l.ID, Code: l.Code, URL: h.BaseURL + "/" + l.Code, Kind: l.Kind, Title: l.Title, TargetURL: l.TargetURL,
		Locked: l.PasswordHash != "", ExpiresAt: l.ExpiresAt, MaxDownloads: l.MaxDownloads,
		DownloadCount: l.DownloadCount, Disabled: l.Disabled, CreatedAt: l.CreatedAt, UpdatedAt: l.UpdatedAt,
	}
}

func toFileResponse(f links.File) fileResponse {
	return fileResponse{
		ID: f.ID, Name: f.Name, Size: f.Size, ContentType: f.ContentType, Thumbnail: f.ThumbKey != "",
		Width: f.Width, Height: f.Height, Position: f.Position, CreatedAt: f.CreatedAt,
	}
}

func (h handlers) listLinks(w http.ResponseWriter, r *http.Request) {
	filter, err := listFilter(r)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	page, err := h.Links.ListLinks(r.Context(), filter)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	out := listResponse{Links: make([]linkResponse, 0, len(page.Links))}
	for _, s := range page.Links {
		item := h.linkResponse(s.Link)
		item.FileCount, item.TotalSize = &s.FileCount, &s.TotalSize
		out.Links = append(out.Links, item)
	}
	if page.Next != 0 {
		next := strconv.FormatInt(page.Next, 10)
		out.Next = &next
	}
	writeJSON(w, http.StatusOK, out)
}

func listFilter(r *http.Request) (links.ListFilter, error) {
	q := r.URL.Query()
	before, err := optionalInt(q.Get("before"))
	if err != nil {
		return links.ListFilter{}, badRequest("before must be a link id")
	}
	limit, err := optionalInt(q.Get("limit"))
	if err != nil {
		return links.ListFilter{}, badRequest("limit must be a number")
	}
	return links.ListFilter{Query: q.Get("q"), Kind: links.Kind(q.Get("kind")), Before: before, Limit: int(limit)}, nil
}

func optionalInt(s string) (int64, error) {
	if s == "" {
		return 0, nil
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n < 0 {
		return 0, errors.New("not a non-negative integer")
	}
	return n, nil
}

func (h handlers) linkDetail(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	l, files, err := h.Links.LinkDetail(r.Context(), id)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	out := h.linkResponse(l)
	for _, f := range files {
		out.Files = append(out.Files, toFileResponse(f))
	}
	writeJSON(w, http.StatusOK, out)
}

func (h handlers) createURLLink(w http.ResponseWriter, r *http.Request) {
	var req createURLRequest
	if err := decodeJSON(w, r, &req); err != nil {
		h.fail(w, r, err)
		return
	}
	l, err := h.Links.CreateURLLink(r.Context(), links.NewURLLink(req))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, h.linkResponse(l))
}

func (h handlers) updateLink(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	patch, err := decodePatch(w, r)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	l, err := h.Links.UpdateLink(r.Context(), id, patch)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, h.linkResponse(l))
}

func (h handlers) deleteLink(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	files, err := h.Links.DeleteLink(r.Context(), id)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	h.Files.RemoveObjects(r.Context(), files)
	w.WriteHeader(http.StatusNoContent)
}

func decodePatch(w http.ResponseWriter, r *http.Request) (links.Patch, error) {
	if mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); mediaType != "application/json" {
		return links.Patch{}, requestError{status: http.StatusUnsupportedMediaType, message: "Content-Type must be application/json"}
	}
	var fields map[string]json.RawMessage
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxJSONBody)).Decode(&fields); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			return links.Patch{}, err
		}
		return links.Patch{}, badRequest("body must be a JSON object")
	}
	var p links.Patch
	for name, raw := range fields {
		if err := setField(&p, name, raw); err != nil {
			return links.Patch{}, err
		}
	}
	return p, nil
}

func setField(p *links.Patch, name string, raw json.RawMessage) error {
	var err error
	switch name {
	case "title":
		p.Title, err = required[string](raw)
	case "disabled":
		p.Disabled, err = required[bool](raw)
	case "target_url":
		p.TargetURL, err = required[string](raw)
	case "expires_at":
		p.ExpiresAt, err = nullable[time.Time](raw)
	case "max_downloads":
		p.MaxDownloads, err = nullable[int](raw)
	case "password":
		var pw links.Field[*string]
		pw, err = nullable[string](raw)
		p.Password = links.Set("")
		if pw.Value != nil {
			p.Password = links.Set(*pw.Value)
		}
	default:
		return badRequest(fmt.Sprintf("unknown field %q", name))
	}
	if err != nil {
		return badRequest(fmt.Sprintf("field %q: %v", name, err))
	}
	return nil
}

func required[T any](raw json.RawMessage) (links.Field[T], error) {
	if string(raw) == "null" {
		return links.Field[T]{}, errors.New("cannot be null")
	}
	var v T
	if err := json.Unmarshal(raw, &v); err != nil {
		return links.Field[T]{}, err
	}
	return links.Set(v), nil
}

func nullable[T any](raw json.RawMessage) (links.Field[*T], error) {
	if string(raw) == "null" {
		return links.Set[*T](nil), nil
	}
	var v T
	if err := json.Unmarshal(raw, &v); err != nil {
		return links.Field[*T]{}, err
	}
	return links.Set(&v), nil
}
