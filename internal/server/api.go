package server

// The agents' HTTP API: each route is one of pages.Ops, and does exactly what the MCP tool
// of the same name does, with the same input and answer.

import (
	"context"
	"errors"
	"io"
	"mime"
	"net/http"
	"strconv"

	"github.com/hitokoma-dev/hitokoma/internal/pages"
)

// maxBody caps a request's JSON: a page's source (256 KB), its data shape and its sample
// (1 MB each), with room for JSON's own escaping.
const maxBody = 4 << 20

// agent guards a route with the hub's key, looked up on every request, so a replaced key
// stops working at once. A session cookie is never a key.
func (s *server) agent(next http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := pages.BearerKey(r.Header.Get("Authorization"))
		if key == "" {
			w.Header().Set("WWW-Authenticate", `Bearer realm="hitokoma"`)
			writeError(w, http.StatusUnauthorized, "send the hub's key as an Authorization: Bearer header. "+
				"On the hub's machine it's in the data folder, as the file named key; "+
				"for a new one (the old one stops working), run: hitokoma key")
			return
		}
		ok, err := s.Pages.Store.KeyValid(r.Context(), key)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		if !ok {
			w.Header().Set("WWW-Authenticate", `Bearer realm="hitokoma", error="invalid_token"`)
			writeError(w, http.StatusUnauthorized, "this hub doesn't know that key. Check the key the agent sends; "+
				"to replace a lost or leaked one, run on the hub's machine: hitokoma key")
			return
		}
		next(w, r)
	})
}

func (s *server) getGuide(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	// The query picks one of seven fixed texts; nothing from it is written.
	_, _ = io.WriteString(w, s.guides.Text(r.URL.Query().Get("style"))) //nolint:gosec
}

func (s *server) createPage(w http.ResponseWriter, r *http.Request) {
	var in pages.CreateIn
	if !s.readJSON(w, r, &in) {
		return
	}
	out, err := s.Pages.Create(r.Context(), in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, out)
}

func (s *server) getPage(w http.ResponseWriter, r *http.Request) {
	out, err := s.Pages.Get(r.Context(), r.PathValue("name"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// viewPage draws a page for its agent (pages.ViewPage). Drawing takes seconds, so the key
// is checked again before the answer goes: one replaced meanwhile gets nothing.
func (s *server) viewPage(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	in := pages.ViewIn{Name: r.PathValue("name"), Width: q.Get("width")}
	for _, n := range []struct {
		name string
		to   *int
	}{{"screen", &in.Screen}, {"screens", &in.Screens}} {
		if v := q.Get(n.name); v != "" {
			i, err := strconv.Atoi(v)
			if err != nil {
				writeError(w, http.StatusBadRequest, n.name+" must be a whole number")
				return
			}
			*n.to = i
		}
	}
	out, err := s.Pages.ViewPage(r.Context(), in)
	// Checked again whatever the drawing gave: a replaced key gets nothing of it.
	if ok, kerr := s.Pages.Store.KeyValid(r.Context(), pages.BearerKey(r.Header.Get("Authorization"))); kerr != nil || !ok {
		writeError(w, http.StatusUnauthorized, "the key this request came with was replaced while the page was drawn, "+
			"so nothing is returned: send the hub's current key")
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *server) updatePage(w http.ResponseWriter, r *http.Request) {
	var in pages.UpdateIn
	if !s.readJSON(w, r, &in) {
		return
	}
	out, err := s.Pages.Update(r.Context(), r.PathValue("name"), in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// pushData takes a run's data. Data that doesn't match the page's data shape is refused
// with the reasons (422), and the page keeps its last good data.
func (s *server) pushData(w http.ResponseWriter, r *http.Request) {
	var in pages.PushIn
	if !s.readJSON(w, r, &in) {
		return
	}
	out, err := s.Pages.Push(r.Context(), r.PathValue("name"), in)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *server) listPages(w http.ResponseWriter, r *http.Request) {
	out, err := s.Pages.List(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// readJSON decodes a request's JSON body into v, answering the request itself when it
// can't. The body must say it's JSON: a browser can't send that to another site without
// asking first, so no page elsewhere can post here on a person's behalf.
func (s *server) readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	if mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); mt != "application/json" {
		writeError(w, http.StatusUnsupportedMediaType, "send JSON, with Content-Type: application/json")
		return false
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeError(w, http.StatusRequestEntityTooLarge, "the request is over 4 MB")
			return false
		}
		writeError(w, http.StatusBadRequest, "the request couldn't be read")
		return false
	}
	if err := pages.DecodeJSON(raw, v); err != nil {
		s.fail(w, r, err)
		return false
	}
	return true
}

// fail answers a request that went wrong: what the caller can fix as 400 or 404 with the
// reason, anything else as 500, logged and not described.
func (s *server) fail(w http.ResponseWriter, r *http.Request, err error) {
	var in *pages.InputError
	var bad *pages.DataError
	var off *pages.PreviewError
	switch {
	case errors.Is(err, context.Canceled):
		// The caller left before the answer: a tab reloaded or closed, or the hub is
		// stopping. Nothing went wrong, and nobody is there to tell.
	case errors.As(err, &bad):
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": bad.Error(), "reasons": bad.Reasons})
	case errors.Is(err, pages.ErrLayoutChanged), errors.Is(err, pages.ErrAnswered), errors.Is(err, pages.ErrStateStale):
		writeError(w, http.StatusConflict, err.Error())
	case errors.Is(err, pages.ErrKeyReplaced):
		writeError(w, http.StatusUnauthorized, err.Error())
	case errors.As(err, &in):
		writeError(w, http.StatusBadRequest, in.Msg)
	case errors.Is(err, pages.ErrNotFound), errors.Is(err, pages.ErrNoMessage):
		writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, pages.ErrKitNotBuilt):
		writeError(w, http.StatusServiceUnavailable, err.Error())
	case errors.As(err, &off):
		writeError(w, http.StatusServiceUnavailable, off.Msg)
	default:
		s.Log.Error("request failed", "route", route(r), "err", err)
		writeError(w, http.StatusInternalServerError, "the hub hit an error; its log has the details")
	}
}
