package cli

import (
	"cmp"
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/ExtroNovosib/solidify/internal/analyzer"
)

type agentDisplay struct {
	groups                      []analyzer.FindingGroup
	workspace                   analyzer.ReviewWorkspace
	mode, scope, report, detail string
	failLevel                   analyzer.Severity
	fail, summary               bool
	limit, maxBytes             int
	compared                    bool
	existing                    int
}

type agentRow struct {
	severity               analyzer.Severity
	id, message            string
	line, column           int
	path, fingerprint, ref string
}

func renderAgent(w io.Writer, issues []analyzer.Issue, stats analyzer.ExecutionStats, cfg agentDisplay) error {
	header := agentHeader(issues, stats, cfg)
	// Reserve the complete summary, including its variable-width omitted count.
	omitted := func(shown int) string {
		return "omitted=" + strconv.Itoa(len(issues)-shown) + "\n"
	}
	if minimum := len(header) + len(omitted(0)); cfg.maxBytes >= 0 && cfg.maxBytes < minimum {
		return fmt.Errorf("-max-bytes too small for agent summary (minimum %d bytes)", minimum)
	}

	n := len(issues)
	if cfg.limit >= 0 {
		n = min(n, cfg.limit)
	}
	if cfg.summary || n == 0 {
		_, err := io.WriteString(w, header+omitted(0))
		return err
	}
	rows, err := agentRows(issues, cfg.report != "", cfg.workspace)
	if err != nil {
		return err
	}
	detail := cfg.detail
	if detail == "" && cfg.report != "" {
		detail = "index"
	}
	guidance := map[string]string{}
	if detail == "advice" {
		for _, g := range cfg.groups {
			for _, fp := range g.Fingerprints {
				if guidance[fp] == "" {
					guidance[fp] = fmt.Sprintf(" group=%q advice=%q", g.Key, g.Advice)
				}
			}
		}
	}
	var records strings.Builder
	shown := 0
	for _, row := range rows[:n] {
		line := fmt.Sprintf("%s %s %q:%d:%d %s", row.ref, row.severity, row.path,
			row.line, row.column, row.id)
		if detail != "index" {
			line += fmt.Sprintf(" %q%s", row.message, guidance[row.fingerprint])
		}
		line += "\n"
		if cfg.maxBytes >= 0 && len(header)+len(omitted(shown+1))+records.Len()+len(line) > cfg.maxBytes {
			break
		}
		records.WriteString(line)
		shown++
	}
	if _, err = io.WriteString(w, header+omitted(shown)); err != nil {
		return err
	}
	_, err = io.WriteString(w, records.String())
	return err
}

func agentHeader(issues []analyzer.Issue, stats analyzer.ExecutionStats, cfg agentDisplay) string {
	var header strings.Builder
	threshold := 0
	for k := range issues {
		if hasSeverityAtLeast(issues[k:k+1], cfg.failLevel) {
			threshold++
		}
	}
	fmt.Fprintf(&header, "mode=%s scope=%q visible=%d fail=%t fail-level=%s at-or-above=%d",
		cfg.mode, cfg.scope, len(issues), cfg.fail, cfg.failLevel, threshold)
	if cfg.compared {
		fmt.Fprintf(&header, " new=%d existing=%d", len(issues), cfg.existing)
	}

	incomplete, skipped := 0, 0
	for _, pkg := range stats.Packages {
		if !pkg.TypeComplete {
			incomplete++
		}
		if pkg.SkippedLocal {
			skipped++
		}
	}
	fmt.Fprintf(&header, "\npackages=%d incomplete-types=%d skipped-local=%d warnings=%d",
		len(stats.Packages), incomplete, skipped, len(stats.Warnings))
	gaps := make(map[string]int)
	for _, check := range stats.CheckCoverage {
		switch check.Status {
		case "not-selected", "complete", "syntax-equivalent":
		default:
			gaps[check.Status]++
		}
	}
	for _, status := range slices.Sorted(maps.Keys(gaps)) {
		fmt.Fprintf(&header, " %s=%d", status, gaps[status])
	}
	if cfg.report != "" {
		fmt.Fprintf(&header, "\nlookup: solidlint explain <prefix> -from-report=<file> file=%q", cfg.report)
	} else {
		header.WriteString("\nlookup: solidlint explain <fingerprint> (rerun with -agent-out=<file> for offline lookup)")
	}
	header.WriteByte('\n')
	return header.String()
}

func agentRows(issues []analyzer.Issue, short bool, workspace analyzer.ReviewWorkspace) ([]agentRow, error) {
	rows := make([]agentRow, len(issues))
	for k := range issues {
		i := &issues[k]
		fp := i.Fingerprint()
		rows[k] = agentRow{
			severity: i.Severity, id: i.ID(), message: i.Message,
			path: workspace.Path(i.PortablePath()), line: i.Pos.Line, column: i.Pos.Column,
			fingerprint: fp, ref: fp,
		}
	}
	if short {
		if err := shortenAgentRefs(rows); err != nil {
			return nil, err
		}
	}
	rank := map[analyzer.Severity]int{analyzer.SeverityError: 0, analyzer.SeverityWarning: 1, analyzer.SeverityNote: 2}
	slices.SortFunc(rows, func(a, b agentRow) int {
		return cmp.Or(cmp.Compare(rank[a.severity], rank[b.severity]),
			strings.Compare(a.path, b.path),
			cmp.Compare(a.line, b.line),
			cmp.Compare(a.column, b.column),
			strings.Compare(a.id, b.id),
			strings.Compare(a.fingerprint, b.fingerprint))
	})
	return rows, nil
}

// In lexical order, only adjacent fingerprints can determine the shortest
// unique prefix. Include rows that will later be omitted by display limits.
func shortenAgentRefs(rows []agentRow) error {
	slices.SortFunc(rows, func(a, b agentRow) int { return strings.Compare(a.fingerprint, b.fingerprint) })
	for k := range rows {
		fp := rows[k].fingerprint
		rows[k].ref = fp[:8]
		if k == 0 {
			continue
		}
		prev := &rows[k-1]
		if fp == prev.fingerprint {
			return fmt.Errorf("duplicate agent fingerprint %s", fp)
		}
		n := 8
		for fp[:n] == prev.fingerprint[:n] {
			n++
		}
		prev.ref = prev.fingerprint[:max(n, len(prev.ref))]
		rows[k].ref = fp[:n]
	}
	return nil
}
