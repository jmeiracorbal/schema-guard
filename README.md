# schema-guard

[![CI](https://github.com/jmeiracorbal/schema-guard/actions/workflows/ci.yml/badge.svg)](https://github.com/jmeiracorbal/schema-guard/actions/workflows/ci.yml)
[![Publish](https://github.com/jmeiracorbal/schema-guard/actions/workflows/release.yml/badge.svg?branch=main)](https://github.com/jmeiracorbal/schema-guard/actions/workflows/release.yml)
[![Engines](https://github.com/jmeiracorbal/schema-guard/actions/workflows/engines.yml/badge.svg)](https://github.com/jmeiracorbal/schema-guard/actions/workflows/engines.yml)
[![Go Reference](https://pkg.go.dev/badge/github.com/jmeiracorbal/schema-guard.svg)](https://pkg.go.dev/github.com/jmeiracorbal/schema-guard)
[![Go version](https://img.shields.io/badge/go-1.22%2B-00ADD8.svg)](go.mod)
[![Image: GHCR](https://img.shields.io/badge/image-ghcr.io-2088FF.svg)](https://github.com/jmeiracorbal/schema-guard/pkgs/container/schema-guard)
[![Read-only](https://img.shields.io/badge/database-read--only-success.svg)](#audit-guarantees)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

`schema-guard` is a read-only database schema drift detector and auditor written in Go. It captures deterministic schema snapshots and compares a live database against an expected snapshot committed to a repository. It also audits a database against rules the project owns (see [Audit rules](#audit-rules)). It does **not** generate or run database migrations.

## Supported databases

| Database | Metadata source | Tested version |
| --- | --- | --- |
| PostgreSQL | `pg_catalog` | 14, 17 |
| MySQL | `information_schema` | 8.4 |
| MariaDB | `information_schema` | 11.4 |
| SQLite | `sqlite_schema`, `PRAGMA` | 3.37+ |
| SQL Server | `sys.*` | 2022 |

The five database adapters, their native catalog queries and integration fixtures live under `engines/`; the shared structural model remains separate.

All five adapters produce typed structural snapshots. Engines are compared only with snapshots from the **same** database engine. Queries are held in separate `.sql` files, with no regex DDL parser or cross-engine translation.

## Run in CI using the OCI image

Every successful push to `main` publishes a new OCI image to `ghcr.io/jmeiracorbal/schema-guard:latest` and an immutable `sha-<40-character commit SHA>` tag for `linux/amd64` and `linux/arm64`. Use `:latest` to track the current validated `main` build, or the SHA tag for reproducible deployments. SemVer tags such as `v1.0.0` additionally publish `:v1.0.0` and a GitHub Release. SemVer releases are not automatically incremented on each commit. The repository/package access settings determine who can pull the image; private packages require registry authentication.

Commit a canonical snapshot to your application repository and compare your running schema against it:

```sh
export SCHEMA_GUARD_DSN='postgres://user:password@database:5432/app?sslmode=verify-full'

docker run --rm --network host \
  -e SCHEMA_GUARD_DSN \
  -v "$PWD/schema:/workspace/schema:ro" \
  ghcr.io/jmeiracorbal/schema-guard:latest \
  check --engine postgresql --schema public \
  --expected /workspace/schema/expected.json --format json
```

In GitHub Actions, load `SCHEMA_GUARD_DSN` from a repository secret, expose the expected file with a read-only mount, and execute this command in a job. The image has no shell, runs as a non-root user, and includes certificates for TLS connections. Use a database account with only the metadata permissions the engine requires. For a remote database, omit `--network host` when normal container networking can reach it. On Linux runners, `--network host` permits connections to services bound on the runner's loopback interface.

### Exit codes

| Exit | Meaning |
| --- | --- |
| `0` | Inspection succeeded; no differences (or snapshot captured) |
| `1` | Invalid arguments, connection failure, invalid snapshot or other error |
| `2` | Structural drift found, or an audit rule with severity `error` was violated |

A workflow step normally fails on exit `2`. With `--format json`, `check` emits stable keys: `drift`, `change_count`, `expected_sha256`, `actual_sha256`, and typed `changes` (before/after values).

## CLI usage

The command-line tool is available inside the OCI image, or directly from source:

```sh
go run ./cmd/schema-guard version
```

Capture the approved state. Database credentials are read **only** from `SCHEMA_GUARD_DSN`, not from command-line arguments:

```sh
schema-guard snapshot --engine postgresql --schema public --output schema/expected.json
schema-guard check --engine postgresql --schema public --expected schema/expected.json --format text
```

Without `--output`, `snapshot` prints canonical JSON to standard output. `--schema` is repeatable; defaults depend on the engine (SQLite uses `main`). `check` accepts `--format text` (default) or `--format json`. All commands accept `--timeout` (default `2m`). File snapshots are written atomically with restrictive permissions. For SQLite, use a read-only URI such as `file:/workspace/data/app.sqlite?mode=ro`; mount the database directory read-only.

For other engines, supply their native driver DSNs through `SCHEMA_GUARD_DSN`: MySQL/MariaDB (`go-sql-driver/mysql` format), SQLite (`modernc.org/sqlite` URI), SQL Server (`go-mssqldb` URL), or PostgreSQL (`lib/pq` URL). Never commit database credentials or embed them in snapshots.

## Audit rules

New to schema-guard? The [getting started guide](docs/getting-started.md) walks through the whole workflow with a runnable example (`examples/payments`).

`check` answers whether the database still matches an approved snapshot. `audit` answers whether it satisfies rules that your project declares, so each project keeps its own invariants while schema-guard runs and validates them.

```sh
schema-guard audit --engine postgresql --rules database/audit/rules.yml --format json
```

Add `--allow-data` to run rules that read row data (see below). `--format text` (default) or `json`, and `--timeout`, work as in `check`. Rules are validated before anything touches the database: a broken rules file needs neither a DSN nor a connection.

### Rules file

```yaml
version: 1
rules:
  - name: hierarchies
    severity: error                 # error | warning, always explicit
    supertype_subtype:              # built-in rule, evaluated on the schema snapshot
      schema: public
      naming: "{base}_{kind}"       # subtype table name; needs {base} and {kind}
      hierarchies:
        - base: payments
          key: id                   # primary key of every subtype and key of the foreign key
          kind: kind                # discriminator column
          subtypes: [card, transfer, cash]

  - name: payments-without-subtype
    severity: error
    sql:                            # your own query, in a file next to the rules
      file: sql/payments_without_subtype.sql
      reads: data                   # metadata | data
```

Rule names are unique and use lowercase letters, digits, `-` and `_`. Unknown fields are rejected. `file` paths are relative to the rules file and cannot leave its directory.

### `supertype_subtype`

For each hierarchy it requires: a base table with the key and kind columns; one subtype table per declared kind whose primary key is exactly the key; a foreign key from the subtype to the base that maps the key and the kind columns and is `ON DELETE CASCADE`; and a `CHECK` that pins the subtype's kind to its own kind. It forbids any `CHECK` on the base that ties another column to the kind (a column that depends on the kind belongs in its subtype), and any table that references the base by key and kind without being declared in `subtypes`.

It needs the columns each `CHECK` constraint touches, which only PostgreSQL reports, so it is **PostgreSQL only** and fails explicitly on other engines. The check on the kind compares quoted literals; it does not parse the expression.

### `sql`

The query lists the rows that break an invariant: **no rows means the rule passes**. It must return exactly the columns `subject` and `detail`, otherwise the run fails with exit `1`:

```sql
SELECT i.name AS subject, 'item has no subtype row' AS detail
FROM items i
WHERE NOT EXISTS (SELECT 1 FROM items_a a WHERE a.id = i.id)
  AND NOT EXISTS (SELECT 1 FROM items_b b WHERE b.id = i.id)
```

`reads` is mandatory and is the rule author's declaration: schema-guard cannot verify what a query touches. A rule that declares `data` runs only with `--allow-data`; without the flag the run stops before executing any rule. A query that reads rows while declaring `metadata` is not detected, so treat the declaration as part of the rule's review. Unqualified table names resolve through the connection's default search path.

The query runs behind a boundary the database enforces, and must be a single statement: PostgreSQL and MySQL/MariaDB refuse a script holding several when it is prepared, and the SQLite adapter checks it itself because its driver would run them all (including `PRAGMA query_only = OFF`):

| Engine | Boundary |
| --- | --- |
| PostgreSQL | `READ ONLY` transaction |
| MySQL, MariaDB | session default `READ ONLY` on a dedicated connection, discarded afterwards (a `READ ONLY` transaction is not enough: DDL commits implicitly and escapes it) |
| SQLite | `PRAGMA query_only` on a dedicated connection, plus a lexical single-statement check |
| SQL Server | unsupported: it has no read-only transaction, so `sql` rules fail explicitly |

This is defence in depth, not a substitute for access control: a rules file is code that runs with your database account, so review it like code and connect with a role that can only read.

### Report and severity

A rule with severity `error` fails the run (exit `2`) when it has violations; `warning` rules are reported and never fail it. With `--format json` the report has stable keys: `ok`, `error_count`, `warning_count` and `rules`, each with `name`, `type`, `severity`, `violation_count` and `violations` (`subject`, `detail`). At most 100 violations are listed per rule; `violation_count` is always exact.

### Audit guarantees

What `audit` enforces in code, and how each guarantee is verified. Integration tests run against real databases (PostgreSQL 14 and 17, MySQL 8.4, MariaDB 11.4, SQLite).

| Guarantee | Enforced by | Verified |
| --- | --- | --- |
| PostgreSQL queries cannot write | `READ ONLY` transaction | Integration: `CREATE`, `DELETE` and `DROP` are refused |
| MySQL and MariaDB queries cannot write | Session-level `READ ONLY` on a dedicated connection, discarded afterwards | Integration: `DROP`, `TRUNCATE`, `DELETE` and `CREATE` are refused and the pool stays writable |
| SQLite queries cannot write | `PRAGMA query_only` plus a lexical single-statement check | Unit and integration: 21 lexical cases, data left untouched |
| One statement per rule | Prepared statement (PostgreSQL, MySQL, MariaDB); lexical check (SQLite) | Integration: `COMMIT; CREATE …` and `SELECT 1; DROP …` are refused |
| SQL Server never runs `sql` rules | Explicit `ErrReadOnlyUnsupported` | Unit only: no SQL Server instance in the test matrix |
| `supertype_subtype` only on PostgreSQL | Preflight, before any rule runs | Unit and integration |
| Data rules need `--allow-data` | Preflight, before any rule runs | Unit and CLI tests |
| Violation list is capped, the count is exact | `MaxReported = 100`, exact `violation_count` | Unit and CLI tests |

Not guarantees:

- `reads` is a declaration by the rule author; schema-guard cannot verify what a query touches.
- The boundaries above bound what a query can change. They do not replace a database role limited to reading.

In GitHub Actions, mount the rules read-only next to the image, as for `check`:

```sh
docker run --rm --network host \
  -e SCHEMA_GUARD_DSN \
  -v "$PWD/database/audit:/workspace/audit:ro" \
  ghcr.io/jmeiracorbal/schema-guard:latest \
  audit --engine postgresql --schema public --rules /workspace/audit/rules.yml --allow-data --format json
```

## Go library

The adapters can also be used directly with an existing `*sql.DB` and a registered database driver:

```go
import (
    "context"
    "database/sql"

    "github.com/jmeiracorbal/schema-guard/diff"
    "github.com/jmeiracorbal/schema-guard/engines/postgres"
    "github.com/jmeiracorbal/schema-guard/schema"
)

func compare(ctx context.Context, db *sql.DB, expected schema.Snapshot) (diff.Result, error) {
    inspector, err := postgres.New(db, postgres.Options{Schemas: []string{"public"}})
    if err != nil {
        return diff.Result{}, err
    }
    actual, err := inspector.Inspect(ctx)
    if err != nil {
        return diff.Result{}, err
    }
    return diff.Compare(expected, actual)
}
```

Database adapters: `engines/postgres`, `engines/mysql`, `engines/mariadb`, `engines/sqlite`, and `engines/sqlserver`. Shared packages: `schema`, `snapshot`, and `diff`.

## Limitations

- `snapshot` and `check` inspect only structural metadata; no row data, procedures, views, events, policies, or standalone sequences. PostgreSQL constraint triggers (`CREATE CONSTRAINT TRIGGER`) are part of the snapshot as constraints of type `trigger`, because PostgreSQL registers them as constraints: a missing, changed or disabled one is drift. Ordinary triggers are not captured yet. Unsupported specialized structures fail explicitly where detected. `audit` reads row data only through `sql` rules that declare `reads: data`, and only with `--allow-data`.
- Schema comparison is not a migration planner. Snapshot comparison does not establish semantic equivalence of different native SQL expressions.
- Concurrent DDL in MySQL and MariaDB can prevent a perfectly atomic metadata capture; avoid schema modifications during inspection.
- SQLite retains native SQL definitions to detect changes in CHECK constraints and expression indexes where PRAGMA does not expose individual definitions.
- SQL Server inspection requires sufficient catalog visibility (typically `VIEW DEFINITION`). Database roles and access rights remain the caller's responsibility.
- Pull requests only validate the code and container; they cannot publish images. A successful push to `main` publishes `:latest` and `:sha-<commit>`; SemVer tag pushes publish versioned images and a GitHub Release. Publishing is blocked when CI fails.

## Development

Requires Go 1.22 or later.

```sh
go test -race -count=1 ./...
go vet ./...
go build ./cmd/schema-guard
```

Pull requests trigger one CI workflow covering formatting, module integrity, `go vet`, Staticcheck, race-enabled tests, an OCI smoke test, and the reusable **Engines** workflow. The database engines (PostgreSQL 14/17, MySQL 8.4, MariaDB 11.4, SQLite and SQL Server 2022) run in parallel. The CI workflow fails if **any** engine fails, and GHCR publishing can only start after the entire CI workflow passes. On each push to `main`, the publishing workflow runs the same checks before pushing a new `:latest` and immutable SHA-tagged image to GHCR. SemVer tags on commits reachable from `main` publish a version-tagged image and then create a GitHub Release; tagged releases do not overwrite the `:latest` build from `main`.
