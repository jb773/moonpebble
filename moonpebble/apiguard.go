package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Checks every /api/ request gets before its handler runs, so handlers can trust what they read:
//
//   - the query string parses (Go silently drops everything past 10,000 parameters);
//   - free-text parameters are of a sane length;
//   - ?tz= names a real time zone;
//   - ?user= is a person who exists. It is looked up once here and handed to the handler.
//
// An absent or empty ?user= means "nobody chosen" (everyone, where a handler allows that), as before.

type ctxKey int

const ctxUser ctxKey = 1

// maxTextParam caps names and search text in the query string.
const maxTextParam = 200

var textParams = []string{"place", "group", "country", "city", "q", "zone"}

func (s *Server) guard(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/api/") {
			h.ServeHTTP(w, r)
			return
		}
		// Unknown API routes (and known ones with the wrong method) answer in JSON instead of falling through
		// to the file server's plain-text 404 / 405.
		if _, pattern := s.mux.Handler(r); pattern == "" || pattern == "GET /" {
			for _, m := range []string{"GET", "POST", "PUT", "PATCH", "DELETE"} {
				r2 := r.Clone(r.Context())
				r2.Method = m
				if _, p := s.mux.Handler(r2); p != "" && p != "GET /" {
					httpErr(w, 405, fmt.Errorf("%s is not allowed here", r.Method))
					return
				}
			}
			apiNotFound(w, r)
			return
		}
		q, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil {
			if strings.Contains(err.Error(), "exceeded") || strings.Contains(err.Error(), "too many") {
				httpErr(w, 400, fmt.Errorf("too many parameters"))
			} else {
				httpErr(w, 400, fmt.Errorf("malformed query string"))
			}
			return
		}
		for _, k := range textParams {
			for _, v := range q[k] {
				if len(v) > maxTextParam {
					httpErr(w, 400, fmt.Errorf("%s is too long (at most %d characters)", k, maxTextParam))
					return
				}
			}
		}
		if tz := q.Get("tz"); tz != "" {
			if _, err := time.LoadLocation(tz); err != nil {
				httpErr(w, 400, fmt.Errorf("unknown time zone %q", tz))
				return
			}
		}
		if raw := q.Get("user"); raw != "" {
			u, code, err := s.lookupUser(raw)
			if err != nil {
				httpErr(w, code, err)
				return
			}
			r = r.WithContext(context.WithValue(r.Context(), ctxUser, u))
		}
		h.ServeHTTP(w, r)
	})
}

// lookupUser resolves a ?user= value: 400 when it is not a whole number, 404 when nobody has that id.
func (s *Server) lookupUser(raw string) (*User, int, error) {
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return nil, 400, fmt.Errorf("user must be a person's id (a whole number)")
	}
	u, err := s.st.User(id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, 404, fmt.Errorf("no such person")
	}
	if err != nil {
		return nil, 500, err
	}
	return u, 0, nil
}

// requestUser is the ?user= person, resolved once per request by guard (or here, for a handler called
// without it, as some tests do). nil when none was given or it does not resolve.
func (s *Server) requestUser(r *http.Request) *User {
	if u, ok := r.Context().Value(ctxUser).(*User); ok {
		return u
	}
	raw := r.URL.Query().Get("user")
	if raw == "" {
		return nil
	}
	u, _, err := s.lookupUser(raw)
	if err != nil {
		return nil
	}
	return u
}

// ---- JSON bodies ----

const (
	maxJSONBody      = 1 << 20 // settings, places, notes, trips...
	maxJSONBodyLarge = 8 << 20 // the point editor's id lists
)

// decodeJSON reads a capped JSON body into v. On failure it answers 400 (413 when too large) with a message
// a person can read, and returns false.
func decodeJSON(w http.ResponseWriter, r *http.Request, v any, limit int64) bool {
	if limit <= 0 {
		limit = maxJSONBody
	}
	err := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit)).Decode(v)
	if err == nil {
		return true
	}
	var tooBig *http.MaxBytesError
	switch {
	case errors.As(err, &tooBig):
		httpErr(w, 413, fmt.Errorf("the request is too large (at most %d MB)", limit>>20))
	case errors.Is(err, io.EOF):
		httpErr(w, 400, fmt.Errorf("a JSON body is required"))
	default:
		var te *json.UnmarshalTypeError
		if errors.As(err, &te) && te.Field != "" {
			httpErr(w, 400, fmt.Errorf("%s has the wrong type", te.Field))
		} else {
			httpErr(w, 400, fmt.Errorf("the request body is not valid JSON of the expected shape"))
		}
	}
	return false
}

// pathID parses the {id} path value; on failure it answers 400 and returns false.
func pathID(w http.ResponseWriter, r *http.Request, prefix string) (int64, bool) {
	id, err := strconv.ParseInt(strings.TrimPrefix(r.PathValue("id"), prefix), 10, 64)
	if err != nil || id <= 0 {
		httpErr(w, 400, fmt.Errorf("bad id"))
		return 0, false
	}
	return id, true
}

// ---- unknown routes and static files ----

// apiNotFound answers unknown /api/ routes with JSON, not the file server's plain text.
func apiNotFound(w http.ResponseWriter, r *http.Request) {
	httpErr(w, 404, fmt.Errorf("no such API endpoint: %s %s", r.Method, r.URL.EscapedPath()))
}

// staticFS hides what the file server should never show: names the OS refuses (Windows answers those with
// "invalid argument", which http.FileServer turns into a 500) become "not found", and so do directories
// without an index.html (no listings).
type staticFS struct{ fs.FS }

func (f staticFS) Open(name string) (fs.File, error) {
	file, err := f.FS.Open(name)
	if err != nil {
		return nil, fs.ErrNotExist
	}
	st, err := file.Stat()
	if err != nil {
		file.Close()
		return nil, fs.ErrNotExist
	}
	if st.IsDir() {
		idx, err := f.FS.Open(strings.TrimSuffix(name, "/") + "/index.html")
		if name == "." {
			idx, err = f.FS.Open("index.html")
		}
		if err != nil {
			file.Close()
			return nil, fs.ErrNotExist
		}
		idx.Close()
	}
	return file, nil
}
