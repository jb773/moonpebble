package main

import (
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Notes: a few words about a visit, a day, or a place ("gate code 4471", "met Anna for lunch").
//
//	visit  one person's note on a stop. A visit is worked out from the points, not stored, so the note keeps
//	       the stop's start and end and finds it again by overlap, even if the stop is redrawn a little.
//	day    one person's note on a calendar day (ref is the date).
//	place  a note on a saved place or a Home Assistant zone (ref is "place:7" or "zone.home"), whoever visits it.
//
// One note for each, written again to change it, and emptied to remove it.

type Note struct {
	ID      int64  `json:"id"`
	Kind    string `json:"kind"`
	User    int64  `json:"user"`
	Ref     string `json:"ref,omitempty"`
	Start   int64  `json:"start,omitempty"`
	End     int64  `json:"end,omitempty"`
	Label   string `json:"label,omitempty"` // what it was about when written: the place's name, or the date
	Body    string `json:"body"`
	Created int64  `json:"created"`
	Updated int64  `json:"updated"`
}

const noteMax = 5000

var (
	dateRe     = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
	placeRefRe = regexp.MustCompile(`^(place:\d+|zone\.[a-z0-9_]+)$`)
)

// SaveNote writes a note, replacing the one it is about; an empty body removes it. It returns the note's id, or 0 when removed.
func (s *Store) SaveNote(n Note) (int64, error) {
	n.Body = strings.TrimSpace(n.Body)
	if len(n.Body) > noteMax {
		n.Body = n.Body[:noteMax]
	}
	now := time.Now().Unix()
	var id int64
	switch n.Kind {
	case "visit":
		// The same stop, drawn a little differently since: at least half of the shorter of the two in common.
		rows, err := s.db.Query(`SELECT id, start, end FROM notes WHERE kind = 'visit' AND user_id = ? AND start < ? AND end > ?`, n.User, n.End, n.Start)
		if err != nil {
			return 0, err
		}
		var best int64
		for rows.Next() {
			var rid, a, b int64
			rows.Scan(&rid, &a, &b)
			o := overlap(a, b, n.Start, n.End)
			if shorter := min(b-a, n.End-n.Start); o*2 >= shorter && o > best {
				best, id = o, rid
			}
		}
		rows.Close()
	case "day":
		s.db.QueryRow(`SELECT id FROM notes WHERE kind = 'day' AND user_id = ? AND ref = ?`, n.User, n.Ref).Scan(&id)
	case "place":
		n.User = 0
		s.db.QueryRow(`SELECT id FROM notes WHERE kind = 'place' AND ref = ?`, n.Ref).Scan(&id)
	default:
		return 0, fmt.Errorf("unknown kind of note")
	}
	if n.Body == "" {
		if id != 0 {
			_, err := s.db.Exec(`DELETE FROM notes WHERE id = ?`, id)
			return 0, err
		}
		return 0, nil
	}
	if id != 0 {
		_, err := s.db.Exec(`UPDATE notes SET body = ?, label = ?, start = ?, end = ?, updated = ? WHERE id = ?`, n.Body, n.Label, n.Start, n.End, now, id)
		return id, err
	}
	res, err := s.db.Exec(`INSERT INTO notes (kind, user_id, ref, start, end, label, body, created, updated) VALUES (?,?,?,?,?,?,?,?,?)`,
		n.Kind, n.User, n.Ref, n.Start, n.End, n.Label, n.Body, now, now)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

type noteRows interface {
	Next() bool
	Scan(...any) error
	Close() error
}

func scanNotes(rows noteRows) []Note {
	defer rows.Close()
	out := []Note{}
	for rows.Next() {
		var n Note
		if rows.Scan(&n.ID, &n.Kind, &n.User, &n.Ref, &n.Start, &n.End, &n.Label, &n.Body, &n.Created, &n.Updated) == nil {
			out = append(out, n)
		}
	}
	return out
}

const noteCols = `id, kind, user_id, ref, start, end, label, body, created, updated`

// NotesIn is a person's visit notes overlapping [from, to) and their note for the day.
func (s *Store) NotesIn(userID, from, to int64, date string) []Note {
	rows, err := s.db.Query(`SELECT `+noteCols+` FROM notes WHERE user_id = ? AND ((kind = 'visit' AND start < ? AND end > ?) OR (kind = 'day' AND ref = ?))`, userID, to, from, date)
	if err != nil {
		return nil
	}
	return scanNotes(rows)
}

// PlaceNotes is every note on a place or zone, by ref.
func (s *Store) PlaceNotes() map[string]string {
	out := map[string]string{}
	if rows, err := s.db.Query(`SELECT ref, body FROM notes WHERE kind = 'place'`); err == nil {
		defer rows.Close()
		for rows.Next() {
			var ref, body string
			rows.Scan(&ref, &body)
			out[ref] = body
		}
	}
	return out
}

// NotesList is a person's notes, and the place notes, newest first, optionally those containing q.
func (s *Store) NotesList(userID int64, q string, limit int) []Note {
	if limit <= 0 || limit > 1000 {
		limit = 500
	}
	like := "%" + strings.ToLower(q) + "%"
	rows, err := s.db.Query(`SELECT `+noteCols+` FROM notes WHERE (user_id = ? OR kind = 'place') AND (? = '' OR LOWER(body) LIKE ? OR LOWER(label) LIKE ?) ORDER BY updated DESC LIMIT ?`,
		userID, q, like, like, limit)
	if err != nil {
		return nil
	}
	return scanNotes(rows)
}

// DeleteNote removes a note; found is false when there was none with that id.
func (s *Store) DeleteNote(id int64) (found bool, err error) {
	res, err := s.db.Exec(`DELETE FROM notes WHERE id = ?`, id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// applyNotes puts notes on the stops they are about, the day's note on the day, and a place's note on
// every stop there.
func applyNotes(day *DaySummary, notes []Note, places map[string]string) {
	for i := range day.Entries {
		e := &day.Entries[i]
		if e.Kind != "stay" {
			continue
		}
		if e.ZoneID != "" {
			e.PlaceNote = places[e.ZoneID]
		}
		var best int64
		for _, n := range notes {
			if n.Kind != "visit" {
				continue
			}
			o := overlap(e.Start, e.End, n.Start, n.End)
			if shorter := min(e.End-e.Start, n.End-n.Start); o*2 >= shorter && o > best {
				best, e.Note, e.NoteID = o, n.Body, n.ID
			}
		}
	}
	for _, n := range notes {
		if n.Kind == "day" {
			day.DayNote, day.DayNoteID = n.Body, n.ID
		}
	}
}

// ---- HTTP

// PUT /api/notes {kind, user, ref, start, end, label, body}
func (s *Server) handleSaveNote(w http.ResponseWriter, r *http.Request) {
	var n Note
	if !decodeJSON(w, r, &n, 0) {
		return
	}
	if n.Kind == "visit" || n.Kind == "day" {
		if _, err := s.st.User(n.User); err != nil {
			httpErr(w, 400, fmt.Errorf("no such person"))
			return
		}
	}
	switch n.Kind {
	case "visit":
		if n.User == 0 || n.End <= n.Start {
			httpErr(w, 400, fmt.Errorf("a visit note needs a person and the visit's start and end"))
			return
		}
	case "day":
		if _, err := time.Parse("2006-01-02", n.Ref); n.User == 0 || !dateRe.MatchString(n.Ref) || err != nil {
			httpErr(w, 400, fmt.Errorf("a day note needs a person and a real date (YYYY-MM-DD)"))
			return
		}
	case "place":
		if !placeRefRe.MatchString(n.Ref) {
			httpErr(w, 400, fmt.Errorf("a place note needs a place or zone"))
			return
		}
	default:
		httpErr(w, 400, fmt.Errorf("kind must be visit, day or place"))
		return
	}
	if len(n.Label) > 120 {
		n.Label = n.Label[:120]
	}
	id, err := s.st.SaveNote(n)
	if err != nil {
		httpErr(w, 500, err)
		return
	}
	s.changed()
	writeJSON(w, map[string]any{"id": id})
}

// GET /api/notes?user=&q=
func (s *Server) handleNotes(w http.ResponseWriter, r *http.Request) {
	u := s.userParam(r)
	if u == nil {
		httpErr(w, 400, fmt.Errorf("choose a person"))
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	writeJSON(w, s.st.NotesList(u.ID, strings.TrimSpace(r.URL.Query().Get("q")), limit))
}

func (s *Server) handleDeleteNote(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "")
	if !ok {
		return
	}
	found, err := s.st.DeleteNote(id)
	if err != nil {
		httpErr(w, 500, err)
		return
	}
	if !found {
		httpErr(w, 404, fmt.Errorf("no such note"))
		return
	}
	s.changed()
	writeJSON(w, map[string]bool{"ok": true})
}

// RenameGroup renames a group everywhere (on places and on zones). Renaming it to an existing group merges
// the two; renaming it to nothing takes the places out of any group.
func (s *Store) RenameGroup(from, to string) (int64, error) {
	res, err := s.db.Exec(`UPDATE places SET grp = ? WHERE LOWER(grp) = LOWER(?)`, to, from)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	if to == "" {
		res, err = s.db.Exec(`DELETE FROM zone_groups WHERE LOWER(grp) = LOWER(?)`, from)
	} else {
		res, err = s.db.Exec(`UPDATE zone_groups SET grp = ? WHERE LOWER(grp) = LOWER(?)`, to, from)
	}
	if err != nil {
		return n, err
	}
	k, _ := res.RowsAffected()
	return n + k, nil
}

// POST /api/groups/rename {"from": "Work", "to": "Office"}
func (s *Server) handleRenameGroup(w http.ResponseWriter, r *http.Request) {
	if !s.viewer(r).IsAdmin {
		httpErr(w, 403, fmt.Errorf("only administrators can change groups"))
		return
	}
	var in struct{ From, To string }
	if !decodeJSON(w, r, &in, 0) {
		return
	}
	if strings.TrimSpace(in.From) == "" {
		httpErr(w, 400, fmt.Errorf("from and to required"))
		return
	}
	to := s.st.CleanGroup(in.To)
	n, err := s.st.RenameGroup(strings.TrimSpace(in.From), to)
	if err != nil {
		httpErr(w, 500, err)
		return
	}
	s.changed()
	writeJSON(w, map[string]any{"changed": n})
}
