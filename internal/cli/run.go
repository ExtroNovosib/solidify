// Command solidlint is a typed, heuristic static analyzer for SOLID design smells.
package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"

	"github.com/ExtroNovosib/solidify/internal/analyzer"
	baselinepkg "github.com/ExtroNovosib/solidify/internal/baseline"
)

type BuildInfo struct {
	Version   string
	Commit    string
	BuildDate string
}

// Run dispatches explicit commands while preserving the v0.1 leading-flag and
// path-only invocation as an implicit check command.
func Run(args []string, build BuildInfo) int {
	if len(args) == 1 && (args[0] == "help" || args[0] == "--help" || args[0] == "-h") {
		return runTopLevelHelp()
	}
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		return runCheckCommand(args, build)
	}
	if queryCommand(args[0]) {
		return runQuery(args[0], args[1:], build)
	}
	switch args[0] {
	case "snapshot", "verify", "context", "impact", "simulate", "review":
		return runReviewCommand(args[0], args[1:], build)
	case "policy":
		return runPolicy(args[1:], build)
	case "mcp":
		return runMCP(args[1:], build)
	case "check":
		return runCheckCommand(args[1:], build)
	case "init":
		return runInit(args[1:], build)
	case "doctor":
		return runDoctor(args[1:], build)
	case "watch":
		return runWatch(args[1:], build)
	case "evaluate":
		return runEvaluate(args[1:], build)
	case "tune":
		return runTune(args[1:], build)
	case "lsp":
		return runLSP(args[1:], build)
	case "explain":
		return runExplain(args[1:], build)
	case "checks":
		return runChecksCommand(args[1:])
	case "config":
		return runConfigCommand(args[1:])
	case "baseline":
		return runBaselineCommand(args[1:], build)
	case "stats":
		return runStatsCommand(args[1:], build)
	default:
		return runCheckCommand(args, build)
	}
}

func runTopLevelHelp() int {
	_, _ = fmt.Fprintln(os.Stderr, "solidlint checks Go source for heuristic SOLID design smells.")
	_, _ = fmt.Fprintln(os.Stderr, "\nUsage: solidlint [check] [flags] <path> [<path> ...]")
	_, _ = fmt.Fprintln(os.Stderr, "       solidlint <command> [arguments]")
	_, _ = fmt.Fprintln(os.Stderr, "\nCommands:")
	_, _ = fmt.Fprintln(os.Stderr, `  context    inspect package or symbol relationships
  policy     show architecture rules and scope
  snapshot   save full analysis with -out=<file>
  verify     compare against -before=<snapshot> [-focus=<fingerprint>]
  impact     review new paths and findings with -from=<revision>
  simulate   compare -candidate=<diff> options against -before=<snapshot>
  review     compare -before=<snapshot> and -from=<revision> with the full check
  plan-change      plan -operation for a symbol or source location
  edit-context     inspect dependencies and consumers of a declaration
  similar          find comparable implementations
  rules            inspect applicable architecture policy
  blast-radius     trace affected callers and packages
  affected-tests   identify relevant Go tests for a symbol, file, or revision
  mcp        serve local review tools over stdio`)
	_, _ = fmt.Fprintln(os.Stderr, "  check      analyze one or more packages; this is also the default command")
	_, _ = fmt.Fprintln(os.Stderr, "  init       generate configuration or CI templates, or use --guided")
	_, _ = fmt.Fprintln(os.Stderr, "  doctor     diagnose Go, configuration, types and plugin coverage")
	_, _ = fmt.Fprintln(os.Stderr, "  watch      rerun checks after changes to Go sources or policy")
	_, _ = fmt.Fprintln(os.Stderr, "  evaluate   review coverage, suppressions, debt and threshold sensitivity")
	_, _ = fmt.Fprintln(os.Stderr, "  tune       preview threshold recommendations without changing files")
	_, _ = fmt.Fprintln(os.Stderr, "  lsp        serve editor diagnostics and code actions over stdio")
	_, _ = fmt.Fprintln(os.Stderr, "  explain    explain a finding by its fingerprint")
	_, _ = fmt.Fprintln(os.Stderr, "  checks     list checks or explain one check")
	_, _ = fmt.Fprintln(os.Stderr, "  config     initialize, validate, or print the configuration schema")
	_, _ = fmt.Fprintln(os.Stderr, "  baseline   initialize, update, diff, or prune accepted findings")
	_, _ = fmt.Fprintln(os.Stderr, "  stats      report selected checks, cache activity, and analysis coverage")
	_, _ = fmt.Fprintln(os.Stderr, "  help       show this command overview")
	_, _ = fmt.Fprintln(os.Stderr, "\nExamples:")
	_, _ = fmt.Fprintln(os.Stderr, "  solidlint check ./...")
	_, _ = fmt.Fprintln(os.Stderr, "  solidlint check -format=agent -agent-out=review.json ./...")
	_, _ = fmt.Fprintln(os.Stderr, "  solidlint explain <prefix> -from-report=review.json")
	_, _ = fmt.Fprintln(os.Stderr, "  solidlint checks explain SOLID-I/fat-interface -format=json")
	_, _ = fmt.Fprintln(os.Stderr, "  solidlint stats -format=json ./...")
	_, _ = fmt.Fprintln(os.Stderr, "\nRun `solidlint check --help` for analyzer flags.")
	return 0
}

