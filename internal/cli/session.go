package cli

import (
	"context"
	"database/sql"
	"fmt"

	_ "github.com/go-sql-driver/mysql"
	_ "github.com/lib/pq"
	_ "github.com/microsoft/go-mssqldb"
	_ "modernc.org/sqlite"

	"github.com/jmeiracorbal/schema-guard/engines/mariadb"
	"github.com/jmeiracorbal/schema-guard/engines/mysql"
	"github.com/jmeiracorbal/schema-guard/engines/postgres"
	"github.com/jmeiracorbal/schema-guard/engines/sqlite"
	"github.com/jmeiracorbal/schema-guard/engines/sqlserver"
	"github.com/jmeiracorbal/schema-guard/internal/domain"
	"github.com/jmeiracorbal/schema-guard/schema"
)

// adapter is what every engine offers: structural inspection and read-only queries.
type adapter interface {
	domain.Inspector
	domain.Querier
}

// connection is one open database and the adapter configured on it.
type connection struct {
	db        *sql.DB
	engine    schema.Engine
	inspector adapter
}

func (c *connection) close() { _ = c.db.Close() }

func connect(ctx context.Context, engine schema.Engine, dsn string, schemas []string) (*connection, error) {
	driver := string(engine)
	switch engine {
	case schema.PostgreSQL:
		driver = "postgres"
	case schema.MariaDB:
		driver = "mysql"
	}
	db, err := sql.Open(driver, dsn)
	if err != nil {
		return nil, fmt.Errorf("initialize database connection: %w", err)
	}
	if engine == schema.SQLite {
		// Named attached databases and in-memory connections are connection-local.
		db.SetMaxOpenConns(1)
	}
	if err := db.PingContext(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("database connectivity: %w", err)
	}
	var inspector adapter
	switch engine {
	case schema.PostgreSQL:
		inspector, err = postgres.New(db, postgres.Options{Schemas: schemas})
	case schema.MySQL:
		inspector, err = mysql.New(db, mysql.Options{Schemas: schemas})
	case schema.MariaDB:
		inspector, err = mariadb.New(db, mariadb.Options{Schemas: schemas})
	case schema.SQLite:
		inspector, err = sqlite.New(db, sqlite.Options{Schemas: schemas})
	case schema.SQLServer:
		inspector, err = sqlserver.New(db, sqlserver.Options{Schemas: schemas})
	}
	if err != nil {
		db.Close()
		return nil, fmt.Errorf("configure %s inspector: %w", engine, err)
	}
	return &connection{db: db, engine: engine, inspector: inspector}, nil
}
