package sqlserver

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	_ "github.com/microsoft/go-mssqldb"

	"github.com/jmeiracorbal/schema-guard/internal/domain"
)

func TestQueryIsUnsupported(t *testing.T) {
	// sql.Open does not connect: the refusal must come before any database access.
	db, err := sql.Open("sqlserver", "sqlserver://user:password@127.0.0.1:1?database=master")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	inspector, err := New(db, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := inspector.Query(context.Background(), "SELECT 1", 1); !errors.Is(err, domain.ErrReadOnlyUnsupported) {
		t.Fatalf("custom SQL must be refused on SQL Server, got %v", err)
	}
}
