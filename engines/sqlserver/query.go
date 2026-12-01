package sqlserver

import (
	"context"
	"fmt"

	"github.com/jmeiracorbal/schema-guard/internal/domain"
)

var _ domain.Querier = (*Inspector)(nil)

// Query is unsupported: SQL Server has no read-only transaction, so the
// database cannot be made to refuse writes from caller-supplied SQL.
func (*Inspector) Query(context.Context, string, int) (domain.Result, error) {
	return domain.Result{}, fmt.Errorf("sqlserver: %w", domain.ErrReadOnlyUnsupported)
}
