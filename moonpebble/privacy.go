package main

import (
	"encoding/json"
	"fmt"
	"net/http"
)

// Divert fixes at insertion so live callbacks, day reads and exports all see
// the same public history. Closed windows also cover delayed HA backfills.
const pointPrivacySchema = `
CREATE TABLE IF NOT EXISTS original_points (
 source TEXT NOT NULL, ts INTEGER NOT NULL, current_ts INTEGER NOT NULL, data TEXT NOT NULL,
 PRIMARY KEY(source,ts), UNIQUE(source,current_ts)
);
CREATE TABLE IF NOT EXISTS incognito (
 user_id INTEGER NOT NULL, since INTEGER NOT NULL, until INTEGER
);
CREATE UNIQUE INDEX IF NOT EXISTS incognito_active ON incognito(user_id) WHERE until IS NULL;
CREATE INDEX IF NOT EXISTS incognito_windows ON incognito(user_id,since);
CREATE TABLE IF NOT EXISTS private_points (
 user_id INTEGER NOT NULL, source TEXT NOT NULL, ts INTEGER NOT NULL, lat REAL, lon REAL,
 alt REAL, acc REAL, speed REAL, batt REAL, activity TEXT, PRIMARY KEY(source,ts)
);
CREATE TRIGGER IF NOT EXISTS divert_private BEFORE INSERT ON points
WHEN EXISTS(SELECT 1 FROM incognito)
BEGIN
 INSERT OR IGNORE INTO private_points
 SELECT user_id,NEW.source,NEW.ts,NEW.lat,NEW.lon,NEW.alt,NEW.acc,NEW.speed,NEW.batt,NEW.activity
 FROM incognito WHERE user_id IN (
   SELECT id FROM users WHERE person=NEW.source UNION ALL SELECT user_id FROM user_sources WHERE source=NEW.source
 ) AND NEW.ts>=since AND (until IS NULL OR NEW.ts<until)
 LIMIT 1;
 SELECT RAISE(IGNORE) WHERE EXISTS(SELECT 1 FROM private_points WHERE source=NEW.source AND ts=NEW.ts);
END;
CREATE TRIGGER IF NOT EXISTS skip_retimed BEFORE INSERT ON points
WHEN EXISTS(SELECT 1 FROM original_points WHERE source=NEW.source AND ts=NEW.ts AND current_ts<>ts)
BEGIN SELECT RAISE(IGNORE); END;
`

func (s *Server) handleIncognito(w http.ResponseWriter, r *http.Request) {
	u := s.requestUser(r)
	var in struct {
		Enabled *bool `json:"enabled"`
	}
	if u == nil || json.NewDecoder(http.MaxBytesReader(w, r.Body, maxJSONBody)).Decode(&in) != nil || in.Enabled == nil {
		httpErr(w, 400, fmt.Errorf("user and enabled required"))
		return
	}
	v := s.viewer(r)
	if !v.IsAdmin && v.UserID != u.ID {
		httpErr(w, 403, fmt.Errorf("only the person or an administrator can change incognito"))
		return
	}
	q := "UPDATE incognito SET until=unixepoch() WHERE user_id=? AND until IS NULL"
	if *in.Enabled {
		q = "INSERT OR IGNORE INTO incognito(user_id,since) SELECT id,unixepoch() FROM users WHERE id=?"
	}
	if _, err := s.st.db.Exec(q, u.ID); err != nil {
		httpErr(w, 500, err)
		return
	}
	writeJSON(w, map[string]bool{"incognito": *in.Enabled})
}
