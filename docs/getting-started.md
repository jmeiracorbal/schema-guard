# Getting started

This guide takes a project from nothing to schema-guard running in CI. Every command and output below comes from a real run of [`examples/payments/run.sh`](../examples/payments/run.sh), which you can execute yourself (it needs Docker and Go and uses a throwaway PostgreSQL):

```sh
./examples/payments/run.sh
```

The example is a `payments` supertype with three subtypes (`card`, `transfer`, `cash`). schema-guard knows nothing about it: the structure comes from your database and the rules from files in your repository.

## The two questions

| Command | Question | Needs |
| --- | --- | --- |
| `check` | Did the schema change since I last approved it? | an approved snapshot |
| `audit` | Does the database satisfy the rules my project declares? | a rules file |

They complement each other. `check` catches any structural change, intended or not. `audit` catches violations `check` cannot see, such as rows that break an invariant, and states rules in terms of intent rather than of the current shape.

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
- `sql`: your own query. It returns the rows that **break** the invariant, as columns `subject` and `detail`. No rows means the rule passes.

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

The warning is listed and the run still passes. Rules are validated before touching the database, so you can edit them without a connection and get errors for typos, unknown fields and queries that break the column contract.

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

If it is not intended, `check` just did its job.

## 5. See it catch real problems

**A guard disabled and a bad row inserted.** `check` sees the disabled constraint trigger; `audit` sees the row it would have rejected:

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

**A foreign key replaced by one without `ON DELETE CASCADE`.** `check` reports it as a modified constraint and `audit` explains why it breaks the hierarchy:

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

Either command exits `2` when it finds something, which fails the job. Pin a version tag rather than `latest` so a new release never changes your pipeline silently.

## Good practice

- Run `audit` against a database built from migrations (and seeds, if your rules read data). It validates the project, not production.
- Connect with a role that can only read. The read-only boundary schema-guard enforces is defence in depth, not access control.
- Review a rules file like code: a `sql` rule runs with your database account.
- Keep `reads` honest. schema-guard cannot verify what a query touches.

See the [README](../README.md#audit-rules) for the full rules reference and the list of guarantees.
