// Package audit evaluates project-owned rules against a live database.
//
// A rules file declares two kinds of rule: the built-in supertype_subtype
// rule, evaluated on a structural snapshot, and sql rules, whose query lists
// the rows that break a project-specific invariant. Auditing never writes.
package audit

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// FormatVersion is the rules file format version.
const FormatVersion = 1

const maxSQLFileBytes = 1 << 20

type Severity string

const (
	SeverityError   Severity = "error"
	SeverityWarning Severity = "warning"
)

// Reads declares what a sql rule reads. Rules that read row data run only
// when the caller opts in, because schema-guard otherwise inspects metadata.
type Reads string

const (
	ReadsMetadata Reads = "metadata"
	ReadsData     Reads = "data"
)

// Rules is a validated rules file together with the SQL it references.
type Rules struct {
	Version int    `yaml:"version"`
	Rules   []Rule `yaml:"rules"`
}

// Rule has a unique name, a severity and exactly one of its two bodies.
type Rule struct {
	Name      string         `yaml:"name"`
	Severity  Severity       `yaml:"severity"`
	Hierarchy *HierarchyRule `yaml:"supertype_subtype"`
	SQL       *SQLRule       `yaml:"sql"`
}

// HierarchyRule audits supertype/subtype hierarchies: a base table with a kind
// column and one subtype table per kind, named by Naming.
type HierarchyRule struct {
	Schema      string      `yaml:"schema"`
	Naming      string      `yaml:"naming"`
	Hierarchies []Hierarchy `yaml:"hierarchies"`
}

// Hierarchy names the base table, the key column shared with every subtype,
// the discriminator column and the kinds that have a subtype table.
type Hierarchy struct {
	Base     string   `yaml:"base"`
	Key      string   `yaml:"key"`
	Kind     string   `yaml:"kind"`
	Subtypes []string `yaml:"subtypes"`
}

// SQLRule runs the query in File. Each row it returns is one violation and the
// result must have exactly the columns subject and detail.
type SQLRule struct {
	File  string `yaml:"file"`
	Reads Reads  `yaml:"reads"`

	query string
}

// Load reads and validates a rules file and the SQL files it references.
// SQL paths are relative to the directory of the rules file and cannot leave it.
func Load(path string) (*Rules, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read rules: %w", err)
	}
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	var rules Rules
	if err := decoder.Decode(&rules); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, errors.New("rules file is empty")
		}
		return nil, fmt.Errorf("decode rules: %w", err)
	}
	var extra yaml.Node
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return nil, errors.New("decode rules: unexpected second YAML document")
	}
	if err := rules.validate(); err != nil {
		return nil, err
	}
	dir := filepath.Dir(path)
	for n := range rules.Rules {
		rule := &rules.Rules[n]
		if rule.SQL == nil {
			continue
		}
		query, err := readSQL(dir, rule.SQL.File)
		if err != nil {
			return nil, fmt.Errorf("rule %q: %w", rule.Name, err)
		}
		rule.SQL.query = query
	}
	return &rules, nil
}

// UsesSnapshot reports whether any rule is evaluated on a structural snapshot.
func (r *Rules) UsesSnapshot() bool {
	for _, rule := range r.Rules {
		if rule.Hierarchy != nil {
			return true
		}
	}
	return false
}

func readSQL(dir, name string) (string, error) {
	if !filepath.IsLocal(name) {
		return "", fmt.Errorf("sql file %q must be a relative path inside the rules directory", name)
	}
	full := filepath.Join(dir, name)
	info, err := os.Stat(full)
	if err != nil {
		return "", fmt.Errorf("sql file: %w", err)
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("sql file %q is not a regular file", name)
	}
	if info.Size() > maxSQLFileBytes {
		return "", fmt.Errorf("sql file %q exceeds %d bytes", name, maxSQLFileBytes)
	}
	data, err := os.ReadFile(full)
	if err != nil {
		return "", fmt.Errorf("sql file: %w", err)
	}
	query := strings.TrimSpace(string(data))
	if query == "" {
		return "", fmt.Errorf("sql file %q is empty", name)
	}
	return query, nil
}

