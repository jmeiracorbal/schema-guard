package audit

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/jmeiracorbal/schema-guard/schema"
)

// Violation is one broken invariant: what it concerns and what is wrong.
type Violation struct {
	Subject string `json:"subject"`
	Detail  string `json:"detail,omitempty"`
}

// evaluateHierarchies checks every hierarchy of rule against the snapshot.
//
// For each hierarchy it requires: a base table with the key and kind columns;
// one subtype table per declared kind whose primary key is the key column, that
// references the base through a foreign key holding (key, kind) with ON DELETE
// CASCADE, and that pins its kind with a CHECK naming exactly that kind. It
// forbids any CHECK on the base that ties another column to the kind, any
// generated column of the base computed from the kind, and any table that
// references the base like a subtype without being declared.
//
// Only PostgreSQL reports the columns a CHECK constraint touches, which the
// purity and kind-pinning checks need; the caller rejects other engines.
func evaluateHierarchies(rule *HierarchyRule, snapshot schema.Snapshot) []Violation {
	tables := make(map[schema.TableRef]schema.Table, len(snapshot.Tables))
	for _, table := range snapshot.Tables {
		tables[table.Ref()] = table
	}
	var violations []Violation
	add := func(subject, format string, args ...any) {
		violations = append(violations, Violation{Subject: subject, Detail: fmt.Sprintf(format, args...)})
	}
	for _, h := range rule.Hierarchies {
		base, ok := tables[schema.TableRef{Schema: rule.Schema, Name: h.Base}]
		if !ok {
			add(h.Base, "base table not found in schema %q", rule.Schema)
			continue
		}
		for _, column := range []string{h.Key, h.Kind} {
			if !hasColumn(base, column) {
				add(h.Base, "base table has no column %q", column)
			}
		}
		for _, c := range base.Constraints {
			if c.Type == schema.Check && contains(c.Columns, h.Kind) && len(c.Columns) > 1 {
				add(h.Base, "check %q ties %s to the kind; a column that depends on the kind belongs in its subtype",
					c.Name, strings.Join(without(c.Columns, h.Kind), ", "))
			}
		}
		for _, column := range base.Columns {
			if column.Name != h.Kind && generatedFrom(column, h.Kind) {
				add(h.Base, "column %q is generated from the kind; a value that depends on the kind belongs in a catalog table or in its subtype",
					column.Name)
			}
		}
		declared := make(map[string]struct{}, len(h.Subtypes))
		for _, kind := range h.Subtypes {
			name := rule.subtypeTable(h.Base, kind)
			declared[name] = struct{}{}
			subtype, ok := tables[schema.TableRef{Schema: rule.Schema, Name: name}]
			if !ok {
				add(name, "subtype table for kind %q not found", kind)
				continue
			}
			checkSubtype(subtype, h, kind, rule, add)
		}
		for _, table := range snapshot.Tables {
			if table.Schema != rule.Schema || table.Name == h.Base {
				continue
			}
			if _, isDeclared := declared[table.Name]; isDeclared {
				continue
			}
			for _, c := range table.Constraints {
				if referencesAsSubtype(c, rule.Schema, h) {
					add(table.Name, "references %q by (%s, %s) like a subtype but is not declared in subtypes", h.Base, h.Key, h.Kind)
					break
				}
			}
		}
	}
	return violations
}

func checkSubtype(table schema.Table, h Hierarchy, kind string, rule *HierarchyRule, add func(string, string, ...any)) {
	for _, column := range []string{h.Key, h.Kind} {
		if !hasColumn(table, column) {
			add(table.Name, "subtype has no column %q", column)
		}
	}
	primaryKey := false
	foreignKey := false
	pinned := false
	for _, c := range table.Constraints {
		switch c.Type {
		case schema.PrimaryKey:
			if len(c.Columns) == 1 && c.Columns[0] == h.Key {
				primaryKey = true
			}
		case schema.ForeignKey:
			if linksToBase(c, rule.Schema, h) {
				foreignKey = true
				if c.References.OnDelete != "CASCADE" {
					add(table.Name, "foreign key %q to %q is ON DELETE %s; a subtype row must follow its base row (CASCADE)",
						c.Name, h.Base, c.References.OnDelete)
				}
			}
		case schema.Check:
			if len(c.Columns) == 1 && c.Columns[0] == h.Kind && c.Expression != nil && pinsKind(*c.Expression, kind, h.Subtypes) {
				pinned = true
			}
		}
	}
	if !primaryKey {
		add(table.Name, "primary key must be exactly (%s)", h.Key)
	}
	if !foreignKey {
		add(table.Name, "no foreign key to %q holding (%s, %s)", h.Base, h.Key, h.Kind)
	}
	if !pinned {
		add(table.Name, "no check pinning %s to %q", h.Kind, kind)
	}
}

