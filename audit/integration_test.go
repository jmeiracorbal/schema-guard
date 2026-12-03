//go:build integration

package audit_test

import (
	"context"
	"database/sql"
	"embed"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "github.com/lib/pq"

	"github.com/jmeiracorbal/schema-guard/audit"
	"github.com/jmeiracorbal/schema-guard/engines/postgres"
	"github.com/jmeiracorbal/schema-guard/schema"
)

//go:embed testdata/*.sql
var fixtures embed.FS

func hierarchyRules(schemaName string) string {
	return `version: 1
rules:
  - name: hierarchies
    severity: error
    supertype_subtype:
      schema: ` + schemaName + `
      naming: "{base}_{kind}"
      hierarchies:
        - {base: items, key: id, kind: kind, subtypes: [a, b]}
`
}

func connect(t *testing.T) (*sql.DB, context.Context) {
	t.Helper()
	dsn := os.Getenv("SCHEMA_GUARD_POSTGRES_DSN")
	if dsn == "" {
		t.Fatal("SCHEMA_GUARD_POSTGRES_DSN must point to an isolated PostgreSQL test database")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	t.Cleanup(cancel)
	if err := db.PingContext(ctx); err != nil {
		t.Fatal(err)
	}
	execute(t, ctx, db, "drop.sql")
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		execute(t, cleanup, db, "drop.sql")
	})
	return db, ctx
}

func execute(t *testing.T, ctx context.Context, db *sql.DB, name string) {
	t.Helper()
	data, err := fixtures.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, string(data)); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
}

func loadRules(t *testing.T, rules string, files map[string]string) *audit.Rules {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "rules.yml"), []byte(rules), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	loaded, err := audit.Load(filepath.Join(dir, "rules.yml"))
	if err != nil {
		t.Fatal(err)
	}
	return loaded
}

func run(t *testing.T, ctx context.Context, db *sql.DB, schemaName string, rules *audit.Rules, allowData bool) (audit.Report, error) {
	t.Helper()
	inspector, err := postgres.New(db, postgres.Options{Schemas: []string{schemaName}})
	if err != nil {
		t.Fatal(err)
	}
	inputs := audit.Inputs{Engine: schema.PostgreSQL, Querier: inspector, AllowData: allowData}
	if rules.UsesSnapshot() {
		snapshot, err := inspector.Inspect(ctx)
		if err != nil {
			t.Fatal(err)
		}
		inputs.Snapshot = &snapshot
	}
	return audit.Run(ctx, rules, inputs)
}

func TestHierarchyCleanSchema(t *testing.T) {
	db, ctx := connect(t)
	execute(t, ctx, db, "ok.sql")
	report, err := run(t, ctx, db, "audit_ok", loadRules(t, hierarchyRules("audit_ok"), nil), false)
	if err != nil {
		t.Fatal(err)
	}
	if !report.OK || report.Rules[0].ViolationCount != 0 {
		t.Fatalf("a well-formed hierarchy must pass: %+v", report.Rules[0].Violations)
	}
}

func TestHierarchyDefects(t *testing.T) {
	db, ctx := connect(t)
	execute(t, ctx, db, "bad.sql")
	report, err := run(t, ctx, db, "audit_bad", loadRules(t, hierarchyRules("audit_bad"), nil), false)
	if err != nil {
		t.Fatal(err)
	}
	want := []struct{ subject, detail string }{
		{"items", "ties name to the kind"},
		{"items", `column "source_kind" is generated from the kind`},
		{"items_a", "ON DELETE RESTRICT"},
		{"items_b", "not found"},
		{"items_c", "not declared in subtypes"},
	}
	got := report.Rules[0].Violations
	for _, w := range want {
		found := false
		for _, v := range got {
			found = found || (v.Subject == w.subject && strings.Contains(v.Detail, w.detail))
		}
		if !found {
			t.Errorf("missing violation on %q containing %q; got %+v", w.subject, w.detail, got)
		}
	}
	if report.OK || len(got) != len(want) {
		t.Errorf("expected exactly %d violations, got %d: %+v", len(want), len(got), got)
	}
}

func TestSQLRuleReadsData(t *testing.T) {
	db, ctx := connect(t)
	execute(t, ctx, db, "ok.sql")
	rules := loadRules(t, `version: 1
rules:
  - name: rows-without-subtype
    severity: error
    sql: {file: rows.sql, reads: data}
`, map[string]string{"rows.sql": `SELECT i.name AS subject, 'item has no subtype row' AS detail
FROM audit_ok.items i
WHERE NOT EXISTS (SELECT 1 FROM audit_ok.items_a a WHERE a.id = i.id)
  AND NOT EXISTS (SELECT 1 FROM audit_ok.items_b b WHERE b.id = i.id)`})
	if _, err := run(t, ctx, db, "audit_ok", rules, false); err == nil || !strings.Contains(err.Error(), "--allow-data") {
		t.Fatalf("a data rule must need opt-in: %v", err)
	}
	report, err := run(t, ctx, db, "audit_ok", rules, true)
	if err != nil {
		t.Fatal(err)
	}
	got := report.Rules[0]
	if report.OK || got.ViolationCount != 1 || got.Violations[0].Subject != "third, without subtype row" {
		t.Fatalf("unexpected result: %+v", got)
	}
}

func TestSQLRuleCannotWrite(t *testing.T) {
	db, ctx := connect(t)
	execute(t, ctx, db, "ok.sql")
	for _, statement := range []string{
		"CREATE TABLE audit_ok.created_by_rule (id int)",
		"DELETE FROM audit_ok.items",
		"DROP TABLE audit_ok.items_a CASCADE",
	} {
		rules := loadRules(t, "version: 1\nrules:\n  - name: attack\n    severity: error\n    sql: {file: attack.sql, reads: metadata}\n",
			map[string]string{"attack.sql": statement})
		if _, err := run(t, ctx, db, "audit_ok", rules, false); err == nil || !strings.Contains(err.Error(), "read-only") {
			t.Fatalf("%q must be refused as read-only: %v", statement, err)
		}
	}
	var items, tables int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM audit_ok.items").Scan(&items); err != nil || items != 3 {
		t.Fatalf("data must be untouched: %d, %v", items, err)
	}
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM information_schema.tables WHERE table_schema = 'audit_ok'").Scan(&tables); err != nil || tables != 3 {
		t.Fatalf("no table may be created or dropped: %d, %v", tables, err)
	}
}

func TestSQLRuleRefusesSeveralStatements(t *testing.T) {
	db, ctx := connect(t)
	execute(t, ctx, db, "ok.sql")
	rules := loadRules(t, "version: 1\nrules:\n  - name: tail\n    severity: error\n    sql: {file: tail.sql, reads: metadata}\n",
		map[string]string{"tail.sql": "COMMIT; CREATE TABLE audit_ok.escaped (id int)"})
	if _, err := run(t, ctx, db, "audit_ok", rules, false); err == nil {
		t.Fatal("a script with several statements must be refused")
	}
	var escaped int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM information_schema.tables WHERE table_schema = 'audit_ok' AND table_name = 'escaped'").Scan(&escaped); err != nil || escaped != 0 {
		t.Fatalf("the tail must not run: %d, %v", escaped, err)
	}
}
