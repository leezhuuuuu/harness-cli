// Package session indexes agent-owned session identities. Each write is a short
// transaction, so a slow prompt never holds a database lock.
package session

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	bolt "go.etcd.io/bbolt"
)

type Record struct {
	Agent   string `json:"agent"`
	ID      string `json:"sessionId"`
	Cwd     string `json:"cwd"`
	Title   string `json:"title,omitempty"`
	Updated string `json:"updatedAt,omitempty"`
}
type Store struct{ Path string }

var bucket = []byte("sessions.v1")

func (s Store) db(write bool, fn func(*bolt.Tx) error) error {
	if write {
		if err := os.MkdirAll(filepath.Dir(s.Path), 0700); err != nil {
			return err
		}
	}
	db, err := bolt.Open(s.Path, 0600, &bolt.Options{Timeout: 5 * time.Second, ReadOnly: !write})
	if !write && errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("open session index: %w", err)
	}
	defer db.Close()
	if write {
		return db.Update(fn)
	}
	return db.View(fn)
}
func key(agent, id string) []byte { return []byte(agent + "\x00" + id) }
func (s Store) Get(agent, id string) (r Record, found bool, err error) {
	err = s.db(false, func(tx *bolt.Tx) error {
		b := tx.Bucket(bucket)
		if b == nil {
			return nil
		}
		v := b.Get(key(agent, id))
		if v == nil {
			return nil
		}
		found = true
		return json.Unmarshal(v, &r)
	})
	return
}

func (s Store) Put(rows []Record) error {
	if len(rows) == 0 {
		return nil
	}
	return s.db(true, func(tx *bolt.Tx) error {
		b, err := tx.CreateBucketIfNotExists(bucket)
		if err != nil {
			return err
		}
		for _, row := range rows {
			if row.ID == "" || row.Agent == "" || !filepath.IsAbs(row.Cwd) {
				return fmt.Errorf("invalid session identity or work directory")
			}
			k := key(row.Agent, row.ID)
			if old := b.Get(k); old != nil {
				var prev Record
				if err = json.Unmarshal(old, &prev); err != nil {
					return err
				}
				if row.Title == "" {
					row.Title = prev.Title
				}
				if row.Updated == "" {
					row.Updated = prev.Updated
				}
				if row == prev {
					continue
				}
				// A delayed list response must not replace fresher metadata.
				if earlier(row.Updated, prev.Updated) {
					// List timestamps can precede the local prompt completion.
					// A late title still fills a missing-title placeholder.
					if prev.Title != "" || row.Title == "" {
						continue
					}
					prev.Title = row.Title
					row = prev
				}
			}
			data, err := json.Marshal(row)
			if err != nil {
				return err
			}
			if err = b.Put(k, data); err != nil {
				return err
			}
		}
		return nil
	})
}
func earlier(a, b string) bool {
	ta, ea := time.Parse(time.RFC3339Nano, a)
	tb, eb := time.Parse(time.RFC3339Nano, b)
	if ea == nil && eb == nil {
		return ta.Before(tb)
	}
	return a < b
}
func (s Store) List(agent, cwd string) ([]Record, error) {
	out := []Record{}
	err := s.db(false, func(tx *bolt.Tx) error {
		b := tx.Bucket(bucket)
		if b == nil {
			return nil
		}
		var prefix []byte
		if agent != "" {
			prefix = key(agent, "")
		}
		c := b.Cursor()
		for k, v := c.Seek(prefix); k != nil && bytes.HasPrefix(k, prefix); k, v = c.Next() {
			var r Record
			if err := json.Unmarshal(v, &r); err != nil {
				return err
			}
			if cwd == "" || filepath.Clean(r.Cwd) == cwd {
				out = append(out, r)
			}
		}
		return nil
	})
	sort.SliceStable(out, func(i, j int) bool { return earlier(out[j].Updated, out[i].Updated) })
	return out, err
}
