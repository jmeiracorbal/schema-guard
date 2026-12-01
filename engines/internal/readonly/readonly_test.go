package readonly

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
)

func openSQLite(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(filepath.Join(t.TempDir(), "app.sqlite")))
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	if _, err := db.Exec(`CREATE TABLE items (id INTEGER PRIMARY KEY, label TEXT);
		INSERT INTO items (id, label) VALUES (1, 'a'), (2, NULL), (3, 'c'), (4, 'd'), (5, 'e')`); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestRunLimitsRowsAndCountsAll(t *testing.T) {
	db := openSQLite(t)
	result, err := Run(context.Background(), db, QueryOnly, "SELECT id, label FROM items ORDER BY id", 2)
	if err != nil {
		t.Fatal(err)
	}
	if result.Total != 5 || len(result.Rows) != 2 || strings.Join(result.Columns, ",") != "id,label" {
		t.Fatalf("unexpected result: %+v", result)
	}
	if *result.Rows[0][1] != "a" {
		t.Fatalf("unexpected cell: %q", *result.Rows[0][1])
	}
	result, err = Run(context.Background(), db, QueryOnly, "SELECT label FROM items WHERE id = 2", 10)
	if err != nil || result.Rows[0][0] != nil {
		t.Fatalf("NULL must stay nil: %+v, %v", result, err)
	}
}

func TestRunWithZeroLimitKeepsNoRows(t *testing.T) {
	db := openSQLite(t)
	result, err := Run(context.Background(), db, QueryOnly, "SELECT id FROM items", 0)
	if err != nil || result.Total != 5 || len(result.Rows) != 0 {
		t.Fatalf("unexpected: %+v, %v", result, err)
	}
}

func TestQueryOnlyRefusesWritesAndRestoresTheConnection(t *testing.T) {
	db := openSQLite(t)
	for _, statement := range []string{
		"DROP TABLE items",
		"DELETE FROM items",
		"INSERT INTO items (id, label) VALUES (9, 'x')",
		"CREATE TABLE other (id INTEGER)",
	} {
		if _, err := Run(context.Background(), db, QueryOnly, statement, 1); err == nil {
			t.Fatalf("%q must be refused", statement)
		}
	}
	var count int
	if err := db.QueryRow("SELECT count(*) FROM items").Scan(&count); err != nil || count != 5 {
		t.Fatalf("data must be untouched: %d, %v", count, err)
	}
	if _, err := db.Exec("INSERT INTO items (id, label) VALUES (6, 'f')"); err != nil {
		t.Fatalf("query_only must be switched off again: %v", err)
	}
}

func TestRunRejectsInvalidArguments(t *testing.T) {
	db := openSQLite(t)
	if _, err := Run(context.Background(), db, QueryOnly, "SELECT 1", -1); err == nil {
		t.Fatal("negative limit must be rejected")
	}
	if _, err := Run(context.Background(), db, Mode(99), "SELECT 1", 1); err == nil {
		t.Fatal("unknown mode must be rejected")
	}
	if _, err := Run(context.Background(), db, QueryOnly, "SELECT * FROM missing", 1); err == nil {
		t.Fatal("a failing query must return its error")
	}
}
