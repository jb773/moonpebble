package main

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestIncognitoIngest(t *testing.T) {
	st := newStore(t)
	id, err := st.CreateUser("Test", "person.test", "")
	if err != nil {
		t.Fatal(err)
	}
	srv := Server{st: st}
	toggle := func(on bool) {
		w := httptest.NewRecorder()
		srv.handleIncognito(w, httptest.NewRequest("PUT", fmt.Sprintf("/api/incognito?user=%d", id), strings.NewReader(fmt.Sprintf(`{"enabled":%t}`, on))))
		if w.Code != 200 {
			t.Fatal(w.Body)
		}
		users, err := st.Users()
		if err != nil || len(users) != 1 || users[0].Incognito != on {
			t.Fatal(users, err)
		}
	}
	toggle(true)
	toggle(true)
	p := Point{Source: "person.test", TS: time.Now().Unix(), Lat: 1, Lon: 2}
	if added, err := st.InsertOne(p); added || err != nil {
		t.Fatal(added, err)
	}
	other := p
	other.Source = "person.other"
	if added, err := st.InsertOne(other); !added || err != nil {
		t.Fatal(added, err)
	}
	if _, err := st.db.Exec("UPDATE incognito SET since=since-60"); err != nil {
		t.Fatal(err)
	}
	toggle(false)
	p.TS -= 30
	in, err := st.NewInserter()
	if err != nil {
		t.Fatal(err)
	}
	if err := in.Add(p); err != nil {
		in.Abort()
		t.Fatal(err)
	}
	if err := in.Close(); err != nil || in.Inserted != 0 {
		t.Fatal(err, in.Inserted)
	}
	p.TS = time.Now().Unix() + 1
	if added, err := st.InsertOne(p); !added || err != nil {
		t.Fatal(added, err)
	}
	var n int
	if err := st.db.QueryRow("SELECT COUNT(*) FROM private_points").Scan(&n); err != nil || n != 2 {
		t.Fatal(n, err)
	}
	if _, err := st.DeleteUser(id); err != nil {
		t.Fatal(err)
	}
	if err := st.db.QueryRow("SELECT COUNT(*) FROM private_points").Scan(&n); err != nil || n != 0 {
		t.Fatal(n, err)
	}
}

func TestPointOriginalAndTimeUndo(t *testing.T) {
	st := newStore(t)
	p := Point{Source: "person.test", TS: 100, Lat: 1, Lon: 2}
	if _, err := st.InsertOne(p); err != nil {
		t.Fatal(err)
	}
	rows, _ := st.pointRows("ts=100")
	id := rows[0].ID
	moved, err := st.MovePoint(id, 3, 4)
	if err != nil {
		t.Fatal(err)
	}
	ts := int64(110)
	retimed, err := st.editPoint(id, nil, nil, &ts)
	if err != nil {
		t.Fatal(err)
	}
	if added, err := st.InsertOne(p); added || err != nil {
		t.Fatal(added, err)
	}
	var data string
	var raw pointRow
	if err := st.db.QueryRow("SELECT data FROM original_points WHERE current_ts=110").Scan(&data); err != nil || json.Unmarshal([]byte(data), &raw) != nil || raw.Lat != 1 || raw.TS != 100 {
		t.Fatal(data, err)
	}
	if err := st.UndoEdit(retimed); err != nil {
		t.Fatal(err)
	}
	if err := st.UndoEdit(moved); err != nil {
		t.Fatal(err)
	}
	if rows, err := st.pointRows("ts=100"); err != nil || len(rows) != 1 || rows[0].Lat != 1 {
		t.Fatal(rows, err)
	}
}