func (r *Rules) validate() error {
	if r.Version != FormatVersion {
		return fmt.Errorf("unsupported rules version %d (expected %d)", r.Version, FormatVersion)
	}
	if len(r.Rules) == 0 {
		return errors.New("rules file declares no rules")
	}
	names := make(map[string]struct{}, len(r.Rules))
	for _, rule := range r.Rules {
		if err := validateName(rule.Name); err != nil {
			return err
		}
		if _, exists := names[rule.Name]; exists {
			return fmt.Errorf("duplicate rule name %q", rule.Name)
		}
		names[rule.Name] = struct{}{}
		if rule.Severity != SeverityError && rule.Severity != SeverityWarning {
			return fmt.Errorf("rule %q: severity must be %q or %q", rule.Name, SeverityError, SeverityWarning)
		}
		if (rule.Hierarchy == nil) == (rule.SQL == nil) {
			return fmt.Errorf("rule %q: declare exactly one of supertype_subtype and sql", rule.Name)
		}
		var err error
		if rule.Hierarchy != nil {
			err = rule.Hierarchy.validate()
		} else {
			err = rule.SQL.validate()
		}
		if err != nil {
			return fmt.Errorf("rule %q: %w", rule.Name, err)
		}
	}
	return nil
}

func validateName(name string) error {
	if name == "" {
		return errors.New("every rule needs a name")
	}
	for n, c := range name {
		lower := c >= 'a' && c <= 'z'
		digit := c >= '0' && c <= '9'
		if !lower && !(n > 0 && (digit || c == '-' || c == '_')) {
			return fmt.Errorf("rule name %q must be lowercase letters, digits, - and _, starting with a letter", name)
		}
	}
	return nil
}

func (h *HierarchyRule) validate() error {
	if h.Schema == "" {
		return errors.New("schema is required")
	}
	if !strings.Contains(h.Naming, "{base}") || !strings.Contains(h.Naming, "{kind}") {
		return errors.New("naming must contain {base} and {kind}")
	}
	if len(h.Hierarchies) == 0 {
		return errors.New("at least one hierarchy is required")
	}
	bases := make(map[string]struct{}, len(h.Hierarchies))
	for _, hierarchy := range h.Hierarchies {
		if hierarchy.Base == "" || hierarchy.Key == "" || hierarchy.Kind == "" {
			return errors.New("every hierarchy needs base, key and kind")
		}
		if hierarchy.Key == hierarchy.Kind {
			return fmt.Errorf("hierarchy %q: key and kind must be different columns", hierarchy.Base)
		}
		if _, exists := bases[hierarchy.Base]; exists {
			return fmt.Errorf("duplicate hierarchy %q", hierarchy.Base)
		}
		bases[hierarchy.Base] = struct{}{}
		if len(hierarchy.Subtypes) == 0 {
			return fmt.Errorf("hierarchy %q: at least one subtype is required", hierarchy.Base)
		}
		kinds := make(map[string]struct{}, len(hierarchy.Subtypes))
		for _, kind := range hierarchy.Subtypes {
			if kind == "" {
				return fmt.Errorf("hierarchy %q: subtype must not be empty", hierarchy.Base)
			}
			if _, exists := kinds[kind]; exists {
				return fmt.Errorf("hierarchy %q: duplicate subtype %q", hierarchy.Base, kind)
			}
			kinds[kind] = struct{}{}
		}
	}
	return nil
}

func (s *SQLRule) validate() error {
	if s.File == "" {
		return errors.New("sql file is required")
	}
	if s.Reads != ReadsMetadata && s.Reads != ReadsData {
		return fmt.Errorf("sql reads must be %q or %q", ReadsMetadata, ReadsData)
	}
	return nil
}

func (h *HierarchyRule) subtypeTable(base, kind string) string {
	return strings.NewReplacer("{base}", base, "{kind}", kind).Replace(h.Naming)
}
