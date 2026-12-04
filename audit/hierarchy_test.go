package audit

import (
	"strings"
	"testing"

	"github.com/jmeiracorbal/schema-guard/schema"
)

func columns(names ...string) []schema.Column {
	out := make([]schema.Column, len(names))
	for n, name := range names {
		out[n] = schema.Column{Name: name, Position: n + 1, DataType: "text"}
	}
	return out
}

func primaryKey(cols ...string) schema.Constraint {
	return schema.Constraint{Name: "pk", Type: schema.PrimaryKey, Columns: cols}
}

func foreignKey(name, table string, cols, refCols []string, onDelete string) schema.Constraint {
	return schema.Constraint{
		Name: name, Type: schema.ForeignKey, Columns: cols,
		References: &schema.Reference{Schema: "public", Table: table, Columns: refCols, OnDelete: onDelete},
	}
}

func check(name string, cols []string, expression string) schema.Constraint {
	return schema.Constraint{Name: name, Type: schema.Check, Columns: cols, Expression: &expression}
}

func subtype(kind string) schema.Table {
	return schema.Table{Schema: "public", Name: "items_" + kind, Columns: columns("id", "kind", "extra_"+kind),
		Constraints: []schema.Constraint{
			primaryKey("id"),
			foreignKey("fk_"+kind, "items", []string{"id", "kind"}, []string{"id", "kind"}, "CASCADE"),
			check("kind_"+kind, []string{"kind"}, "((kind)::text = '"+kind+"'::text)"),
		}}
}

func validSnapshot() schema.Snapshot {
	base := schema.Table{Schema: "public", Name: "items", Columns: columns("id", "kind", "name"),
		Constraints: []schema.Constraint{
			primaryKey("id"),
			check("kinds", []string{"kind"}, "((kind)::text = ANY ((ARRAY['a'::character varying, 'b'::character varying])::text[]))"),
		}}
	return schema.Snapshot{Version: schema.FormatVersion, Engine: schema.PostgreSQL,
		Tables: []schema.Table{base, subtype("a"), subtype("b")}}
}

func rule() *HierarchyRule {
	return &HierarchyRule{Schema: "public", Naming: "{base}_{kind}",
		Hierarchies: []Hierarchy{{Base: "items", Key: "id", Kind: "kind", Subtypes: []string{"a", "b"}}}}
}

func tableIndex(s *schema.Snapshot, name string) int {
	for n, table := range s.Tables {
		if table.Name == name {
			return n
		}
	}
	panic("no table " + name)
}

func TestHierarchyValid(t *testing.T) {
	if got := evaluateHierarchies(rule(), validSnapshot()); len(got) != 0 {
		t.Fatalf("unexpected violations: %+v", got)
	}
}

