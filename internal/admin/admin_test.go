package admin_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/kgh852/link/internal/admin"
	"github.com/kgh852/link/internal/links"
)

type fakeBundles struct {
	got links.NewBundle
	err error
}

func (f *fakeBundles) CreateBundle(_ context.Context, in links.NewBundle) (links.Link, error) {
	f.got = in
	if f.err != nil {
		return links.Link{}, f.err
	}
	return links.Link{ID: 7, Code: "Ab12Cd", Kind: links.KindBundle, Title: in.Title, PasswordHash: "secret-hash",
		ExpiresAt: in.ExpiresAt, MaxDownloads: in.MaxDownloads}, nil
}

type fakeFiles struct {
	linkID  int64
	name    string
	body    []byte
	deleted uuid.UUID
	removed []links.File
	err     error
}

func (f *fakeFiles) Add(_ context.Context, linkID int64, up links.Upload) (links.File, error) {
	f.linkID, f.name = linkID, up.Name
	data, err := io.ReadAll(up.Body)
	if err != nil {
		return links.File{}, err
	}
	f.body = data
	if f.err != nil {
		return links.File{}, f.err
	}
	return links.File{ID: uuid.MustParse("0190a5f4-0000-7000-8000-000000000001"), LinkID: linkID,
		ObjectKey: "bundles/7/x", Name: up.Name, Size: int64(len(data)), ContentType: "image/png"}, nil
}

func (f *fakeFiles) RemoveObjects(_ context.Context, files []links.File) {
	f.removed = append(f.removed, files...)
}

func (f *fakeFiles) Delete(_ context.Context, linkID int64, id uuid.UUID) error {
	f.linkID, f.deleted = linkID, id
	return f.err
}

type fixture struct {
	bundles *fakeBundles
	links   *fakeLinks
	files   *fakeFiles
	logs    *bytes.Buffer
	router  chi.Router
}

func newFixture(maxUpload int64) *fixture {
	return newFixtureWith(maxUpload, func(*admin.Deps) {})
}

func newFixtureWith(maxUpload int64, adjust func(*admin.Deps)) *fixture {
	f := &fixture{bundles: &fakeBundles{}, links: newFakeLinks(), files: &fakeFiles{}, logs: &bytes.Buffer{}, router: chi.NewRouter()}
	deps := admin.Deps{
		Bundles:        f.bundles,
		Links:          f.links,
		Files:          f.files,
		Logger:         slog.New(slog.NewJSONHandler(f.logs, nil)),
		BaseURL:        "https://go.example.com",
		MaxUploadBytes: maxUpload,
		Presigner:      fakeViewPresigner{},
		Now:            func() time.Time { return pageNow },
		Session:        func(context.Context) (string, string) { return "kgh", "csrf-123" },
	}
	adjust(&deps)
	admin.Mount(f.router, deps)
	admin.MountPages(f.router, deps)
	return f
}

func (f *fixture) do(req *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	f.router.ServeHTTP(rec, req)
	return rec
}

func jsonRequest(t *testing.T, body string) *http.Request {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/bundles", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	return req
}

func decode(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("body %q: %v", rec.Body.String(), err)
	}
	return out
}

func TestCreateBundle(t *testing.T) {
	f := newFixture(1 << 20)

	rec := f.do(jsonRequest(t, `{"title":"Trip","code":"trip","password":"pw","expires_at":"2030-01-02T03:04:05Z","max_downloads":3}`))

	if rec.Code != http.StatusCreated {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	want := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	got := f.bundles.got
	if got.Title != "Trip" || got.Code != "trip" || got.Password != "pw" || !got.ExpiresAt.Equal(want) || *got.MaxDownloads != 3 {
		t.Errorf("service got %+v", got)
	}
	body := decode(t, rec)
	if body["id"] != float64(7) || body["code"] != "Ab12Cd" || body["url"] != "https://go.example.com/Ab12Cd" || body["locked"] != true {
		t.Errorf("response %v", body)
	}
	if strings.Contains(rec.Body.String(), "secret-hash") {
		t.Error("password hash in response")
	}
}

func TestCreateBundleRequestErrors(t *testing.T) {
	cases := []struct {
		name        string
		contentType string
		body        string
		serviceErr  error
		want        int
	}{
		{"form post", "application/x-www-form-urlencoded", `title=x`, nil, http.StatusUnsupportedMediaType},
		{"malformed", "application/json", `{"title":`, nil, http.StatusBadRequest},
		{"unknown field", "application/json", `{"title":"x","admin":true}`, nil, http.StatusBadRequest},
		{"bad date", "application/json", `{"title":"x","expires_at":"tomorrow"}`, nil, http.StatusBadRequest},
		{"too big", "application/json", `{"title":"` + strings.Repeat("x", 70<<10) + `"}`, nil, http.StatusRequestEntityTooLarge},
		{"invalid", "application/json", `{"title":""}`, fmt.Errorf("%w: title is required", links.ErrInvalidInput), http.StatusBadRequest},
		{"taken", "application/json", `{"title":"x","code":"a"}`, links.ErrCodeTaken, http.StatusConflict},
		{"broken", "application/json", `{"title":"x"}`, errors.New("pq: connection refused"), http.StatusInternalServerError},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(1 << 20)
			f.bundles.err = tc.serviceErr
			req := jsonRequest(t, tc.body)
			req.Header.Set("Content-Type", tc.contentType)

			rec := f.do(req)

			if rec.Code != tc.want {
				t.Errorf("status = %d, want %d: %s", rec.Code, tc.want, rec.Body)
			}
			if !strings.HasPrefix(rec.Header().Get("Content-Type"), "application/json") || decode(t, rec)["error"] == "" {
				t.Errorf("want a JSON error body, got %q", rec.Body)
			}
			if strings.Contains(rec.Body.String(), "connection refused") {
				t.Error("internal error leaked")
			}
		})
	}
}

