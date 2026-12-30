package cli

import (
	"errors"
	"fmt"

	"github.com/ExtroNovosib/solidify/internal/report"
	"github.com/ExtroNovosib/solidify/internal/review"
)

func validateConsolidated(o checkOptions) error {
	switch {
	case o.before == "" && o.from == "":
		return errors.New("review requires -before=<snapshot> or -from=<revision> or both")
	case o.set["before"] && o.before == "" || o.set["from"] && o.from == "" || o.set["change-scope"] && o.changeScope == "":
		return errors.New("empty comparison input or scope")
	case o.set["focus"] && (o.focus == "" || o.before == ""):
		return errors.New("review -focus requires a fingerprint and -before")
	}
	return review.ValidateChanges(o.changeScope, o.enforceChanges)
}

func runConsolidated(p checkPolicy, build BuildInfo) int {
	out, code, err := consolidatedReview(p, build, report.Snapshot{})
	if err != nil {
		return configUsageError(err.Error())
	}
	if p.options.format == "json" {
		if encodeCommandJSON(out) != 0 {
			return 2
		}
	} else {
		printConsolidated(out)
	}
	return code
}

// The CLI loads a before path here so an unreadable snapshot does not discard
// the independent check and Git stages. MCP supplies an already bound snapshot.
func consolidatedReview(p checkPolicy, build BuildInfo, before report.Snapshot) (report.Consolidated, int, error) {
	o := p.options
	out := report.Consolidated{SchemaVersion: 1, Behavior: "untested", Verdict: "PASS", Scope: o.changeScope,
		Diagnostics: []report.ChangeDiagnostic{}, Alternatives: []report.Alternative{}, Limitations: []string{}}
	if err := review.ValidateChanges(o.changeScope, o.enforceChanges); err != nil {
		return out, 2, err
	}
	var beforeErr error
	if o.before != "" && before.Kind == "" {
		before, beforeErr = loadSnapshot(o.before)
	}
	verify := before.Kind != "" || beforeErr != nil
	if !verify && o.from == "" {
		return out, 2, errors.New("no comparison requested")
	}
	p.options.extended = true
	after, err := captureSnapshot(p, build)
	out.Check = fullCheckStage(&after.Review, err)
	if err != nil {
		if verify {
			out.Verify = &report.Comparison{ExitCode: 2, Error: errors.Join(beforeErr, err).Error()}
		}
		if o.from != "" {
			out.Impact = &report.Comparison{ExitCode: 2, Error: err.Error()}
		}
		out.ExitCode, out.Verdict = 2, "ERROR"
		return out, 2, nil
	}
	out.ExitCode = out.Check.ExitCode
	out.Alternatives, err = review.Alternatives(after, "")
	if err != nil {
		return out, 2, err
	}
	if verify {
		var v report.Verification
		if beforeErr == nil {
			v, beforeErr = compareSnapshots(before, after, o.focus)
		}
		out.Verify = addComparison(&out, o, "verify", before, after, v, beforeErr)
	}
	if o.from != "" {
		v, base, hash, impactErr := compareRevision(p, build, o.from, after)
		out.Impact = addComparison(&out, o, "impact", base, after, v, impactErr)
		out.Impact.Revision = hash
	}
	switch out.ExitCode {
	case 2:
		out.Verdict = "ERROR"
	case 1:
		out.Verdict = "REVIEW_REQUIRED"
		if out.Check.ExitCode == 1 || regression(out.Verify) || regression(out.Impact) {
			out.Verdict = "REGRESSION"
		}
	}
	return out, out.ExitCode, nil
}

// A strict baseline rejection is a check failure. A later snapshot
// materialization error still leaves a completed check available.
func fullCheckStage(current *report.AgentReview, captureErr error) report.FullCheck {
	if current.Kind != "review" && captureErr != nil {
		code := 2
		if errors.Is(captureErr, errStaleBaseline) || errors.Is(captureErr, errExpiredBaseline) {
			code = 1
		}
		return report.FullCheck{ExitCode: code, Error: captureErr.Error()}
	}
	stage := report.FullCheck{Review: current}
	for _, f := range current.Findings {
		if current.Fail && blocks(f.Severity, current.FailLevel) {
			stage.ExitCode = 1
			break
		}
	}
	return stage
}

func regression(stage *report.Comparison) bool {
	return stage != nil && stage.Result != nil && stage.Result.Verdict == "REGRESSION"
}

func addComparison(out *report.Consolidated, o checkOptions, name string, before, after report.Snapshot, v report.Verification, err error) *report.Comparison {
	if err != nil {
		out.ExitCode = 2
		return &report.Comparison{Error: err.Error(), ExitCode: 2}
	}
	stage := &report.Comparison{Result: &v}
	if v.Verdict != "PASS" {
		stage.ExitCode = 1
	}
	out.ExitCode = max(stage.ExitCode, out.ExitCode)
	diagnostics, limits := review.Diagnostics(before, after, v, name, o.changeScope, o.enforceChanges)
	out.Diagnostics = append(out.Diagnostics, diagnostics...)
	out.Limitations = append(out.Limitations, limits...)
	for _, d := range diagnostics {
		if d.Enforced {
			out.ExitCode = max(1, out.ExitCode)
		}
	}
	return stage
}

func printConsolidated(out report.Consolidated) {
	fmt.Printf("%s  exit=%d behavior=%s\n", out.Verdict, out.ExitCode, out.Behavior)
	fmt.Printf("check exit=%d\n", out.Check.ExitCode)
	if out.Check.Error != "" {
		fmt.Printf("  %q\n", out.Check.Error)
	} else {
		fmt.Printf("  %d visible findings\n", out.Check.Review.Totals.Visible)
		printItems("warnings", out.Check.Review.Stats.Warnings)
		for _, f := range out.Check.Review.Findings {
			fmt.Printf("  %s %s %q:%d %s %q\n", f.Severity, f.ID, f.File, f.Line, f.Fingerprint, f.Message)
		}
	}
	for _, item := range []struct {
		name  string
		stage *report.Comparison
	}{{"verify", out.Verify}, {"impact", out.Impact}} {
		if item.stage == nil {
			continue
		}
		fmt.Printf("%s exit=%d %s\n", item.name, item.stage.ExitCode, item.stage.Revision)
		if item.stage.Error != "" {
			fmt.Printf("  %q\n", item.stage.Error)
		} else {
			printVerification(*item.stage.Result)
		}
	}
	for _, d := range out.Diagnostics {
		fmt.Printf("  %s %s confidence=%s enforced=%t\n    %q -> %q\n", d.Comparison, d.ID, d.Confidence, d.Enforced, d.Before, d.After)
		for _, loc := range d.Locations {
			fmt.Printf("    %q:%d %q\n", loc.Path, loc.Line, loc.Symbol)
		}
		fmt.Printf("    Exception %q\n    Uncertainty %q\n    Correction %q\n", d.Exception, d.Uncertainty, d.Correction)
	}
	for _, a := range out.Alternatives {
		fmt.Printf("  %s option %d (%s, %q) %q\n", a.Fingerprint, a.Rank, a.Compatibility, a.Scope, a.Action)
		printItems("methods", a.Methods)
		printItems("fields", a.Fields)
		printItems("dependencies", a.Dependencies)
		printItems("tests", a.Tests)
		fmt.Printf("    API %q\n    Exception %q\n    Uncertainty %q\n", a.API, a.Exception, a.Uncertainty)
	}
	printItems("limitations", out.Limitations)
}
