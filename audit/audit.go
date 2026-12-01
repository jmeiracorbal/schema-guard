package audit

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/jmeiracorbal/schema-guard/internal/domain"
	"github.com/jmeiracorbal/schema-guard/schema"
)

// MaxReported bounds the violations listed per rule; the count is always exact.
const MaxReported = 100

// Inputs is what a run evaluates. Snapshot is required only when the rules use it.
type Inputs struct {
	Engine    schema.Engine
	Snapshot  *schema.Snapshot
	Querier   domain.Querier
	AllowData bool
}

// RuleResult is the outcome of one rule. Violations holds at most MaxReported
// entries; ViolationCount is the exact total.
type RuleResult struct {
	Name           string      `json:"name"`
	Type           string      `json:"type"`
	Severity       Severity    `json:"severity"`
	ViolationCount int         `json:"violation_count"`
	Violations     []Violation `json:"violations"`
}

// Report is the outcome of a run. OK is false when a rule with severity error
// has violations; warnings never fail a run.
type Report struct {
	OK           bool         `json:"ok"`
	ErrorCount   int          `json:"error_count"`
	WarningCount int          `json:"warning_count"`
	Rules        []RuleResult `json:"rules"`
}

// Run evaluates every rule and returns the report. It fails, without running
// any rule, when the run cannot be performed as declared: a rule reads data
// without opt-in, or the engine cannot support a rule type.
func Run(ctx context.Context, rules *Rules, in Inputs) (Report, error) {
	if err := preflight(rules, in); err != nil {
		return Report{}, err
	}
	report := Report{Rules: make([]RuleResult, 0, len(rules.Rules))}
	for _, rule := range rules.Rules {
		var result RuleResult
		var err error
		if rule.Hierarchy != nil {
			result = hierarchyResult(rule, in)
		} else if result, err = sqlResult(ctx, rule, in); err != nil {
			return Report{}, fmt.Errorf("rule %q: %w", rule.Name, err)
		}
		if rule.Severity == SeverityError {
			report.ErrorCount += result.ViolationCount
		} else {
			report.WarningCount += result.ViolationCount
		}
		report.Rules = append(report.Rules, result)
	}
	report.OK = report.ErrorCount == 0
	return report, nil
}

func preflight(rules *Rules, in Inputs) error {
	var data []string
	for _, rule := range rules.Rules {
		switch {
		case rule.Hierarchy != nil:
			if in.Engine != schema.PostgreSQL {
				return fmt.Errorf("rule %q: supertype_subtype needs the columns each check constraint touches, which engine %q does not report; only postgresql is supported", rule.Name, in.Engine)
			}
			if in.Snapshot == nil {
				return fmt.Errorf("rule %q: a structural snapshot is required", rule.Name)
			}
		case rule.SQL.Reads == ReadsData && !in.AllowData:
			data = append(data, rule.Name)
		}
	}
	if len(data) > 0 {
		return fmt.Errorf("rules %s read row data; pass --allow-data to run them", strings.Join(data, ", "))
	}
	return nil
}

func hierarchyResult(rule Rule, in Inputs) RuleResult {
	violations := evaluateHierarchies(rule.Hierarchy, *in.Snapshot)
	return newResult(rule, "supertype_subtype", len(violations), violations)
}

func sqlResult(ctx context.Context, rule Rule, in Inputs) (RuleResult, error) {
	result, err := in.Querier.Query(ctx, rule.SQL.query, MaxReported)
	if err != nil {
		return RuleResult{}, err
	}
	if !slices.Equal(result.Columns, []string{"subject", "detail"}) {
		return RuleResult{}, fmt.Errorf("the query must return exactly the columns subject, detail; it returned %s", strings.Join(result.Columns, ", "))
	}
	violations := make([]Violation, 0, len(result.Rows))
	for _, row := range result.Rows {
		violation := Violation{}
		if row[0] != nil {
			violation.Subject = *row[0]
		}
		if row[1] != nil {
			violation.Detail = *row[1]
		}
		violations = append(violations, violation)
	}
	return newResult(rule, "sql", result.Total, violations), nil
}

func newResult(rule Rule, kind string, total int, violations []Violation) RuleResult {
	if len(violations) > MaxReported {
		violations = violations[:MaxReported]
	}
	if violations == nil {
		violations = []Violation{}
	}
	return RuleResult{Name: rule.Name, Type: kind, Severity: rule.Severity, ViolationCount: total, Violations: violations}
}
