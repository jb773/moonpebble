package main

import (
	"fmt"
	"math"
	"net/http"
	"time"
)

// Visit review, as in Dawarich: a detected stop starts "suggested" (unless a
// zone or your place names it) and can be confirmed, declined ("not a
// visit": it folds into the trip around it) or merged with neighbors.
//
// Stops are recomputed from points every time, so a decision is stored as a
// time range per person and re-applied to whatever stops overlap it. That
// survives new points arriving, imports and re-detection.

type VisitReview struct {
	ID     int64  `json:"id"`
	UserID int64  `json:"user_id"`
	Start  int64  `json:"start"`
	End    int64  `json:"end"`
	Status string `json:"status"` // confirmed | declined | merged
}

func (s *Store) Reviews(userID, from, to int64) []VisitReview {
	rows, err := s.db.Query(`SELECT id, user_id, start, end, status FROM visit_reviews WHERE user_id = ? AND end > ? AND start < ? ORDER BY start`, userID, from, to)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []VisitReview
	for rows.Next() {
		var r VisitReview
		rows.Scan(&r.ID, &r.UserID, &r.Start, &r.End, &r.Status)
		out = append(out, r)
	}
	return out
}

func (s *Store) AddReview(r VisitReview) (int64, error) {
	// A new decision replaces older ones it fully covers.
	s.db.Exec(`DELETE FROM visit_reviews WHERE user_id = ? AND start >= ? AND end <= ?`, r.UserID, r.Start, r.End)
	res, err := s.db.Exec(`INSERT INTO visit_reviews (user_id, start, end, status, created) VALUES (?,?,?,?,?)`, r.UserID, r.Start, r.End, r.Status, time.Now().Unix())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// DeleteReview removes a decision; found is false when there was none with that id.
func (s *Store) DeleteReview(id int64) (found bool, err error) {
	res, err := s.db.Exec(`DELETE FROM visit_reviews WHERE id = ?`, id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func overlap(aS, aE, bS, bE int64) int64 {
	return max(0, min(aE, bE)-max(aS, bS))
}

// covers: the review applies to a stop if it overlaps at least half of it.
func covers(r VisitReview, e Entry) bool {
	d := e.End - e.Start
	return d > 0 && overlap(r.Start, r.End, e.Start, e.End)*2 >= d
}

// applyReviews rewrites a day's entries with the person's decisions.
func applyReviews(day *DaySummary, reviews []VisitReview) {
	E := day.Entries
	for i := range E {
		if E[i].Kind == "stay" {
			E[i].Status = "suggested"
			if E[i].Place != "" {
				E[i].Status = "confirmed"
			}
		}
	}
	for _, r := range reviews {
		if r.Status == "merged" {
			E = mergeStays(E, r)
		}
	}
	for _, r := range reviews {
		if r.Status == "declined" {
			E = declineStays(E, r)
		}
	}
	for _, r := range reviews {
		if r.Status == "confirmed" {
			for i := range E {
				if E[i].Kind == "stay" && covers(r, E[i]) {
					E[i].Status, E[i].ReviewID = "confirmed", r.ID
				}
			}
		}
	}
	day.Entries = E
	day.DistanceM = 0
	for _, e := range E {
		if e.Kind == "move" {
			day.DistanceM += e.DistanceM
		}
	}
	day.Reviews = reviews
}

func mergeStays(E []Entry, r VisitReview) []Entry {
	first, last := -1, -1
	for i, e := range E {
		if e.Kind == "stay" && covers(r, e) {
			if first < 0 {
				first = i
			}
			last = i
		}
	}
	if first < 0 || first == last {
		return E
	}
	base := E[first]
	var latW, lonW, wSum float64
	points := 0
	for _, e := range E[first : last+1] {
		points += e.Points
		if e.Kind != "stay" {
			continue
		}
		w := float64(max(e.End-e.Start, 1))
		latW, lonW, wSum = latW+e.Lat*w, lonW+e.Lon*w, wSum+w
		if e.End-e.Start > base.End-base.Start {
			base = e
		}
	}
	m := base
	m.Start, m.End, m.Points = E[first].Start, E[last].End, points
	m.Lat, m.Lon = round6(latW/wSum), round6(lonW/wSum)
	m.FromIdx, m.ToIdx = E[first].FromIdx, E[last].ToIdx
	m.Status, m.ReviewID = "confirmed", r.ID
	out := append([]Entry{}, E[:first]...)
	out = append(out, m)
	return append(out, E[last+1:]...)
}

func declineStays(E []Entry, r VisitReview) []Entry {
	for k := 0; k < len(E); k++ {
		if E[k].Kind != "stay" || !covers(r, E[k]) {
			continue
		}
		lo, hi := k, k
		if k > 0 && E[k-1].Kind == "move" {
			lo = k - 1
		}
		if k+1 < len(E) && E[k+1].Kind == "move" {
			hi = k + 1
		}
		mv := Entry{Kind: "move", Start: E[lo].Start, End: E[hi].End, ReviewID: r.ID, FromIdx: E[lo].FromIdx, ToIdx: E[hi].ToIdx}
		for _, e := range E[lo : hi+1] {
			mv.Points += e.Points
			if e.Kind == "move" {
				mv.DistanceM += e.DistanceM
				mv.MaxKmh = math.Max(mv.MaxKmh, e.MaxKmh)
				mv.Segments = append(mv.Segments, e.Segments...)
			} else {
				mv.Segments = append(mv.Segments, Segment{Mode: "stationary", Start: e.Start, End: e.End})
			}
		}
		mv.Mode = dominantMode(mv.Segments)
		if d := mv.End - mv.Start; d > 0 {
			mv.AvgKmh = math.Round(mv.DistanceM/float64(d)*36) / 10
		}
		out := append([]Entry{}, E[:lo]...)
		out = append(out, mv)
		E = append(out, E[hi+1:]...)
		k = lo
	}
	return E
}

// ---- HTTP ----

func (s *Server) handleReview(w http.ResponseWriter, r *http.Request) {
	var in struct {
		User   int64  `json:"user"`
		Status string `json:"status"`
		Items  []struct {
			Start int64 `json:"start"`
			End   int64 `json:"end"`
		} `json:"items"`
		Start int64 `json:"start"`
		End   int64 `json:"end"`
	}
	if !decodeJSON(w, r, &in, 0) {
		return
	}
	if in.Status != "confirmed" && in.Status != "declined" && in.Status != "merged" {
		httpErr(w, 400, fmt.Errorf("status must be confirmed, declined or merged"))
		return
	}
	if _, err := s.st.User(in.User); err != nil {
		httpErr(w, 400, fmt.Errorf("no such user"))
		return
	}
	if len(in.Items) == 0 {
		in.Items = append(in.Items, struct {
			Start int64 `json:"start"`
			End   int64 `json:"end"`
		}{in.Start, in.End})
	}
	ids := []int64{}
	for _, it := range in.Items {
		if it.End <= it.Start {
			httpErr(w, 400, fmt.Errorf("each visit needs an end after its start"))
			return
		}
	}
	for _, it := range in.Items {
		id, err := s.st.AddReview(VisitReview{UserID: in.User, Start: it.Start, End: it.End, Status: in.Status})
		if err != nil {
			httpErr(w, 500, err)
			return
		}
		ids = append(ids, id)
	}
	s.changed()
	writeJSON(w, map[string]any{"ids": ids})
}

func (s *Server) handleDeleteReview(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "")
	if !ok {
		return
	}
	found, err := s.st.DeleteReview(id)
	if err != nil {
		httpErr(w, 500, err)
		return
	}
	if !found {
		httpErr(w, 404, fmt.Errorf("no such decision"))
		return
	}
	s.changed()
	writeJSON(w, map[string]bool{"ok": true})
}