func TestHierarchyViolations(t *testing.T) {
	cases := []struct {
		name    string
		mutate  func(*schema.Snapshot)
		subject string
		detail  string
	}{
		{"base missing", func(s *schema.Snapshot) { s.Tables = s.Tables[1:] }, "items", "base table not found"},
		{"base lacks kind column", func(s *schema.Snapshot) { s.Tables[0].Columns = columns("id", "name") }, "items", `no column "kind"`},
		{"base column tied to kind", func(s *schema.Snapshot) {
			s.Tables[0].Constraints = append(s.Tables[0].Constraints,
				check("name_by_kind", []string{"kind", "name"}, "((kind = 'a') OR (name IS NULL))"))
		}, "items", "ties name to the kind"},
		{"base column generated from kind", func(s *schema.Snapshot) {
			generated := "STORED: CASE WHEN ((kind)::text = 'a'::text) THEN 'x'::text ELSE 'y'::text END"
			s.Tables[0].Columns = append(s.Tables[0].Columns, schema.Column{Name: "family", Position: 4, DataType: "text", Generated: &generated})
		}, "items", `column "family" is generated from the kind`},
		{"base column generated from quoted kind", func(s *schema.Snapshot) {
			generated := `VIRTUAL: upper(("kind")::text)`
			s.Tables[0].Columns = append(s.Tables[0].Columns, schema.Column{Name: "shout", Position: 4, DataType: "text", Generated: &generated})
		}, "items", `column "shout" is generated from the kind`},
		{"subtype missing", func(s *schema.Snapshot) { s.Tables = s.Tables[:2] }, "items_b", "not found"},
		{"subtype lacks key column", func(s *schema.Snapshot) {
			s.Tables[tableIndex(s, "items_a")].Columns = columns("kind")
		}, "items_a", `no column "id"`},
		{"primary key wrong", func(s *schema.Snapshot) {
			s.Tables[tableIndex(s, "items_a")].Constraints[0] = primaryKey("id", "kind")
		}, "items_a", "primary key must be exactly (id)"},
		{"foreign key missing", func(s *schema.Snapshot) {
			t := &s.Tables[tableIndex(s, "items_a")]
			t.Constraints = []schema.Constraint{t.Constraints[0], t.Constraints[2]}
		}, "items_a", "no foreign key"},
		{"foreign key without kind", func(s *schema.Snapshot) {
			s.Tables[tableIndex(s, "items_a")].Constraints[1] = foreignKey("fk", "items", []string{"id"}, []string{"id"}, "CASCADE")
		}, "items_a", "no foreign key"},
		{"foreign key restricts", func(s *schema.Snapshot) {
			s.Tables[tableIndex(s, "items_a")].Constraints[1] = foreignKey("fk", "items", []string{"id", "kind"}, []string{"id", "kind"}, "RESTRICT")
		}, "items_a", "ON DELETE RESTRICT"},
		{"foreign key maps wrong columns", func(s *schema.Snapshot) {
			s.Tables[tableIndex(s, "items_a")].Constraints[1] = foreignKey("fk", "items", []string{"id", "kind"}, []string{"kind", "id"}, "CASCADE")
		}, "items_a", "no foreign key"},
		{"kind not pinned", func(s *schema.Snapshot) {
			t := &s.Tables[tableIndex(s, "items_a")]
			t.Constraints = t.Constraints[:2]
		}, "items_a", "no check pinning"},
		{"kind pinned to several", func(s *schema.Snapshot) {
			s.Tables[tableIndex(s, "items_a")].Constraints[2] = check("k", []string{"kind"}, "kind IN ('a', 'b')")
		}, "items_a", "no check pinning"},
		{"kind pinned to another", func(s *schema.Snapshot) {
			s.Tables[tableIndex(s, "items_a")].Constraints[2] = check("k", []string{"kind"}, "kind = 'zzz'")
		}, "items_a", "no check pinning"},
		{"undeclared subtype", func(s *schema.Snapshot) {
			s.Tables = append(s.Tables, subtype("c"))
		}, "items_c", "not declared in subtypes"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			snapshot := validSnapshot()
			c.mutate(&snapshot)
			violations := evaluateHierarchies(rule(), snapshot)
			for _, v := range violations {
				if v.Subject == c.subject && strings.Contains(v.Detail, c.detail) {
					return
				}
			}
			t.Fatalf("want a violation on %q containing %q, got %+v", c.subject, c.detail, violations)
		})
	}
}

func TestHierarchyIgnoresOtherSchemas(t *testing.T) {
	snapshot := validSnapshot()
	stray := subtype("c")
	stray.Schema = "other"
	snapshot.Tables = append(snapshot.Tables, stray)
	if got := evaluateHierarchies(rule(), snapshot); len(got) != 0 {
		t.Fatalf("a table in another schema must not be audited: %+v", got)
	}
}

func TestHierarchyUnrelatedForeignKeyIsNotASubtype(t *testing.T) {
	snapshot := validSnapshot()
	snapshot.Tables = append(snapshot.Tables, schema.Table{Schema: "public", Name: "item_notes",
		Columns: columns("id", "item_id"),
		Constraints: []schema.Constraint{
			primaryKey("id"),
			foreignKey("fk_item", "items", []string{"item_id"}, []string{"id"}, "CASCADE"),
		}})
	if got := evaluateHierarchies(rule(), snapshot); len(got) != 0 {
		t.Fatalf("a plain reference to the base is not a subtype: %+v", got)
	}
}

func TestHierarchyGeneratedColumnsUnrelatedToKindAreAllowed(t *testing.T) {
	for _, expression := range []string{
		"STORED: lower((name)::text)",
		"STORED: ((name)::text || 'kind'::text)",
		"STORED: ((subkind)::text || (kind_id)::text)",
		"IDENTITY ALWAYS",
		"IDENTITY BY DEFAULT",
	} {
		snapshot := validSnapshot()
		generated := expression
		snapshot.Tables[0].Columns = append(snapshot.Tables[0].Columns,
			schema.Column{Name: "derived", Position: 4, DataType: "text", Generated: &generated})
		if got := evaluateHierarchies(rule(), snapshot); len(got) != 0 {
			t.Errorf("%q must not be reported: %+v", expression, got)
		}
	}
}