// linksToBase reports whether c is a foreign key to the base table that maps the
// subtype's key column to the base key and its kind column to the base kind.
func linksToBase(c schema.Constraint, schemaName string, h Hierarchy) bool {
	if c.Type != schema.ForeignKey || c.References == nil {
		return false
	}
	ref := c.References
	if ref.Schema != schemaName || ref.Table != h.Base || len(ref.Columns) != len(c.Columns) {
		return false
	}
	key, kind := indexOf(c.Columns, h.Key), indexOf(c.Columns, h.Kind)
	return key >= 0 && kind >= 0 && ref.Columns[key] == h.Key && ref.Columns[kind] == h.Kind
}

// referencesAsSubtype reports whether c references the base's key and kind
// columns, which is how a subtype joins its base.
func referencesAsSubtype(c schema.Constraint, schemaName string, h Hierarchy) bool {
	if c.Type != schema.ForeignKey || c.References == nil {
		return false
	}
	ref := c.References
	return ref.Schema == schemaName && ref.Table == h.Base && contains(ref.Columns, h.Key) && contains(ref.Columns, h.Kind)
}

// pinsKind reports whether a CHECK expression names kind and none of the other
// declared kinds. It compares quoted literals; it does not parse the expression.
func pinsKind(expression, kind string, kinds []string) bool {
	if !strings.Contains(expression, "'"+kind+"'") {
		return false
	}
	for _, other := range kinds {
		if other != kind && strings.Contains(expression, "'"+other+"'") {
			return false
		}
	}
	return true
}

// generatedFrom reports whether column is a stored or virtual generated column
// whose expression refers to the kind column. The snapshot keeps the expression
// as text, so it looks for the name as an identifier outside string literals;
// it does not parse the expression.
func generatedFrom(column schema.Column, kind string) bool {
	if column.Generated == nil {
		return false
	}
	expression, ok := strings.CutPrefix(*column.Generated, "STORED: ")
	if !ok {
		if expression, ok = strings.CutPrefix(*column.Generated, "VIRTUAL: "); !ok {
			return false
		}
	}
	return referencesIdentifier(expression, kind)
}

// referencesIdentifier reports whether name appears in expression as an
// identifier, bare or double-quoted, ignoring single-quoted literals.
func referencesIdentifier(expression, name string) bool {
	var code strings.Builder
	inLiteral := false
	for _, r := range expression {
		switch {
		case r == '\'':
			inLiteral = !inLiteral
			code.WriteRune(' ')
		case inLiteral:
		default:
			code.WriteRune(r)
		}
	}
	text := strings.ReplaceAll(code.String(), `"`+name+`"`, " "+name+" ")
	for _, word := range strings.FieldsFunc(text, func(r rune) bool {
		return !(r == '_' || r == '$' || unicode.IsLetter(r) || unicode.IsDigit(r))
	}) {
		if word == name {
			return true
		}
	}
	return false
}

func hasColumn(table schema.Table, name string) bool {
	for _, column := range table.Columns {
		if column.Name == name {
			return true
		}
	}
	return false
}

func contains(values []string, target string) bool { return indexOf(values, target) >= 0 }

func indexOf(values []string, target string) int {
	for n, value := range values {
		if value == target {
			return n
		}
	}
	return -1
}

func without(values []string, target string) []string {
	rest := make([]string, 0, len(values))
	for _, value := range values {
		if value != target {
			rest = append(rest, value)
		}
	}
	return rest
}
