package mysqlcatalog

import (
	"context"

	"github.com/jmeiracorbal/schema-guard/engines/internal/readonly"
	"github.com/jmeiracorbal/schema-guard/internal/domain"
)

var _ domain.Querier = (*Inspector)(nil)

// Query runs one caller-supplied query in a session whose default is READ ONLY.
// A READ ONLY transaction would not do: MySQL and MariaDB DDL commits implicitly.
func (i *Inspector) Query(ctx context.Context, query string, limit int) (domain.Result, error) {
	return readonly.Run(ctx, i.db, readonly.Session, query, limit)
}
