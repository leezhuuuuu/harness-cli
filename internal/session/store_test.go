package session

import (
	"fmt"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
)

func TestIndependentWritersAndIdentity(t *testing.T) {
	dir := t.TempDir()
	s := Store{filepath.Join(dir, "state", "sessions.db")}
	if rows, err := s.List("", ""); err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if err := s.Put([]Record{{Agent: "test", ID: strconv.Itoa(i), Cwd: dir}}); err != nil {
				t.Error(err)
			}
		}(i)
	}
	wg.Wait()
	prev := Record{Agent: "other", ID: "0", Cwd: dir, Title: "latest", Updated: "2026-01-01T02:00:00Z"}
	if err := s.Put([]Record{prev}); err != nil {
		t.Fatal(err)
	}
	stale := prev
	stale.Title = "stale"
	stale.Updated = "2025-12-31T15:00:00-10:00"
	if err := s.Put([]Record{stale}); err != nil {
		t.Fatal(err)
	}
	got, ok, err := s.Get("other", "0")
	if !ok || err != nil || got.Title != "latest" {
		t.Fatal(got, ok, err)
	}
	rows, err := s.List("", "")
	if err != nil || len(rows) != 13 {
		t.Fatal(len(rows), err)
	}
}
func BenchmarkLocate10000(b *testing.B) {
	dir := b.TempDir()
	s := Store{filepath.Join(dir, "sessions.db")}
	rows := make([]Record, 10000)
	for i := range rows {
		rows[i] = Record{Agent: "sample", ID: fmt.Sprintf("id-%05d", i), Cwd: dir}
	}
	if err := s.Put(rows); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, ok, err := s.Get("sample", "id-05555"); !ok || err != nil {
			b.Fatal(err)
		}
	}
}
