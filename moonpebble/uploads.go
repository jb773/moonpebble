package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Big files, in pieces. Home Assistant sits between the browser and this app (its ingress proxy), and
// refuses a request body above some size with "413 Content Too Large", long before our own limit. So the
// page sends a file as a series of small requests, each appended to a partial file here; the last one
// starts the import, which runs in the background and is polled. That gives a progress bar, a retry for a
// piece that failed, and a way to cancel, at any point, without leaving anything behind.
//
//	POST   /api/import/chunk?id&offset&last&name&user&thin   a piece, at this offset
//	GET    /api/import/job?id                                state of an import: processing, done, failed
//	DELETE /api/import/job?id                                cancel: drops the partial file, or stops and undoes the import

var uploadID = regexp.MustCompile(`^[a-zA-Z0-9_-]{8,64}$`)

var errImportCanceled = errors.New("import canceled")

type importJob struct {
	mu      sync.Mutex
	State   string // processing | done | failed | canceled
	Waiting bool   // another import is running; this one starts after it
	Result  *importResponse
	Err     string
	NoRetry bool // the failure is in the file itself: trying again cannot help
	cancel  atomic.Bool
	ended   time.Time
}

type jobView struct {
	State   string          `json:"state"`
	Waiting bool            `json:"waiting,omitempty"`
	Result  *importResponse `json:"result,omitempty"`
	Error   string          `json:"error,omitempty"`
	NoRetry bool            `json:"no_retry,omitempty"` // with state "failed": the file itself is the problem
}

func (j *importJob) view() jobView {
	j.mu.Lock()
	defer j.mu.Unlock()
	return jobView{State: j.State, Waiting: j.Waiting, Result: j.Result, Error: j.Err, NoRetry: j.NoRetry}
}

// uploadLocks keeps the pieces of one upload in order: a retried piece that arrives while the first try is
// still being written must not append beside it.
var uploadLocks sync.Map // upload id -> *sync.Mutex

func uploadLock(id string) *sync.Mutex {
	m, _ := uploadLocks.LoadOrStore(id, &sync.Mutex{})
	return m.(*sync.Mutex)
}

func (j *importJob) set(fn func(*importJob)) {
	j.mu.Lock()
	fn(j)
	j.mu.Unlock()
}

func (s *Server) uploadDir() string { return filepath.Join(s.cfg.DataDir, "uploads") }

func (s *Server) job(id string) *importJob {
	s.jobsMu.Lock()
	defer s.jobsMu.Unlock()
	return s.jobs[id]
}

