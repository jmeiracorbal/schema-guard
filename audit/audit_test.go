package audit

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jmeiracorbal/schema-guard/internal/domain"
	"github.com/jmeiracorbal/schema-guard/schema"
)

type fakeQuerier struct {
	result domain.Result
	err    error
	calls  int
	limit  int
}

func (f *fakeQuerier) Query(_ context.Context, _ string, limit int) (domain.Result, error) {
	f.calls++
	f.limit = limit
	return f.result, f.err
}

func text(s string) *string { return &s }

func sqlRules(severity Severity, reads Reads) *Rules {
	return &Rules{Version: FormatVersion, Rules: []Rule{{
		Name: "q", Severity: severity, SQL: &SQLRule{File: "q.sql", Reads: reads, query: "SELECT 1"},
	}}}
}

func TestRunSQLViolations(t *testing.T) {
	q := &fakeQuerier{result: domain.Result{
		Columns: []string{"subject", "detail"},
		Rows:    [][]*string{{text("a"), text("broken")}, {text("b"), nil}},
		Total:   2,
	}}
	report, err := Run(context.Background(), sqlRules(SeverityError, ReadsMetadata), Inputs{Engine: schema.SQLite, Querier: q})
	if err != nil {
		t.Fatal(err)
	}
	if report.OK || report.ErrorCount != 2 || report.WarningCount != 0 || q.limit != MaxReported {
		t.Fatalf("unexpected report: %+v (limit %d)", report, q.limit)
	}
	got := report.Rules[0]
	if got.Type != "sql" || got.ViolationCount != 2 || got.Violations[1] != (Violation{Subject: "b"}) {
		t.Fatalf("unexpected rule result: %+v", got)
	}
}

func TestRunWarningsDoNotFail(t *testing.T) {
	q := &fakeQuerier{result: domain.Result{Columns: []string{"subject", "detail"}, Rows: [][]*string{{text("a"), text("x")}}, Total: 1}}
	report, err := Run(context.Background(), sqlRules(SeverityWarning, ReadsMetadata), Inputs{Engine: schema.SQLite, Querier: q})
	if err != nil {
		t.Fatal(err)
	}
	if !report.OK || report.ErrorCount != 0 || report.WarningCount != 1 {
		t.Fatalf("warnings must not fail the run: %+v", report)
	}
}

func TestRunNoViolations(t *testing.T) {
	q := &fakeQuerier{result: domain.Result{Columns: []string{"subject", "detail"}, Rows: [][]*string{}}}
	report, err := Run(context.Background(), sqlRules(SeverityError, ReadsMetadata), Inputs{Engine: schema.SQLite, Querier: q})
	if err != nil || !report.OK || report.Rules[0].Violations == nil || len(report.Rules[0].Violations) != 0 {
		t.Fatalf("unexpected: %+v, %v", report, err)
	}
}

func TestRunReportsTotalBeyondTheCap(t *testing.T) {
	rows := make([][]*string, MaxReported)
	for n := range rows {
		rows[n] = []*string{text("s"), text("d")}
	}
	q := &fakeQuerier{result: domain.Result{Columns: []string{"subject", "detail"}, Rows: rows, Total: 5000}}
	report, err := Run(context.Background(), sqlRules(SeverityError, ReadsMetadata), Inputs{Engine: schema.SQLite, Querier: q})
	if err != nil {
		t.Fatal(err)
	}
	got := report.Rules[0]
	if report.ErrorCount != 5000 || got.ViolationCount != 5000 || len(got.Violations) != MaxReported {
		t.Fatalf("count must stay exact while the list is capped: %+v", got)
	}
}

func TestRunRejectsWrongColumns(t *testing.T) {
	for _, columns := range [][]string{{"subject"}, {"detail", "subject"}, {"subject", "detail", "extra"}, {}} {
		q := &fakeQuerier{result: domain.Result{Columns: columns}}
		_, err := Run(context.Background(), sqlRules(SeverityError, ReadsMetadata), Inputs{Engine: schema.SQLite, Querier: q})
		if err == nil || !strings.Contains(err.Error(), "exactly the columns subject, detail") {
			t.Fatalf("columns %v: got %v", columns, err)
		}
	}
}

func TestRunDataRulesNeedOptIn(t *testing.T) {
	q := &fakeQuerier{result: domain.Result{Columns: []string{"subject", "detail"}}}
	_, err := Run(context.Background(), sqlRules(SeverityError, ReadsData), Inputs{Engine: schema.SQLite, Querier: q})
	if err == nil || !strings.Contains(err.Error(), "--allow-data") || q.calls != 0 {
		t.Fatalf("a data rule must not run without opt-in: err=%v calls=%d", err, q.calls)
	}
	if _, err := Run(context.Background(), sqlRules(SeverityError, ReadsData), Inputs{Engine: schema.SQLite, Querier: q, AllowData: true}); err != nil {
		t.Fatal(err)
	}
}

func TestRunPreflightStopsBeforeAnyRule(t *testing.T) {
	q := &fakeQuerier{result: domain.Result{Columns: []string{"subject", "detail"}}}
	rules := &Rules{Version: FormatVersion, Rules: []Rule{
		{Name: "first", Severity: SeverityError, SQL: &SQLRule{Reads: ReadsMetadata, query: "SELECT 1"}},
		{Name: "second", Severity: SeverityError, SQL: &SQLRule{Reads: ReadsData, query: "SELECT 1"}},
	}}
	if _, err := Run(context.Background(), rules, Inputs{Engine: schema.SQLite, Querier: q}); err == nil || q.calls != 0 {
		t.Fatalf("no rule may run when a later one is not allowed: err=%v calls=%d", err, q.calls)
	}
}

func TestRunPropagatesQueryError(t *testing.T) {
	boom := errors.New("boom")
	q := &fakeQuerier{err: boom}
	_, err := Run(context.Background(), sqlRules(SeverityError, ReadsMetadata), Inputs{Engine: schema.SQLite, Querier: q})
	if !errors.Is(err, boom) || !strings.Contains(err.Error(), `rule "q"`) {
		t.Fatalf("got %v", err)
	}
}

func TestRunHierarchyOnlyOnPostgreSQL(t *testing.T) {
	rules := &Rules{Version: FormatVersion, Rules: []Rule{{Name: "h", Severity: SeverityError, Hierarchy: rule()}}}
	for _, engine := range []schema.Engine{schema.MySQL, schema.MariaDB, schema.SQLite, schema.SQLServer} {
		snapshot := validSnapshot()
		snapshot.Engine = engine
		_, err := Run(context.Background(), rules, Inputs{Engine: engine, Snapshot: &snapshot})
		if err == nil || !strings.Contains(err.Error(), "only postgresql is supported") {
			t.Fatalf("%s: got %v", engine, err)
		}
	}
	snapshot := validSnapshot()
	report, err := Run(context.Background(), rules, Inputs{Engine: schema.PostgreSQL, Snapshot: &snapshot})
	if err != nil || !report.OK || report.Rules[0].Type != "supertype_subtype" {
		t.Fatalf("unexpected: %+v, %v", report, err)
	}
}

func TestRunHierarchyRequiresSnapshot(t *testing.T) {
	rules := &Rules{Version: FormatVersion, Rules: []Rule{{Name: "h", Severity: SeverityError, Hierarchy: rule()}}}
	if _, err := Run(context.Background(), rules, Inputs{Engine: schema.PostgreSQL}); err == nil {
		t.Fatal("expected an error without a snapshot")
	}
}
