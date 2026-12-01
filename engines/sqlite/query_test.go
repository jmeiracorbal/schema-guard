package sqlite

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
)

func TestSingleStatement(t *testing.T) {
	cases := []struct {
		script string
		want   bool
	}{
		{"SELECT 1", true},
		{"SELECT 1;", true},
		{"SELECT 1;;  ", true},
		{"SELECT 1; -- done", true},
		{"SELECT 1; /* done */", true},
		{"-- note; with semicolon\nSELECT 1", true},
		{"SELECT 1 /* ; */", true},
		{"SELECT ';' AS x", true},
		{"SELECT 'it''s; fine' AS x", true},
		{`SELECT ";" FROM t`, true},
		{"SELECT `a;b` FROM t", true},
		{"SELECT [a;b] FROM t", true},
		{"SELECT 1 /* never closed ;", true},
		{"SELECT 1; SELECT 2", false},
		{"SELECT 1;SELECT 2", false},
		{"PRAGMA query_only = OFF; DROP TABLE items", false},
		{"SELECT 1; /* c */ DROP TABLE t", false},
		{"SELECT 1 -- ;\n; DROP TABLE t", false},
		{"SELECT 1;\n'x'", false},
		{"SELECT 'a'; \"b\"", false},
		{"SELECT 'it''s'; DROP TABLE t", false},
	}
	for _, c := range cases {
		if got := singleStatement(c.script); got != c.want {
			t.Errorf("%q: got %v, want %v", c.script, got, c.want)
		}
	}
}

func TestQueryRefusesSeveralStatementsAndKeepsTheData(t *testing.T) {
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(filepath.Join(t.TempDir(), "app.sqlite")))
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	if _, err := db.Exec("CREATE TABLE items (id INTEGER PRIMARY KEY); INSERT INTO items VALUES (1), (2)"); err != nil {
		t.Fatal(err)
	}
	inspector, err := New(db, Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, script := range []string{
		"PRAGMA query_only = OFF; DROP TABLE items",
		"SELECT 1; DELETE FROM items",
	} {
		if _, err := inspector.Query(context.Background(), script, 1); err == nil || !strings.Contains(err.Error(), "single statement") {
			t.Fatalf("%q must be refused: %v", script, err)
		}
	}
	var count int
	if err := db.QueryRow("SELECT count(*) FROM items").Scan(&count); err != nil || count != 2 {
		t.Fatalf("data must be untouched: %d, %v", count, err)
	}
	result, err := inspector.Query(context.Background(), "SELECT id AS subject FROM items ORDER BY id;", 5)
	if err != nil || result.Total != 2 {
		t.Fatalf("a single statement must still run: %+v, %v", result, err)
	}
}
