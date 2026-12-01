package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"

	"github.com/jmeiracorbal/schema-guard/audit"
)

// runAudit evaluates the rules. It inspects the schema only when a rule needs
// the snapshot, so sql-only rule files never trigger a full catalog read.
func runAudit(ctx context.Context, conn *connection, rules *audit.Rules, cfg settings, stdout, stderr io.Writer) int {
	inputs := audit.Inputs{Engine: conn.engine, Querier: conn.inspector, AllowData: cfg.allowData}
	if rules.UsesSnapshot() {
		actual, err := conn.inspector.Inspect(ctx)
		if err != nil {
			return exitFromError(err, stderr)
		}
		inputs.Snapshot = &actual
	}
	report, err := audit.Run(ctx, rules, inputs)
	if err != nil {
		return exitFromError(err, stderr)
	}
	if cfg.format == "json" {
		data, err := json.MarshalIndent(report, "", "  ")
		if err != nil {
			return exitFromError(err, stderr)
		}
		if _, err := stdout.Write(append(data, '\n')); err != nil {
			return exitFromError(err, stderr)
		}
	} else if err := writeAuditText(stdout, report); err != nil {
		return exitFromError(err, stderr)
	}
	if !report.OK {
		return ExitAudit
	}
	return ExitOK
}

func writeAuditText(out io.Writer, report audit.Report) error {
	status := "passed"
	if !report.OK {
		status = "failed"
	}
	if _, err := fmt.Fprintf(out, "Audit %s: %d rule(s), %d error(s), %d warning(s)\n",
		status, len(report.Rules), report.ErrorCount, report.WarningCount); err != nil {
		return err
	}
	for _, rule := range report.Rules {
		if rule.ViolationCount == 0 {
			continue
		}
		if _, err := fmt.Fprintf(out, "[%s] %s: %d violation(s)\n", rule.Severity, rule.Name, rule.ViolationCount); err != nil {
			return err
		}
		for _, v := range rule.Violations {
			line := v.Subject
			if v.Detail != "" {
				line += ": " + v.Detail
			}
			if _, err := fmt.Fprintf(out, "  - %s\n", line); err != nil {
				return err
			}
		}
		if rule.ViolationCount > len(rule.Violations) {
			if _, err := fmt.Fprintf(out, "  … and %d more\n", rule.ViolationCount-len(rule.Violations)); err != nil {
				return err
			}
		}
	}
	return nil
}
