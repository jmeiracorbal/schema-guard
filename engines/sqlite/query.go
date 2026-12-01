package sqlite

import (
	"context"
	"errors"

	"github.com/jmeiracorbal/schema-guard/engines/internal/readonly"
	"github.com/jmeiracorbal/schema-guard/internal/domain"
)

var _ domain.Querier = (*Inspector)(nil)

// Query runs one caller-supplied statement on a connection with query_only
// enabled. A script with several statements is refused: the driver would run
// all of them, including one that switches query_only off.
func (i *Inspector) Query(ctx context.Context, query string, limit int) (domain.Result, error) {
	if !singleStatement(query) {
		return domain.Result{}, errors.New("sqlite: the query must be a single statement")
	}
	return readonly.Run(ctx, i.db, readonly.QueryOnly, query, limit)
}