func TestCreateBundleShowsValidationMessage(t *testing.T) {
	f := newFixture(1 << 20)
	f.bundles.err = fmt.Errorf("%w: title is required", links.ErrInvalidInput)

	rec := f.do(jsonRequest(t, `{"title":""}`))

	if decode(t, rec)["error"] != "invalid input: title is required" {
		t.Errorf("body %s", rec.Body)
	}
}

func TestInternalErrorsAreLogged(t *testing.T) {
	f := newFixture(1 << 20)
	f.bundles.err = errors.New("pq: connection refused")

	f.do(jsonRequest(t, `{"title":"x"}`))

	if !strings.Contains(f.logs.String(), "connection refused") {
		t.Errorf("cause not logged: %s", f.logs)
	}
}

func multipartRequest(t *testing.T, path, field, filename string, content []byte) *http.Request {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	_ = w.WriteField("note", "ignored")
	part, err := w.CreateFormFile(field, filename)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = part.Write(content)
	_ = w.Close()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, path, &buf)
	req.Header.Set("Content-Type", w.FormDataContentType())
	return req
}

func TestUploadFile(t *testing.T) {
	f := newFixture(1 << 20)

	rec := f.do(multipartRequest(t, "/api/bundles/7/files", "file", "beach.png", []byte("PNGDATA")))

	if rec.Code != http.StatusCreated {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	if f.files.linkID != 7 || f.files.name != "beach.png" || string(f.files.body) != "PNGDATA" {
		t.Errorf("service got link %d name %q body %q", f.files.linkID, f.files.name, f.files.body)
	}
	body := decode(t, rec)
	if body["name"] != "beach.png" || body["size"] != float64(7) || body["id"] == "" {
		t.Errorf("response %v", body)
	}
	if strings.Contains(rec.Body.String(), "bundles/7/x") {
		t.Error("object key in response")
	}
}

func TestUploadFileErrors(t *testing.T) {
	cases := []struct {
		name       string
		req        func(t *testing.T) *http.Request
		serviceErr error
		want       int
	}{
		{"bad id", func(t *testing.T) *http.Request {
			return multipartRequest(t, "/api/bundles/abc/files", "file", "a", []byte("x"))
		}, nil, http.StatusNotFound},
		{"not multipart", func(t *testing.T) *http.Request {
			req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/bundles/7/files", strings.NewReader(`{}`))
			req.Header.Set("Content-Type", "application/json")
			return req
		}, nil, http.StatusBadRequest},
		{"no file field", func(t *testing.T) *http.Request {
			return multipartRequest(t, "/api/bundles/7/files", "other", "a", []byte("x"))
		}, nil, http.StatusBadRequest},
		{"body over limit", func(t *testing.T) *http.Request {
			return multipartRequest(t, "/api/bundles/7/files", "file", "a", make([]byte, 2<<20))
		}, nil, http.StatusRequestEntityTooLarge},
		{"file over limit", func(t *testing.T) *http.Request {
			return multipartRequest(t, "/api/bundles/7/files", "file", "a", []byte("x"))
		}, links.ErrFileTooLarge, http.StatusRequestEntityTooLarge},
		{"full", func(t *testing.T) *http.Request {
			return multipartRequest(t, "/api/bundles/7/files", "file", "a", []byte("x"))
		}, links.ErrBundleFull, http.StatusConflict},
		{"unknown bundle", func(t *testing.T) *http.Request {
			return multipartRequest(t, "/api/bundles/7/files", "file", "a", []byte("x"))
		}, links.ErrNotFound, http.StatusNotFound},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(1 << 20)
			f.files.err = tc.serviceErr
			if rec := f.do(tc.req(t)); rec.Code != tc.want {
				t.Errorf("status = %d, want %d: %s", rec.Code, tc.want, rec.Body)
			}
		})
	}
}

func TestUploadOverLimitIsRejectedBeforeReadingEverything(t *testing.T) {
	f := newFixture(1 << 20)

	f.do(multipartRequest(t, "/api/bundles/7/files", "file", "a", make([]byte, 8<<20)))

	if len(f.files.body) > 1<<20 {
		t.Errorf("service read %d bytes past a 1 MiB limit", len(f.files.body))
	}
}

func TestDeleteFile(t *testing.T) {
	f := newFixture(1 << 20)
	id := uuid.New()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodDelete, "/api/bundles/7/files/"+id.String(), nil)

	rec := f.do(req)

	if rec.Code != http.StatusNoContent || f.files.linkID != 7 || f.files.deleted != id {
		t.Errorf("status %d link %d deleted %s", rec.Code, f.files.linkID, f.files.deleted)
	}
}

func TestDeleteFileErrors(t *testing.T) {
	cases := map[string]struct {
		path string
		err  error
		want int
	}{
		"bad file id": {"/api/bundles/7/files/nope", nil, http.StatusNotFound},
		"unknown":     {"/api/bundles/7/files/" + uuid.NewString(), links.ErrNotFound, http.StatusNotFound},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFixture(1 << 20)
			f.files.err = tc.err
			req := httptest.NewRequestWithContext(t.Context(), http.MethodDelete, tc.path, nil)
			if rec := f.do(req); rec.Code != tc.want {
				t.Errorf("status = %d, want %d", rec.Code, tc.want)
			}
		})
	}
}
