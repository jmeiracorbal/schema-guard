package audit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const validRules = `version: 1
rules:
  - name: hierarchies
    severity: error
    supertype_subtype:
      schema: public
      naming: "{base}_{kind}"
      hierarchies:
        - base: items
          key: id
          kind: kind
          subtypes: [a, b]
  - name: orphans
    severity: warning
    sql:
      file: orphans.sql
      reads: data
`

func writeRules(t *testing.T, rules string, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "rules.yml")
	if err := os.WriteFile(path, []byte(rules), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return path
}

func TestLoadValid(t *testing.T) {
	rules, err := Load(writeRules(t, validRules, map[string]string{"orphans.sql": "SELECT 1 AS subject, 2 AS detail\n"}))
	if err != nil {
		t.Fatal(err)
	}
	if len(rules.Rules) != 2 || !rules.UsesSnapshot() {
		t.Fatalf("unexpected rules: %+v", rules)
	}
	if got := rules.Rules[1].SQL.query; got != "SELECT 1 AS subject, 2 AS detail" {
		t.Fatalf("sql not loaded and trimmed: %q", got)
	}
	if got := rules.Rules[0].Hierarchy.subtypeTable("items", "a"); got != "items_a" {
		t.Fatalf("naming: %q", got)
	}
}

func TestLoadSQLOnlyDoesNotUseSnapshot(t *testing.T) {
	rules, err := Load(writeRules(t, `version: 1
rules:
  - name: only-sql
    severity: error
    sql: {file: q.sql, reads: metadata}
`, map[string]string{"q.sql": "SELECT 1"}))
	if err != nil {
		t.Fatal(err)
	}
	if rules.UsesSnapshot() {
		t.Fatal("sql-only rules must not request a snapshot")
	}
}

func TestLoadRejects(t *testing.T) {
	hierarchy := func(body string) string {
		return "version: 1\nrules:\n  - name: h\n    severity: error\n    supertype_subtype:\n" + body
	}
	sqlRule := func(extra string) string {
		return "version: 1\nrules:\n  - name: q\n    severity: error\n    sql:\n" + extra
	}
	cases := []struct {
		name  string
		rules string
		files map[string]string
		want  string
	}{
		{"unknown field", "version: 1\nrules: []\nextra: 1\n", nil, "decode rules"},
		{"wrong version", "version: 2\nrules: []\n", nil, "unsupported rules version"},
		{"no rules", "version: 1\nrules: []\n", nil, "no rules"},
		{"empty file", "", nil, "empty"},
		{"second document", validRules + "---\nversion: 1\n", map[string]string{"orphans.sql": "SELECT 1"}, "second YAML document"},
		{"missing name", "version: 1\nrules:\n  - severity: error\n    sql: {file: q.sql, reads: data}\n", nil, "needs a name"},
		{"bad name", "version: 1\nrules:\n  - name: Bad Name\n    severity: error\n    sql: {file: q.sql, reads: data}\n", nil, "lowercase"},
		{"duplicate name", "version: 1\nrules:\n  - {name: a, severity: error, sql: {file: q.sql, reads: data}}\n  - {name: a, severity: error, sql: {file: q.sql, reads: data}}\n", map[string]string{"q.sql": "SELECT 1"}, "duplicate rule name"},
		{"missing severity", "version: 1\nrules:\n  - name: a\n    sql: {file: q.sql, reads: data}\n", nil, "severity must be"},
		{"both bodies", "version: 1\nrules:\n  - name: a\n    severity: error\n    sql: {file: q.sql, reads: data}\n    supertype_subtype: {schema: public}\n", nil, "exactly one"},
		{"no body", "version: 1\nrules:\n  - name: a\n    severity: error\n", nil, "exactly one"},
		{"missing reads", sqlRule("      file: q.sql\n"), map[string]string{"q.sql": "SELECT 1"}, "reads must be"},
		{"missing sql file field", sqlRule("      reads: data\n"), nil, "sql file is required"},
		{"sql file escapes", sqlRule("      {file: ../q.sql, reads: data}\n"), nil, "inside the rules directory"},
		{"sql file absolute", sqlRule("      {file: /etc/passwd, reads: data}\n"), nil, "inside the rules directory"},
		{"sql file missing", sqlRule("      {file: nope.sql, reads: data}\n"), nil, "sql file"},
		{"sql file empty", sqlRule("      {file: q.sql, reads: data}\n"), map[string]string{"q.sql": "  \n"}, "is empty"},
		{"hierarchy without schema", hierarchy("      naming: \"{base}_{kind}\"\n      hierarchies:\n        - {base: b, key: id, kind: kind, subtypes: [x]}\n"), nil, "schema is required"},
		{"naming without placeholders", hierarchy("      schema: public\n      naming: subtype\n      hierarchies:\n        - {base: b, key: id, kind: kind, subtypes: [x]}\n"), nil, "naming must contain"},
		{"no hierarchies", hierarchy("      schema: public\n      naming: \"{base}_{kind}\"\n      hierarchies: []\n"), nil, "at least one hierarchy"},
		{"key equals kind", hierarchy("      schema: public\n      naming: \"{base}_{kind}\"\n      hierarchies:\n        - {base: b, key: id, kind: id, subtypes: [x]}\n"), nil, "different columns"},
		{"no subtypes", hierarchy("      schema: public\n      naming: \"{base}_{kind}\"\n      hierarchies:\n        - {base: b, key: id, kind: kind, subtypes: []}\n"), nil, "at least one subtype"},
		{"duplicate subtype", hierarchy("      schema: public\n      naming: \"{base}_{kind}\"\n      hierarchies:\n        - {base: b, key: id, kind: kind, subtypes: [x, x]}\n"), nil, "duplicate subtype"},
		{"duplicate base", hierarchy("      schema: public\n      naming: \"{base}_{kind}\"\n      hierarchies:\n        - {base: b, key: id, kind: kind, subtypes: [x]}\n        - {base: b, key: id, kind: kind, subtypes: [y]}\n"), nil, "duplicate hierarchy"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := Load(writeRules(t, c.rules, c.files))
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("want error containing %q, got %v", c.want, err)
			}
		})
	}
}

func TestLoadMissingRulesFile(t *testing.T) {
	if _, err := Load(filepath.Join(t.TempDir(), "absent.yml")); err == nil {
		t.Fatal("expected an error")
	}
}
