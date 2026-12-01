package domain

import (
	"context"
	"errors"
)

// ErrReadOnlyUnsupported reports that an engine cannot make the database itself
// refuse writes for caller-supplied SQL. Such engines must not run custom SQL.
var ErrReadOnlyUnsupported = errors.New("the engine cannot enforce read-only execution of custom SQL")

// Result is the outcome of one Querier call. Rows holds at most the requested
// limit; Total counts every row the query returned. A nil cell is SQL NULL.
type Result struct {
	Columns []string
	Rows    [][]*string
	Total   int
}

// Querier runs one caller-supplied query inside a boundary that the database
// enforces as read-only. Implementations return ErrReadOnlyUnsupported, wrapped,
// when the engine offers no such boundary; they never fall back to running the
// query without it.
type Querier interface {
	Query(ctx context.Context, query string, limit int) (Result, error)
}
