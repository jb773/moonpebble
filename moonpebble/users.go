package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Users are profiles, not accounts. Anyone who can open Moonpebble (that is,
// anyone who can open Home Assistant) sees everyone. A user ties together a
// Home Assistant person and any imported sources; an admin manages them.

type User struct {
	ID       int64    `json:"id"`
	Name     string   `json:"name"`
	Person   string   `json:"person"`     // person.* entity, may be empty
	HAUserID string   `json:"ha_user_id"` // HA auth user behind the person
	Color    string   `json:"color"`
	Sources  []string `json:"sources"` // extra sources (imports, device trackers)
	Points   int64    `json:"points"`
	Last     int64    `json:"last"`
	Picture  string   `json:"picture,omitempty"` // the Home Assistant person's profile picture
}

var userColors = []string{"#6366f1", "#ec4899", "#14b8a6", "#f59e0b", "#8b5cf6", "#ef4444", "#22c55e", "#0ea5e9"}

func (s *Store) Users() ([]User, error) {
	rows, err := s.db.Query(`SELECT id, name, COALESCE(person, ''), COALESCE(ha_user_id, ''), color FROM users ORDER BY id`)
	if err != nil {
		return nil, err
	}
	var out []User
	for rows.Next() {
		var u User
		if err := rows.Scan(&u.ID, &u.Name, &u.Person, &u.HAUserID, &u.Color); err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, u)
	}
	rows.Close()
	srcRows, err := s.db.Query(`SELECT user_id, source FROM user_sources ORDER BY source`)
	if err != nil {
		return nil, err
	}
	extra := map[int64][]string{}
	for srcRows.Next() {
		var id int64
		var src string
		srcRows.Scan(&id, &src)
		extra[id] = append(extra[id], src)
	}
	srcRows.Close()
	stats := map[string][2]int64{}
	if infos, err := s.Sources(); err == nil {
		for _, si := range infos {
			stats[si.Source] = [2]int64{si.Count, si.Last}
		}
	}
	for i := range out {
		out[i].Sources = extra[out[i].ID]
		if out[i].Sources == nil {
			out[i].Sources = []string{}
		}
		for _, src := range out[i].AllSources() {
			out[i].Points += stats[src][0]
			out[i].Last = max(out[i].Last, stats[src][1])
		}
	}
	if out == nil {
		out = []User{}
	}
	return out, nil
}

// AllSources is everything this user's history is made of.
func (u User) AllSources() []string {
	out := []string{}
	if u.Person != "" {
		out = append(out, u.Person)
	}
	return append(out, u.Sources...)
}

func (s *Store) User(id int64) (*User, error) {
	all, err := s.Users()
	if err != nil {
		return nil, err
	}
	for _, u := range all {
		if u.ID == id {
			return &u, nil
		}
	}
	return nil, sql.ErrNoRows
}

func (s *Store) UserForSource(src string) *User {
	all, _ := s.Users()
	for _, u := range all {
		for _, x := range u.AllSources() {
			if x == src {
				return &u
			}
		}
	}
	return nil
}

func (s *Store) CreateUser(name, person, color string) (int64, error) {
	if color == "" {
		var n int
		s.db.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&n)
		color = userColors[n%len(userColors)]
	}
	var p any
	if person != "" {
		p = person
	}
	res, err := s.db.Exec(`INSERT INTO users (name, person, color, created) VALUES (?,?,?,?)`, name, p, color, time.Now().Unix())
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return 0, fmt.Errorf("%s already belongs to another user", person)
		}
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) UpdateUser(id int64, name, person, color string, sources []string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var p any
	if person != "" {
		p = person
	}
	if _, err := tx.Exec(`UPDATE users SET name = ?, person = ?, color = ? WHERE id = ?`, name, p, color, id); err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return fmt.Errorf("%s already belongs to another user", person)
		}
		return err
	}
	if sources != nil {
		tx.Exec(`DELETE FROM user_sources WHERE user_id = ?`, id)
		for _, src := range sources {
			if src == "" || src == person {
				continue
			}
			// A source belongs to one user; moving it takes it from the other.
			if _, err := tx.Exec(`INSERT INTO user_sources (user_id, source) VALUES (?, ?) ON CONFLICT(source) DO UPDATE SET user_id = excluded.user_id`, id, src); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

func (s *Store) DeleteUser(id int64) error {
	s.db.Exec(`DELETE FROM user_sources WHERE user_id = ?`, id)
	_, err := s.db.Exec(`DELETE FROM users WHERE id = ?`, id)
	return err
}

func (s *Store) AssignSource(userID int64, src string) error {
	_, err := s.db.Exec(`INSERT INTO user_sources (user_id, source) VALUES (?, ?) ON CONFLICT(source) DO UPDATE SET user_id = excluded.user_id`, userID, src)
	return err
}

func (s *Store) setHAUser(person, haUserID string) {
	s.db.Exec(`UPDATE users SET ha_user_id = ? WHERE person = ? AND COALESCE(ha_user_id, '') != ?`, haUserID, person, haUserID)
}

// SyncPersons makes sure every HA person has a user the first time we see
// HA (so a fresh install just works), and keeps the HA user ids current.
// Afterwards an admin decides: people are only auto-added once.
func (s *Store) SyncPersons(persons []Person) {
	seeded := s.Setting("users_seeded", "") == "1"
	existing := map[string]bool{}
	if us, err := s.Users(); err == nil {
		for _, u := range us {
			existing[u.Person] = true
		}
	}
	for _, p := range persons {
		if !seeded && !existing[p.Entity] {
			s.CreateUser(p.Name, p.Entity, "")
		}
		if p.HAUserID != "" {
			s.setHAUser(p.Entity, p.HAUserID)
		}
	}
	if len(persons) > 0 && !seeded {
		s.SetSetting("users_seeded", "1")
	}
}

// Person is a Home Assistant person entity.
type Person struct {
	Entity   string `json:"entity"`
	Name     string `json:"name"`
	HAUserID string `json:"ha_user_id"`
	Picture  string `json:"picture,omitempty"`
}

// ---- identity: who is looking ----

// HA ingress adds these headers for the logged-in HA user.
type Viewer struct {
	HAUserID string `json:"ha_user_id"`
	Name     string `json:"name"`
	IsAdmin  bool   `json:"is_admin"`
	UserID   int64  `json:"user_id"` // matching Moonpebble user, 0 if none
}

func (s *Server) viewer(r *http.Request) Viewer {
	v := Viewer{HAUserID: r.Header.Get("X-Remote-User-Id"), Name: r.Header.Get("X-Remote-User-Display-Name")}
	if v.Name == "" {
		v.Name = r.Header.Get("X-Remote-User-Name")
	}
	if v.HAUserID == "" {
		// Direct LAN access or standalone without ingress: there is nobody
		// to ask, and the app is LAN-only by design. Treat as admin.
		v.IsAdmin = true
	} else {
		v.IsAdmin = s.ha.IsAdmin(v.HAUserID)
	}
	if us, err := s.st.Users(); err == nil && v.HAUserID != "" {
		for _, u := range us {
			if u.HAUserID == v.HAUserID {
				v.UserID = u.ID
			}
		}
	}
	return v
}

// sources resolves ?user= (or the legacy ?source=) to the sources to query.
// nil means everything.
func (s *Server) sources(r *http.Request) []string {
	q := r.URL.Query()
	if id, err := strconv.ParseInt(q.Get("user"), 10, 64); err == nil {
		if u, err := s.st.User(id); err == nil {
			return u.AllSources()
		}
		return []string{}
	}
	if src := q.Get("source"); src != "" {
		return []string{src}
	}
	return nil
}

// ---- HTTP ----

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.viewer(r))
}

