//go:build integration

package mariadb_test

import (
	"context"
	"database/sql"
	"os"
	"testing"
	"time"

	_ "github.com/go-sql-driver/mysql"
	"github.com/jmeiracorbal/schema-guard/engines/mariadb"
)

func TestQueryIsReadOnly(t *testing.T) {
	dsn := os.Getenv("SCHEMA_GUARD_MARIADB_DSN")
	if dsn == "" {
		t.Fatal("SCHEMA_GUARD_MARIADB_DSN must target an isolated database")
	}
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	for _, statement := range []string{
		"DROP TABLE IF EXISTS sg_query_victim",
		"DROP TABLE IF EXISTS sg_query_created",
		"CREATE TABLE sg_query_victim (id INT PRIMARY KEY)",
		"INSERT INTO sg_query_victim VALUES (1), (2)",
	} {
		if _, err := db.ExecContext(ctx, statement); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		_, _ = db.Exec("DROP TABLE IF EXISTS sg_query_victim")
		_, _ = db.Exec("DROP TABLE IF EXISTS sg_query_created")
	})
	inspector, err := mariadb.New(db, mariadb.Options{})
	if err != nil {
		t.Fatal(err)
	}

	result, err := inspector.Query(ctx, "SELECT id AS subject, 'x' AS detail FROM sg_query_victim ORDER BY id", 1)
	if err != nil || result.Total != 2 || len(result.Rows) != 1 || *result.Rows[0][0] != "1" {
		t.Fatalf("a read must work and respect the limit: %+v, %v", result, err)
	}

	// DDL commits implicitly, so a READ ONLY transaction would let it through.
	for _, statement := range []string{
		"DROP TABLE sg_query_victim",
		"TRUNCATE TABLE sg_query_victim",
		"DELETE FROM sg_query_victim",
		"CREATE TABLE sg_query_created (id INT)",
		"SELECT 1; DROP TABLE sg_query_victim",
	} {
		if _, err := inspector.Query(ctx, statement, 1); err == nil {
			t.Errorf("%q must be refused", statement)
		}
	}
	var rows, created int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM sg_query_victim").Scan(&rows); err != nil || rows != 2 {
		t.Fatalf("data must be untouched: %d, %v", rows, err)
	}
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM information_schema.tables WHERE table_name = 'sg_query_created' AND table_schema = DATABASE()").Scan(&created); err != nil || created != 0 {
		t.Fatalf("no table may be created: %d, %v", created, err)
	}
	// The read-only session must not leak into the pool.
	if _, err := db.ExecContext(ctx, "INSERT INTO sg_query_victim VALUES (3)"); err != nil {
		t.Fatalf("the pool must stay writable for other callers: %v", err)
	}
}