func jsonErr(w http.ResponseWriter, code int, msg string, extra map[string]any) {
	out := map[string]any{"error": msg}
	for k, v := range extra {
		out[k] = v
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(out)
}

func (s *Server) handleImportChunk(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	id := q.Get("id")
	if !uploadID.MatchString(id) {
		jsonErr(w, 400, "bad upload id", nil)
		return
	}
	offset, err := strconv.ParseInt(q.Get("offset"), 10, 64)
	if err != nil || offset < 0 {
		jsonErr(w, 400, "offset required", nil)
		return
	}
	mu := uploadLock(id)
	mu.Lock()
	defer mu.Unlock()
	if j := s.job(id); j != nil {
		v := j.view()
		if v.State == "canceled" {
			jsonErr(w, 410, "this upload was canceled", nil)
			return
		}
		jsonErr(w, 409, "this upload has already been finished", nil)
		return
	}
	if err := os.MkdirAll(s.uploadDir(), 0o755); err != nil {
		jsonErr(w, 500, err.Error(), nil)
		return
	}
	part := filepath.Join(s.uploadDir(), id+".part")
	have := int64(0)
	if fi, err := os.Stat(part); err == nil {
		have = fi.Size()
	}
	flags := os.O_CREATE | os.O_WRONLY | os.O_APPEND
	switch {
	case offset == 0 && have > 0:
		flags = os.O_CREATE | os.O_WRONLY | os.O_TRUNC // starting over
		have = 0
	case offset != have:
		// The page lost track (a piece got through but its answer didn't): tell it where we are.
		jsonErr(w, 409, "out of step", map[string]any{"have": have})
		return
	}
	limit := s.cfg.MaxImportMB << 20
	f, err := os.OpenFile(part, flags, 0o644)
	if err != nil {
		jsonErr(w, 500, err.Error(), nil)
		return
	}
	n, err := io.Copy(f, http.MaxBytesReader(w, r.Body, 256<<20)) // a piece, never the whole file
	f.Close()
	if err != nil {
		jsonErr(w, 400, "the piece did not arrive: "+err.Error(), map[string]any{"have": have})
		return
	}
	total := have + n
	if total > limit {
		os.Remove(part)
		jsonErr(w, 413, fmt.Sprintf("that file is larger than the %d MB limit", s.cfg.MaxImportMB), nil)
		return
	}
	if q.Get("last") != "1" {
		writeJSON(w, map[string]any{"have": total})
		return
	}

	name := q.Get("name")
	if name == "" {
		name = "upload.json"
	}
	if !s.viewer(r).IsAdmin && isBackupZip(part) {
		os.Remove(part)
		jsonErr(w, 403, "only administrators can restore a backup", nil)
		return
	}
	opt := ImportOptions{Thin: s.app().ThinImports}
	if t := q.Get("thin"); t != "" {
		opt.Thin = t == "1"
	}
	if b := q.Get("batch"); uploadID.MatchString(b) {
		opt.Batch = b
	}
	job := &importJob{State: "processing"}
	s.jobsMu.Lock()
	s.jobs[id] = job
	s.jobsMu.Unlock()
	go s.runImportJob(job, part, name, q.Get("user"), q.Get("source"), opt)
	w.WriteHeader(http.StatusAccepted)
	writeJSON(w, job.view())
}

// runImportJob imports an assembled upload, one at a time, and records how it went.
func (s *Server) runImportJob(job *importJob, part, name, user, source string, opt ImportOptions) {
	file := strings.TrimSuffix(part, ".part") + filepath.Ext(name)
	if err := os.Rename(part, file); err != nil {
		file = part
	}
	defer os.Remove(file)
	// Another import (or the import folder) may be running; this one waits its turn.
	if !s.importMu.TryLock() {
		job.set(func(j *importJob) { j.Waiting = true })
		s.importMu.Lock()
		job.set(func(j *importJob) { j.Waiting = false })
	}
	defer s.importMu.Unlock()
	if job.cancel.Load() {
		job.set(func(j *importJob) { j.State, j.ended = "canceled", time.Now() })
		return
	}
	opt.Cancel = &job.cancel
	res, err := s.importFileWith(file, name, user, source, opt)
	job.set(func(j *importJob) {
		j.ended = time.Now()
		switch {
		case errors.Is(err, errImportCanceled):
			j.State = "canceled"
		case err != nil:
			j.State, j.Err, j.NoRetry = "failed", err.Error(), importNoRetry(err)
			log.Printf("import %q: %v", name, err)
		default:
			j.State, j.Result = "done", &res
		}
	})
}

func (s *Server) handleImportJob(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	if !uploadID.MatchString(id) {
		jsonErr(w, 400, "bad upload id", nil)
		return
	}
	j := s.job(id)
	if j == nil {
		jsonErr(w, 404, "no such import", nil)
		return
	}
	writeJSON(w, j.view())
}

func (s *Server) handleImportCancel(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	if !uploadID.MatchString(id) {
		jsonErr(w, 400, "bad upload id", nil)
		return
	}
	if j := s.job(id); j != nil {
		// Running: stop it, and what it had stored is removed (see importFileWith).
		j.cancel.Store(true)
		writeJSON(w, map[string]bool{"ok": true})
		return
	}
	// Still being uploaded: drop what arrived, and refuse the pieces that are still on their way.
	mu := uploadLock(id)
	mu.Lock()
	defer mu.Unlock()
	if err := os.Remove(filepath.Join(s.uploadDir(), id+".part")); err != nil {
		httpErr(w, 404, fmt.Errorf("no such import"))
		return
	}
	s.jobsMu.Lock()
	s.jobs[id] = &importJob{State: "canceled", ended: time.Now()}
	s.jobsMu.Unlock()
	writeJSON(w, map[string]bool{"ok": true})
}

// uploadJanitor clears what a closed browser tab left behind.
func (s *Server) uploadJanitor(ctx context.Context) {
	sweep := func() {
		if es, err := os.ReadDir(s.uploadDir()); err == nil {
			for _, e := range es {
				if fi, err := e.Info(); err == nil && time.Since(fi.ModTime()) > 24*time.Hour {
					os.Remove(filepath.Join(s.uploadDir(), e.Name()))
				}
			}
		}
		s.jobsMu.Lock()
		for id, j := range s.jobs {
			j.mu.Lock()
			if !j.ended.IsZero() && time.Since(j.ended) > time.Hour {
				delete(s.jobs, id)
				uploadLocks.Delete(id)
			}
			j.mu.Unlock()
		}
		s.jobsMu.Unlock()
	}
	sweep()
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			sweep()
		}
	}
}
