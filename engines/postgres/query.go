package postgres

import (
	"context"

	"github.com/jmeiracorbal/schema-guard/engines/internal/readonly"
	"github.com/jmeiracorbal/schema-guard/internal/domain"
)

var _ domain.Querier = (*Inspector)(nil)

// Query runs one caller-supplied query in a READ ONLY transaction.
func (i *Inspector) Query(ctx context.Context, query string, limit int) (domain.Result, error) {
	return readonly.Run(ctx, i.db, readonly.Transaction, query, limit)
}
