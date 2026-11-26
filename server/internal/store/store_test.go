package store_test

import (
	"testing"

	"croon/server/internal/store"
)

func TestOpenCreatesSchema(t *testing.T) {
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer db.Close()

	want := []string{
		"members", "sources", "collections", "works",
		"tracks", "labels", "work_labels", "listening",
	}
	for _, table := range want {
		var name string
		err := db.QueryRow(
			`SELECT name FROM sqlite_master WHERE type = 'table' AND name = ?`, table,
		).Scan(&name)
		if err != nil {
			t.Errorf("table %q missing: %v", table, err)
		}
	}
}

func TestOpenIsIdempotent(t *testing.T) {
	dir := t.TempDir()

	first, err := store.Open(dir)
	if err != nil {
		t.Fatalf("first open: %v", err)
	}
	var afterFirst int
	if err := first.QueryRow(`SELECT COUNT(1) FROM schema_migrations`).Scan(&afterFirst); err != nil {
		t.Fatalf("count after first open: %v", err)
	}
	first.Close()

	if afterFirst == 0 {
		t.Fatal("no migrations were applied")
	}

	second, err := store.Open(dir)
	if err != nil {
		t.Fatalf("second open should reuse existing db: %v", err)
	}
	defer second.Close()

	var afterSecond int
	if err := second.QueryRow(`SELECT COUNT(1) FROM schema_migrations`).Scan(&afterSecond); err != nil {
		t.Fatalf("count after second open: %v", err)
	}
	if afterSecond != afterFirst {
		t.Fatalf("migrations re-applied on reopen: %d -> %d", afterFirst, afterSecond)
	}
}
