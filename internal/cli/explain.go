package cli

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/ExtroNovosib/solidify/internal/analyzer"
	"github.com/ExtroNovosib/solidify/internal/report"
)

type suppressedFinding struct {
	Check  string `json:"check"`
	Reason string `json:"reason"`
}

func runExplain(args []string, build BuildInfo) int {
	const usage = "usage: solidlint explain <fingerprint> [flags] [paths]\n       solidlint explain <prefix> -from-report=<file> [-format=text|json]"
	if len(args) == 0 {
		return configUsageError(usage)
	}
	if args[0] == "-h" || args[0] == "--help" {
		fmt.Fprintln(os.Stderr, usage)
		return 0
	}
	opts, err := commandOptions("explain", args[1:])
	if err != nil {
		return optionExit(err)
	}
	if opts.fromReport != "" {
		return explainAgentReport(args[0], opts)
	}
	raw, err := hex.DecodeString(args[0])
	if err != nil || len(raw) != 32 {
		return configUsageError("expected a 64-digit hexadecimal fingerprint (use -from-report for a prefix)")
	}
	opts.details = true
	policy, err := resolveCheckPolicy(opts, build)
	if err != nil {
		return configUsageError(err.Error())
	}
	result, err := executeAnalysis(policy)
	if err != nil {
		return configUsageError(err.Error())
	}
	for _, w := range result.warnings {
		fmt.Fprintln(os.Stderr, "solidlint: warning:", w)
	}
	for _, issue := range result.issues {
		if !strings.EqualFold(issue.Fingerprint(), args[0]) {
			continue
		}
		groups := result.candidates[issue.Fingerprint()]
		if opts.format == "json" {
			data, encodeErr := report.EncodeJSON([]analyzer.Issue{issue})
			if encodeErr != nil {
				return configUsageError(encodeErr.Error())
			}
			meta, _ := analyzer.CheckMetadata(issue.Check)
			return encodeCommandJSON(map[string]any{"findings": json.RawMessage(data), "check": describeCheck(meta), "source": sourceLine(issue), "extractionCandidates": groups})
		}
		cwd, _ := os.Getwd()
		fmt.Println(formatIssueLine(issue, cwd))
		printExplanation(issue, groups)
		return 0
	}
	return configUsageError("fingerprint not found in this scan, check targets, profile and configuration")
}

func sourceLine(issue analyzer.Issue) string {
	path := issue.Pos.Filename
	if issue.AnalysisRoot() == "" || !filepath.IsLocal(issue.PortablePath()) {
		return ""
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	lines := strings.Split(string(data), "\n")
	if issue.Pos.Line < 1 || issue.Pos.Line > len(lines) {
		return ""
	}
	return strings.TrimSpace(lines[issue.Pos.Line-1])
}

func printExplanation(issue analyzer.Issue, groups []analyzer.SymbolGroup) {
	meta, _ := analyzer.CheckMetadata(issue.Check)
	advice := describeCheck(meta)
	fmt.Printf("  %s · %s\n", issue.Severity, issue.Fingerprint())
	if line := sourceLine(issue); line != "" {
		fmt.Printf("  %d | %s\n", issue.Pos.Line, line)
	}
	fmt.Printf("  Evidence: %s\n", issue.Evidence)
	for _, metric := range issue.Metrics {
		fmt.Printf("  %s = %g", metric.Name, metric.Value)
		if metric.Comparator != "" {
			fmt.Printf(" (condition %s %g)", metric.Comparator, metric.Threshold)
		}
		fmt.Println()
	}
	for _, related := range issue.Related {
		fmt.Printf("  %s:%d  %s\n", analyzer.PortablePathForIssue(issue, related.Pos.Filename), related.Pos.Line, related.Message)
	}
	if len(groups) > 1 {
		fmt.Println("  Possible extraction candidates based on shared fields and method calls. Review ownership before splitting.")
		for _, group := range groups {
			fmt.Printf("    %s (%d methods)  %s\n", group.Label, len(group.Symbols), strings.Join(group.Symbols, ", "))
		}
	}
	fmt.Printf("  %s\n  Review exception: %s\n  solidlint checks explain %s\n", advice.Remediation, advice.Exception, issue.ID())
}