func (s *Server) handleUsers(w http.ResponseWriter, r *http.Request) {
	us, err := s.st.Users()
	if err != nil {
		httpErr(w, 500, err)
		return
	}
	// Everyone who has a picture on their Home Assistant person wears it here too.
	if s.ha != nil {
		pics := map[string]string{}
		for _, p := range s.ha.Persons() {
			if p.Picture != "" {
				pics[p.Entity] = p.Picture
			}
		}
		for i := range us {
			us[i].Picture = pics[us[i].Person]
		}
	}
	writeJSON(w, us)
}

func (s *Server) handlePersons(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.ha.Persons())
}

// Sources nobody owns yet, for the admin to hand out.
func (s *Server) handleUnassigned(w http.ResponseWriter, r *http.Request) {
	infos, _ := s.st.Sources()
	us, _ := s.st.Users()
	owned := map[string]bool{}
	for _, u := range us {
		for _, src := range u.AllSources() {
			owned[src] = true
		}
	}
	out := []SourceInfo{}
	for _, si := range infos {
		if !owned[si.Source] {
			out = append(out, si)
		}
	}
	writeJSON(w, out)
}

type userIn struct {
	Name    string   `json:"name"`
	Person  string   `json:"person"`
	Color   string   `json:"color"`
	Sources []string `json:"sources"`
}

func (s *Server) requireAdmin(w http.ResponseWriter, r *http.Request) bool {
	if !s.viewer(r).IsAdmin {
		httpErr(w, 403, fmt.Errorf("only Home Assistant administrators can manage users"))
		return false
	}
	return true
}

func (s *Server) handleCreateUser(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdmin(w, r) {
		return
	}
	var in userIn
	if json.NewDecoder(r.Body).Decode(&in) != nil || strings.TrimSpace(in.Name) == "" {
		httpErr(w, 400, fmt.Errorf("name required"))
		return
	}
	id, err := s.st.CreateUser(strings.TrimSpace(in.Name), in.Person, in.Color)
	if err != nil {
		httpErr(w, 400, err)
		return
	}
	if len(in.Sources) > 0 {
		u, _ := s.st.User(id)
		s.st.UpdateUser(id, u.Name, u.Person, u.Color, in.Sources)
	}
	s.syncHAUsers()
	s.rep.HistoryChanged()
	writeJSON(w, map[string]int64{"id": id})
}

func (s *Server) handleUpdateUser(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdmin(w, r) {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	var in userIn
	if err != nil || json.NewDecoder(r.Body).Decode(&in) != nil || strings.TrimSpace(in.Name) == "" {
		httpErr(w, 400, fmt.Errorf("name required"))
		return
	}
	if in.Color == "" {
		in.Color = userColors[0]
	}
	if err := s.st.UpdateUser(id, strings.TrimSpace(in.Name), in.Person, in.Color, in.Sources); err != nil {
		httpErr(w, 400, err)
		return
	}
	s.syncHAUsers()
	s.rep.HistoryChanged()
	writeJSON(w, map[string]bool{"ok": true})
}

func (s *Server) handleDeleteUser(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdmin(w, r) {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		httpErr(w, 400, err)
		return
	}
	if err := s.st.DeleteUser(id); err != nil {
		httpErr(w, 500, err)
		return
	}
	s.rep.Kick()
	writeJSON(w, map[string]bool{"ok": true})
}

// syncHAUsers refreshes ha_user_id links after a person is (re)assigned.
func (s *Server) syncHAUsers() {
	for _, p := range s.ha.Persons() {
		if p.HAUserID != "" {
			s.st.setHAUser(p.Entity, p.HAUserID)
		}
	}
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
