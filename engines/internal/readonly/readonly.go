// Package readonly runs caller-supplied queries behind a read-only boundary
// that the database enforces, shared by the engine adapters that support one.
package readonly

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"

	"github.com/jmeiracorbal/schema-guard/internal/domain"
)

// Mode selects how an engine enforces read-only execution.
type Mode int

const (
	// Transaction runs the query inside a READ ONLY transaction (PostgreSQL).
	Transaction Mode = iota
	// Session makes READ ONLY the default of a dedicated connection (MySQL and
	// MariaDB). A READ ONLY transaction is not enough there: DDL commits
	// implicitly and escapes it, whereas the session default refuses DDL too.
	Session
	// QueryOnly sets SQLite's query_only pragma on a dedicated connection.
	QueryOnly
)

type preparer interface {
	PrepareContext(ctx context.Context, query string) (*sql.Stmt, error)
}

// Run executes query and returns at most limit rows plus the total row count.
// The query is prepared first: the PostgreSQL and MySQL drivers then reject a
// script holding several statements instead of running the tail outside the
// read-only boundary. SQLite's driver does not, so its adapter checks first.
func Run(ctx context.Context, db *sql.DB, mode Mode, query string, limit int) (domain.Result, error) {
	if limit < 0 {
		return domain.Result{}, fmt.Errorf("row limit must not be negative")
	}
	switch mode {
	case Transaction:
		tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		if err != nil {
			return domain.Result{}, fmt.Errorf("begin read-only transaction: %w", err)
		}
		defer tx.Rollback()
		return collect(ctx, tx, query, limit)
	case Session:
		conn, err := db.Conn(ctx)
		if err != nil {
			return domain.Result{}, fmt.Errorf("acquire connection: %w", err)
		}
		// The connection is discarded, not pooled, so no session state outlives the query.
		defer discard(conn)
		if _, err := conn.ExecContext(ctx, "SET SESSION TRANSACTION READ ONLY"); err != nil {
			return domain.Result{}, fmt.Errorf("make the session read-only: %w", err)
		}
		return collect(ctx, conn, query, limit)
	case QueryOnly:
		conn, err := db.Conn(ctx)
		if err != nil {
			return domain.Result{}, fmt.Errorf("acquire connection: %w", err)
		}
		defer conn.Close()
		if _, err := conn.ExecContext(ctx, "PRAGMA query_only = ON"); err != nil {
			return domain.Result{}, fmt.Errorf("enable query_only: %w", err)
		}
		defer conn.ExecContext(context.WithoutCancel(ctx), "PRAGMA query_only = OFF")
		return collect(ctx, conn, query, limit)
	default:
		return domain.Result{}, fmt.Errorf("unknown read-only mode %d", mode)
	}
}

func discard(conn *sql.Conn) {
	_ = conn.Raw(func(any) error { return driver.ErrBadConn })
	_ = conn.Close()
}

func collect(ctx context.Context, q preparer, query string, limit int) (domain.Result, error) {
	statement, err := q.PrepareContext(ctx, query)
	if err != nil {
		return domain.Result{}, err
	}
	defer statement.Close()
	rows, err := statement.QueryContext(ctx)
	if err != nil {
		return domain.Result{}, err
	}
	defer rows.Close()
	columns, err := rows.Columns()
	if err != nil {
		return domain.Result{}, err
	}
	result := domain.Result{Columns: columns, Rows: [][]*string{}}
	cells := make([]sql.NullString, len(columns))
	targets := make([]any, len(columns))
	for n := range cells {
		targets[n] = &cells[n]
	}
	for rows.Next() {
		if err := rows.Scan(targets...); err != nil {
			return domain.Result{}, fmt.Errorf("scan row: %w", err)
		}
		result.Total++
		if len(result.Rows) >= limit {
			continue
		}
		row := make([]*string, len(columns))
		for n, cell := range cells {
			if cell.Valid {
				value := cell.String
				row[n] = &value
			}
		}
		result.Rows = append(result.Rows, row)
	}
	if err := rows.Err(); err != nil {
		return domain.Result{}, err
	}
	return result, nil
}
