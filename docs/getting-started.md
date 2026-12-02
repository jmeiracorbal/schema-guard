# Getting started

The commands and output below come from [`examples/payments/run.sh`](../examples/payments/run.sh). It needs Docker and Go and starts a temporary PostgreSQL container:

```sh
./examples/payments/run.sh
```

The example has a `payments` supertype and three subtypes (`card`, `transfer`, `cash`). The database defines that structure; files in your repository declare the audit rules.

## The two questions

| Command | Question | Needs |
| --- | --- | --- |
| `check` | Did the schema change since I last approved it? | an approved snapshot |
| `audit` | Does the database satisfy the rules my project declares? | a rules file |

`check` catches structural changes, whether intended or not. `audit` checks project rules, including row-level invariants that a schema snapshot cannot capture.

All commands read the connection string from `SCHEMA_GUARD_DSN` (never from arguments) and only read from the database.

## 1. Approve the current schema

Apply your migrations to a database, then capture the schema as JSON and commit it:

```sh
export SCHEMA_GUARD_DSN='postgres://user:password@host:5432/db?sslmode=disable'
schema-guard snapshot --engine postgresql --schema public --output schema/expected.json
```

The file is the approved state of the schema (tables, columns, indexes and constraints, including PostgreSQL constraint triggers). It is canonical and sorted, so it diffs well in review.

## 2. Check that nothing drifted

```
$ schema-guard check --engine postgresql --schema public --expected expected.json
No schema drift detected.
(exit 0)
```

Exit `0` means no drift, `2` drift, `1` a failure to run (bad arguments, unreachable database).

## 3. Write the rules of your project

A rules file lists what must hold. The two kinds of rule are:

- `supertype_subtype`: built in, checks the structure of a hierarchy (PostgreSQL only).
- `sql`: your own query. It returns the rows that break the invariant, as columns `subject` and `detail`. No rows means the rule passes.

[`examples/payments/audit/rules.yml`](../examples/payments/audit/rules.yml):

```yaml
version: 1
rules:
  - name: payments-hierarchy
    severity: error
    supertype_subtype:
      schema: public
      naming: "{base}_{kind}"
      hierarchies:
        - base: payments
          key: id
          kind: kind
          subtypes: [card, transfer, cash]

  - name: payments-without-subtype
    severity: error
    sql:
      file: sql/payments_without_subtype.sql
      reads: data

  - name: large-cash-payments
    severity: warning
    sql:
      file: sql/large_cash_payments.sql
      reads: data
```

Declare `reads: data` when the query reads rows and `reads: metadata` when it only reads the catalog; data rules run only with `--allow-data`. `severity: warning` is reported but never fails the run.

```
$ schema-guard audit --engine postgresql --schema public --rules audit/rules.yml --allow-data
Audit passed: 3 rule(s), 0 error(s), 1 warning(s)
[warning] large-cash-payments: 1 violation(s)
  - 3: cash payment of 12000.00
(exit 0)
```

Rules are validated before touching the database, so typos and unknown fields can be reported without a connection. SQL query results are checked for the required columns when the rule runs.

## 4. Evolve the schema

A migration that adds a column is a change, so `check` reports it until you approve it again:

```
$ schema-guard check --engine postgresql --schema public --expected expected.json
Schema drift detected: 1 change(s)
added column public.payments.currency
(exit 2)
```

If the change is intended, regenerate the snapshot in the same commit as the migration. The diff of `expected.json` is what a reviewer reads:

```sh
schema-guard snapshot --engine postgresql --schema public --output schema/expected.json
```

## 5. Check drift and rule violations

A disabled guard trigger lets a bad row through. `check` sees the disabled constraint trigger; `audit` sees the row it would have rejected:

```
$ schema-guard check ...
Schema drift detected: 1 change(s)
modified constraint public.payments.payments_has_subtype
(exit 2)

$ schema-guard audit ...
Audit failed: 3 rule(s), 1 error(s), 1 warning(s)
[error] payments-without-subtype: 1 violation(s)
  - 4: payment of kind card has 0 subtype row(s), expected 1
(exit 2)
```

Replacing a foreign key with one that lacks `ON DELETE CASCADE` breaks the hierarchy. `check` reports the modified constraint and `audit` explains the violation:

```json
{
  "name": "payments-hierarchy",
  "type": "supertype_subtype",
  "severity": "error",
  "violation_count": 1,
  "violations": [
    {
      "subject": "payments_card",
      "detail": "foreign key \"payments_card_id_kind_fkey\" to \"payments\" is ON DELETE NO ACTION; a subtype row must follow its base row (CASCADE)"
    }
  ]
}
```

(`--format json` gives this stable shape for tooling; the default is text.)

## 6. Run it in CI

CI starts a database from your migrations, then runs both commands with the published image. The image has no shell and reads the DSN from the environment:

```sh
docker run --rm --network host \
  -e SCHEMA_GUARD_DSN \
  -v "$PWD/schema:/workspace/schema:ro" \
  ghcr.io/jmeiracorbal/schema-guard:<version> \
  check --engine postgresql --schema public --expected /workspace/schema/expected.json --format text

docker run --rm --network host \
  -e SCHEMA_GUARD_DSN \
  -v "$PWD/audit:/workspace/audit:ro" \
  ghcr.io/jmeiracorbal/schema-guard:<version> \
  audit --engine postgresql --schema public --rules /workspace/audit/rules.yml --allow-data --format text
```

`check` exits `2` for drift; `audit` exits `2` when an error rule has violations. Pin a version tag so a new release does not change your pipeline without a version update.

## Good practice

- Run `audit` against a database built from migrations (and seeds, if your rules read data) to check them before deployment.
- Connect with a role that can only read, even though schema-guard enforces a read-only boundary.
- Review a rules file like code: a `sql` rule runs with your database account.
- Declare `reads: data` when a rule reads rows; schema-guard cannot verify what a query touches.

See the [README](../README.md#audit-rules) for the full rules reference and the list of guarantees.
