package engine

import (
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"syscall"
	"time"

	_ "github.com/ncruces/go-sqlite3/driver"
	_ "github.com/ncruces/go-sqlite3/embed"
)

type State struct {
	Plugin     json.RawMessage
	UUID       string
	Generation int
	Retained   map[string]string
	Owners     map[string]string
	Bindings   map[string]string
	Active     string
}
type Store struct {
	State
	Dir  string
	db   *sql.DB
	lock *os.File
}

var validName = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,62}$")

func Open(root, env string) (s *Store, err error) {
	if !validName.MatchString(env) {
		return nil, errors.New("invalid environment")
	}
	dir, err := filepath.Abs(filepath.Join(root, env))
	if err != nil {
		return nil, err
	}
	if err = os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	if info, e := os.Lstat(dir); e != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return nil, errors.New("state directory must be private")
	}
	lock, err := os.OpenFile(filepath.Join(dir, "lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		lock.Close()
		return nil, errors.New("environment locked")
	}
	store := &Store{Dir: dir, lock: lock}
	defer func() {
		if err != nil {
			store.Close()
		}
	}()
	store.db, err = sql.Open("sqlite3", filepath.Join(dir, "state.db"))
	if err != nil {
		return nil, err
	}
	store.db.SetMaxOpenConns(1)
	for _, table := range []string{"environment", "plans", "runs"} {
		if _, err = store.db.Exec("CREATE TABLE IF NOT EXISTS " + table + " (id TEXT PRIMARY KEY, data BLOB NOT NULL)"); err != nil {
			return nil, err
		}
	}
	if _, err = store.db.Exec("CREATE TABLE IF NOT EXISTS events (run TEXT, data BLOB NOT NULL)"); err != nil {
		return nil, err
	}
	err = store.load("environment", "state", &store.State)
	if errors.Is(err, sql.ErrNoRows) {
		store.State = State{UUID: rand.Text(), Owners: map[string]string{}, Bindings: map[string]string{}}
		err = store.save(nil, nil)
	}
	return store, err
}
func (s *Store) Close() {
	if s.db != nil {
		s.db.Close()
	}
	s.lock.Close()
}
func (s *Store) load(table, id string, v any) error {
	var data []byte
	if e := s.db.QueryRow("SELECT data FROM "+table+" WHERE id=?", id).Scan(&data); e != nil {
		return e
	}
	return json.Unmarshal(data, v)
}

type Event struct {
	At      time.Time `json:"time"`
	Run     string    `json:"run"`
	Step    string    `json:"step"`
	Status  string    `json:"status"`
	Attempt int       `json:"attempt"`
}

func (s *Store) save(r *Run, ev *Event) error {
	tx, e := s.db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	b, _ := json.Marshal(s.State)
	if _, e = tx.Exec("REPLACE INTO environment VALUES ('state',?)", b); e != nil {
		return e
	}
	if r != nil {
		b, _ = json.Marshal(r)
		if _, e = tx.Exec("REPLACE INTO runs VALUES (?,?)", r.ID, b); e != nil {
			return e
		}
	}
	if ev != nil {
		b, _ = json.Marshal(ev)
		if _, e = tx.Exec("INSERT INTO events VALUES (?,?)", ev.Run, b); e != nil {
			return e
		}
	}
	return tx.Commit()
}
func (s *Store) Logs(id string) ([]Event, error) {
	rows, e := s.db.Query("SELECT data FROM events WHERE run=? ORDER BY rowid", id)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	var list []Event
	for rows.Next() {
		var b []byte
		var ev Event
		if e = rows.Scan(&b); e != nil {
			return nil, e
		}
		if e = json.Unmarshal(b, &ev); e != nil {
			return nil, e
		}
		list = append(list, ev)
	}
	if len(list) == 0 {
		return nil, errors.New("unknown run")
	}
	return list, rows.Err()
}

// Abandon releases a stranded run only after the operator has checked the
// remote effects. It neither assumes success nor rolls back remote changes.
func (s *Store) Abandon(id, approval string) error {
	r, e := s.LoadRun(id)
	if e != nil {
		return e
	}
	if id != s.Active || approval != r.Approved || approval == "" {
		return errors.New("active run and original approval digest required")
	}
	s.Generation++
	s.Active = ""
	r.Status = "abandoned"
	return s.save(&r, &Event{At: time.Now().UTC(), Run: id, Status: r.Status})
}

// CheckpointPlugin keeps the plugin away from SQLite. Each completed action
// commits its identity bindings together with the corresponding audit event.
func (s *Store) CheckpointPlugin(run, step, status string, state json.RawMessage) error {
	if len(state) > 0 {
		s.Plugin = state
	}
	s.Generation++
	return s.save(nil, &Event{At: time.Now().UTC(), Run: run, Step: step, Status: status})
}
