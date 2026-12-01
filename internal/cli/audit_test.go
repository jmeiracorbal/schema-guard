package cli

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jmeiracorbal/schema-guard/audit"
)

// auditFixture creates a SQLite database with two items, one of them without a
// label, and returns a read-only DSN, a writer handle and a rules directory.
func auditFixture(t *testing.T) (dsn string, writer *sql.DB, dir string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "app.sqlite")
	writer, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { writer.Close() })
	if _, err := writer.Exec(`CREATE TABLE items (id INTEGER PRIMARY KEY, label TEXT);
		INSERT INTO items (id, label) VALUES (1, 'a'), (2, NULL)`); err != nil {
		t.Fatal(err)
	}
	return "file:" + filepath.ToSlash(path) + "?mode=ro", writer, t.TempDir()
}

func writeAuditRules(t *testing.T, dir, severity, reads, query string) string {
	t.Helper()
	rules := "version: 1\nrules:\n  - name: probe\n    severity: " + severity + "\n    sql:\n      file: probe.sql\n      reads: " + reads + "\n"
	if err := os.WriteFile(filepath.Join(dir, "probe.sql"), []byte(query), 0o600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "rules.yml")
	if err := os.WriteFile(path, []byte(rules), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

const unlabeled = "SELECT id AS subject, 'item has no label' AS detail FROM items WHERE label IS NULL"

func TestAuditViolationExitsWithAuditStatus(t *testing.T) {
	dsn, _, dir := auditFixture(t)
	rules := writeAuditRules(t, dir, "error", "data", unlabeled)
	status, out, stderr := invoke([]string{"audit", "--engine", "sqlite", "--rules", rules, "--allow-data", "--format", "json"}, dsn)
	if status != ExitAudit || stderr != "" {
		t.Fatalf("status %d, stderr %q", status, stderr)
	}
	var report audit.Report
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatal(err)
	}
	if report.OK || report.ErrorCount != 1 || report.Rules[0].Violations[0].Subject != "2" {
		t.Fatalf("unexpected report: %+v", report)
	}
}

func TestAuditTextReport(t *testing.T) {
	dsn, _, dir := auditFixture(t)
	rules := writeAuditRules(t, dir, "error", "data", unlabeled)
	status, out, _ := invoke([]string{"audit", "--engine", "sqlite", "--rules", rules, "--allow-data"}, dsn)
	if status != ExitAudit || !strings.Contains(out, "Audit failed: 1 rule(s), 1 error(s), 0 warning(s)") ||
		!strings.Contains(out, "[error] probe: 1 violation(s)") || !strings.Contains(out, "- 2: item has no label") {
		t.Fatalf("status %d, output:\n%s", status, out)
	}
}

func TestAuditPassesWithoutViolations(t *testing.T) {
	dsn, _, dir := auditFixture(t)
	rules := writeAuditRules(t, dir, "error", "data", "SELECT id AS subject, 'x' AS detail FROM items WHERE id < 0")
	status, out, _ := invoke([]string{"audit", "--engine", "sqlite", "--rules", rules, "--allow-data"}, dsn)
	if status != ExitOK || !strings.Contains(out, "Audit passed: 1 rule(s), 0 error(s), 0 warning(s)") {
		t.Fatalf("status %d, output:\n%s", status, out)
	}
}

func TestAuditWarningsDoNotFail(t *testing.T) {
	dsn, _, dir := auditFixture(t)
	rules := writeAuditRules(t, dir, "warning", "data", unlabeled)
	status, out, _ := invoke([]string{"audit", "--engine", "sqlite", "--rules", rules, "--allow-data"}, dsn)
	if status != ExitOK || !strings.Contains(out, "Audit passed: 1 rule(s), 0 error(s), 1 warning(s)") || !strings.Contains(out, "[warning] probe") {
		t.Fatalf("status %d, output:\n%s", status, out)
	}
}

func TestAuditDataRulesNeedOptIn(t *testing.T) {
	dsn, _, dir := auditFixture(t)
	rules := writeAuditRules(t, dir, "error", "data", unlabeled)
	status, out, stderr := invoke([]string{"audit", "--engine", "sqlite", "--rules", rules}, dsn)
	if status != ExitError || out != "" || !strings.Contains(stderr, "--allow-data") {
		t.Fatalf("status %d, out %q, stderr %q", status, out, stderr)
	}
}

func TestAuditMetadataRulesRunWithoutOptIn(t *testing.T) {
	dsn, _, dir := auditFixture(t)
	rules := writeAuditRules(t, dir, "error", "metadata",
		"SELECT name AS subject, 'unexpected table' AS detail FROM sqlite_schema WHERE type = 'table' AND name <> 'items'")
	if status, out, stderr := invoke([]string{"audit", "--engine", "sqlite", "--rules", rules}, dsn); status != ExitOK {
		t.Fatalf("status %d, output %q, stderr %q", status, out, stderr)
	}
}

func TestAuditRejectsAQueryThatBreaksTheContract(t *testing.T) {
	dsn, _, dir := auditFixture(t)
	rules := writeAuditRules(t, dir, "error", "data", "SELECT id FROM items")
	status, _, stderr := invoke([]string{"audit", "--engine", "sqlite", "--rules", rules, "--allow-data"}, dsn)
	if status != ExitError || !strings.Contains(stderr, "exactly the columns subject, detail") {
		t.Fatalf("status %d, stderr %q", status, stderr)
	}
}

func TestAuditCannotWrite(t *testing.T) {
	dsn, writer, dir := auditFixture(t)
	for _, statement := range []string{"DROP TABLE items", "DELETE FROM items", "UPDATE items SET label = 'x'"} {
		rules := writeAuditRules(t, dir, "error", "data", statement)
		status, _, stderr := invoke([]string{"audit", "--engine", "sqlite", "--rules", rules, "--allow-data"}, dsn)
		if status != ExitError || stderr == "" {
			t.Fatalf("%q: status %d, stderr %q", statement, status, stderr)
		}
	}
	var count int
	if err := writer.QueryRow("SELECT count(*) FROM items").Scan(&count); err != nil || count != 2 {
		t.Fatalf("data must be untouched: %d, %v", count, err)
	}
}

func TestAuditCapsTheListedViolationsButNotTheCount(t *testing.T) {
	dsn, _, dir := auditFixture(t)
	rules := writeAuditRules(t, dir, "error", "metadata",
		"WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 250) SELECT i AS subject, 'x' AS detail FROM n")
	status, out, _ := invoke([]string{"audit", "--engine", "sqlite", "--rules", rules, "--format", "json"}, dsn)
	var report audit.Report
	if status != ExitAudit || json.Unmarshal([]byte(out), &report) != nil {
		t.Fatalf("status %d, output %s", status, out)
	}
	got := report.Rules[0]
	if got.ViolationCount != 250 || len(got.Violations) != audit.MaxReported || report.ErrorCount != 250 {
		t.Fatalf("count %d, listed %d", got.ViolationCount, len(got.Violations))
	}
	_, text, _ := invoke([]string{"audit", "--engine", "sqlite", "--rules", rules}, dsn)
	if !strings.Contains(text, "… and 150 more") {
		t.Fatalf("text report must say how many are not listed:\n%s", text)
	}
}

func TestAuditHierarchyRuleIsPostgreSQLOnly(t *testing.T) {
	dsn, _, dir := auditFixture(t)
	path := filepath.Join(dir, "rules.yml")
	rules := "version: 1\nrules:\n  - name: h\n    severity: error\n    supertype_subtype:\n      schema: main\n      naming: \"{base}_{kind}\"\n      hierarchies:\n        - {base: items, key: id, kind: kind, subtypes: [a]}\n"
	if err := os.WriteFile(path, []byte(rules), 0o600); err != nil {
		t.Fatal(err)
	}
	status, _, stderr := invoke([]string{"audit", "--engine", "sqlite", "--rules", path}, dsn)
	if status != ExitError || !strings.Contains(stderr, "only postgresql is supported") {
		t.Fatalf("status %d, stderr %q", status, stderr)
	}
}

func TestAuditArgumentsAndBrokenRules(t *testing.T) {
	dsn, _, dir := auditFixture(t)
	broken := filepath.Join(dir, "broken.yml")
	if err := os.WriteFile(broken, []byte("version: 1\nrules: []\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cases := [][]string{
		{"audit", "--engine", "sqlite"},
		{"audit", "--engine", "sqlite", "--rules", broken},
		{"audit", "--engine", "sqlite", "--rules", filepath.Join(dir, "absent.yml")},
		{"audit", "--engine", "sqlite", "--rules", broken, "--format", "xml"},
	}
	for _, args := range cases {
		if status, _, _ := invoke(args, dsn); status != ExitError {
			t.Errorf("%q: got status %d, want %d", args, status, ExitError)
		}
	}
	// A broken rules file is reported without needing a reachable database.
	if status, _, stderr := invoke([]string{"audit", "--engine", "sqlite", "--rules", broken}, ""); status != ExitError || !strings.Contains(stderr, "no rules") {
		t.Errorf("status %d, stderr %q", status, stderr)
	}
}