func validFailLevel(level string) bool {
	return level == string(analyzer.SeverityNote) ||
		level == string(analyzer.SeverityWarning) ||
		level == string(analyzer.SeverityError)
}

func isBrokenPipe(err error) bool {
	if runtime.GOOS == "windows" {
		// WriteFile can report ERROR_NO_DATA while the reader is closing.
		const (
			errorBrokenPipe syscall.Errno = 109
			errorNoData     syscall.Errno = 232
		)
		if errors.Is(err, errorBrokenPipe) || errors.Is(err, errorNoData) {
			return true
		}
	}
	return errors.Is(err, syscall.EPIPE)
}

func hasSeverityAtLeast(issues []analyzer.Issue, minimum analyzer.Severity) bool {
	rank := map[analyzer.Severity]int{
		analyzer.SeverityNote: 1, analyzer.SeverityWarning: 2, analyzer.SeverityError: 3,
	}
	for _, issue := range issues {
		if rank[issue.Severity] >= rank[minimum] {
			return true
		}
	}
	return false
}

func filterIssues(in []analyzer.Issue, excludes []string) []analyzer.Issue {
	out := in[:0]
	for _, issue := range in {
		if !analyzer.Excluded(filepath.ToSlash(issue.Pos.Filename), excludes) {
			out = append(out, issue)
		}
	}
	return out
}

func filterBaseline(in []analyzer.Issue, accepted map[string]bool) []analyzer.Issue {
	return baselinepkg.Filter(in, accepted)
}

func staleBaseline(accepted map[string]bool, current []analyzer.Issue) []string {
	return baselinepkg.Stale(accepted, current)
}

func parseRules(spec string) (map[analyzer.Rule]bool, error) {
	codeToRule := map[string]analyzer.Rule{
		"S": analyzer.RuleSRP, "O": analyzer.RuleOCP, "L": analyzer.RuleLSP,
		"I": analyzer.RuleISP, "D": analyzer.RuleDIP,
	}
	enabled := map[analyzer.Rule]bool{}
	for _, part := range strings.Split(spec, ",") {
		part = strings.TrimSpace(strings.ToUpper(part))
		if part == "" {
			continue
		}
		rule, ok := codeToRule[part]
		if !ok {
			return nil, fmt.Errorf("unknown rule %q (expected one of S,O,L,I,D)", part)
		}
		enabled[rule] = true
	}
	if len(enabled) == 0 {
		return nil, fmt.Errorf("no rules selected")
	}
	return enabled, nil
}
