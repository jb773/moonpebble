package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func postChunk(t *testing.T, base, id string, offset int, body []byte, last bool, extra string) (int, map[string]any) {
	u := fmt.Sprintf("%s/api/import/chunk?id=%s&offset=%d&name=day.geojson%s", base, id, offset, extra)
	if last {
		u += "&last=1"
	}
	res, err := http.Post(u, "application/octet-stream", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var out map[string]any
	b, _ := io.ReadAll(res.Body)
	json.Unmarshal(b, &out)
	return res.StatusCode, out
}

func waitJob(t *testing.T, base, id string) jobView {
	for i := 0; i < 200; i++ {
		var v jobView
		res, err := http.Get(base + "/api/import/job?id=" + id)
		if err != nil {
			t.Fatal(err)
		}
		json.NewDecoder(res.Body).Decode(&v)
		res.Body.Close()
		if v.State != "processing" {
			return v
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatal("import never finished")
	return jobView{}
}

func TestChunkedUpload(t *testing.T) {
	st := newStore(t)
	cfg := &Config{Timeline: defaultTimeline, Loc: time.UTC, DataDir: t.TempDir(), MaxImportMB: 1}
	srv := httptest.NewServer(NewServer(cfg, st, nil, nil))
	defer srv.Close()

	var pts [][3]float64
	for i := 0; i < 400; i++ {
		pts = append(pts, [3]float64{1_700_000_000 + float64(i*60), 52.5 + float64(i)*0.0005, 13.4})
	}
	doc := []byte(trackJSON(pts))
	const piece = 4096
	id := "upload0001abcdef"

	// In pieces, as the page does: each is answered with how much has arrived.
	var off int
	for off+piece < len(doc) {
		code, out := postChunk(t, srv.URL, id, off, doc[off:off+piece], false, "&thin=0")
		if code != 200 || int(out["have"].(float64)) != off+piece {
			t.Fatalf("piece at %d: %d %v", off, code, out)
		}
		off += piece
	}
	// A piece the server already has (its answer got lost on the way) is not appended twice: it says where it is.
	if code, out := postChunk(t, srv.URL, id, off-piece, doc[off-piece:off], false, ""); code != 409 || int(out["have"].(float64)) != off {
		t.Fatalf("repeated piece: %d %v", code, out)
	}
	// And one that skips ahead is refused the same way.
	if code, _ := postChunk(t, srv.URL, id, off+99, doc[off:], false, ""); code != 409 {
		t.Fatalf("skipped ahead: %d", code)
	}
	if code, _ := postChunk(t, srv.URL, id, off, doc[off:], true, "&thin=0"); code != 202 {
		t.Fatalf("last piece: %d", code)
	}
	v := waitJob(t, srv.URL, id)
	if v.State != "done" || v.Result == nil || v.Result.Points != 400 {
		t.Fatalf("job: %+v", v)
	}
	if _, err := os.Stat(filepath.Join(cfg.DataDir, "uploads", id+".part")); err == nil {
		t.Fatal("the partial file should be gone")
	}
	// The same upload id can't be fed more pieces afterwards.
	if code, _ := postChunk(t, srv.URL, id, 0, doc[:10], false, ""); code != 409 {
		t.Fatalf("finished upload accepted more: %d", code)
	}
}

func TestCancelAnUploadInProgress(t *testing.T) {
	cfg := &Config{Timeline: defaultTimeline, Loc: time.UTC, DataDir: t.TempDir(), MaxImportMB: 10}
	srv := httptest.NewServer(NewServer(cfg, newStore(t), nil, nil))
	defer srv.Close()
	id := "cancelme00000001"
	postChunk(t, srv.URL, id, 0, bytes.Repeat([]byte("x"), 1000), false, "")
	part := filepath.Join(cfg.DataDir, "uploads", id+".part")
	if _, err := os.Stat(part); err != nil {
		t.Fatal("no partial file")
	}
	req, _ := http.NewRequest("DELETE", srv.URL+"/api/import/job?id="+id, nil)
	if res, err := http.DefaultClient.Do(req); err != nil || res.StatusCode != 200 {
		t.Fatalf("cancel: %v %v", res, err)
	}
	if _, err := os.Stat(part); err == nil {
		t.Fatal("canceled upload left its partial file")
	}
	// Pieces still on their way are refused, so nothing comes back to life.
	if code, _ := postChunk(t, srv.URL, id, 1000, []byte("more"), false, ""); code != 410 {
		t.Fatalf("late piece: %d", code)
	}
}

func TestCancelARunningImportLeavesNothing(t *testing.T) {
	st := newStore(t)
	s := newServer(&Config{Timeline: defaultTimeline, Loc: time.UTC, DataDir: t.TempDir()}, st, nil, nil)
	var pts [][3]float64
	for i := 0; i < 20000; i++ { // more than one batch is stored before the stop is noticed
		pts = append(pts, [3]float64{1_700_000_000 + float64(i*30), 52.5 + float64(i)*0.00002, 13.4})
	}
	f := writeTemp(t, "big.geojson", trackJSON(pts))
	var stop atomic.Bool
	stop.Store(true)
	_, err := s.importFileWith(f, "big.geojson", "", "", ImportOptions{Cancel: &stop})
	if err == nil || err != errImportCanceled {
		t.Fatalf("err = %v", err)
	}
	var n int
	st.FullPoints(nil, 0, 1<<40, func(Point) error { n++; return nil })
	if n != 0 {
		t.Fatalf("a canceled import left %d points", n)
	}
	if imps, _ := st.Imports(); len(imps) != 0 {
		t.Fatalf("a canceled import was recorded: %+v", imps)
	}
}

func TestUploadOverTheLimitSaysSo(t *testing.T) {
	cfg := &Config{Timeline: defaultTimeline, Loc: time.UTC, DataDir: t.TempDir(), MaxImportMB: 1}
	srv := httptest.NewServer(NewServer(cfg, newStore(t), nil, nil))
	defer srv.Close()
	id := "toolarge00000001"
	code, out := postChunk(t, srv.URL, id, 0, bytes.Repeat([]byte("x"), 2<<20), false, "")
	if code != 413 || out["error"] == nil {
		t.Fatalf("%d %v", code, out)
	}
	if _, err := os.Stat(filepath.Join(cfg.DataDir, "uploads", id+".part")); err == nil {
		t.Fatal("oversized upload kept")
	}
}

// Two uploads a minute apart are two batches in the list, however alike they look.
func TestImportsRememberTheirBatch(t *testing.T) {
	st := newStore(t)
	cfg := &Config{Timeline: defaultTimeline, Loc: time.UTC, DataDir: t.TempDir(), MaxImportMB: 10}
	srv := httptest.NewServer(NewServer(cfg, st, nil, nil))
	defer srv.Close()
	doc := []byte(trackJSON([][3]float64{{1_700_000_000, 52.5, 13.4}, {1_700_000_060, 52.51, 13.41}}))
	send := func(id, batch string) {
		code, _ := postChunk(t, srv.URL, id, 0, doc, true, "&batch="+batch)
		if code != 202 {
			t.Fatalf("%d", code)
		}
		if v := waitJob(t, srv.URL, id); v.State != "done" {
			t.Fatalf("%+v", v)
		}
	}
	send("fileone000000001", "batchaaaaaaaa01")
	send("filetwo000000002", "batchaaaaaaaa01") // the same drop
	send("filethree0000003", "batchbbbbbbbb02") // a second drop, a moment later
	imps, _ := st.Imports()
	byBatch := map[string]int{}
	for _, i := range imps {
		byBatch[i.Batch]++
	}
	if len(imps) != 3 || byBatch["batchaaaaaaaa01"] != 2 || byBatch["batchbbbbbbbb02"] != 1 {
		t.Fatalf("batches: %v of %d imports", byBatch, len(imps))
	}
}
