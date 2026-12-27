package cli

import (
	"bytes"
	"go/token"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/ExtroNovosib/solidify/internal/analyzer"
)

func renderAgentForTest(t *testing.T, issues []analyzer.Issue, stats analyzer.ExecutionStats, cfg agentDisplay) string {
	t.Helper()
	var buf bytes.Buffer
	if err := renderAgent(&buf, issues, stats, cfg); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

func TestAgentDisplayBudget(t *testing.T) {
	cfg := agentDisplay{mode: "auto", scope: "all", detail: "message", report: "r\n\x1b.json", fail: true, failLevel: analyzer.SeverityWarning, limit: -1, maxBytes: -1}
	issues := []analyzer.Issue{
		{Severity: analyzer.SeverityNote, Check: analyzer.CheckSRPLargeType, Pos: token.Position{Filename: "a.go"}, Message: "note"},
		{Severity: analyzer.SeverityWarning, Check: analyzer.CheckSRPLargeType, Pos: token.Position{Filename: "z\n.go"}, Message: "日本語\r\n\x1b[31m\u202e"},
	}
	stats := analyzer.ExecutionStats{
		Packages:      []analyzer.PackageAnalysisStats{{Package: "broken"}},
		CheckCoverage: []analyzer.CheckCoverageStats{{Status: "partial"}, {Status: "conservative"}, {Status: "not-selected"}},
		Warnings:      []string{"broken"},
	}
	render := func() string { return renderAgentForTest(t, issues, stats, cfg) }
	full := render()
	if issues[0].Severity != analyzer.SeverityNote {
		t.Fatal("display changed canonical order")
	}
	slices.Reverse(issues)
	if render() != full {
		t.Fatal("input order affected output")
	}
	for _, want := range []string{"visible=2", "incomplete-types=1", "warnings=1", "conservative=1 partial=1", "at-or-above=1", "omitted=0", issues[0].Fingerprint()[:8] + " warning", `"z\n.go"`, `日本語\r\n\x1b[31m\u202e`} {
		if !strings.Contains(full, want) {
			t.Fatalf("missing %q in %q", want, full)
		}
	}
	if strings.ContainsAny(full, "\r\x1b\u202e") || strings.Contains(full, "new=") || strings.Count(full, "\n") != 6 {
		t.Fatalf("unsafe or unexpected output %q", full)
	}
	cfg.limit = 1
	one := render()
	if !strings.Contains(one, " warning ") || strings.Contains(one, " note ") {
		t.Fatalf("unexpected priority %q", one)
	}
	cfg.limit = 0
	minimum := render()
	if !strings.Contains(minimum, "omitted=2") || !strings.Contains(minimum, "at-or-above=1") || !strings.Contains(minimum, "-from-report=") {
		t.Fatalf("incomplete summary %q", minimum)
	}
	cfg.limit = -1
	for budget := len(minimum); budget <= len(full); budget++ {
		cfg.maxBytes = budget
		want := minimum
		if budget >= len(one) {
			want = one
		}
		if budget >= len(full) {
			want = full
		}
		if got := render(); got != want || len(got) > budget || !utf8.ValidString(got) {
			t.Fatalf("budget %d: got %q want %q", budget, got, want)
		}
	}
	cfg.maxBytes = len(minimum) - 1
	var buf bytes.Buffer
	if err := renderAgent(&buf, issues, stats, cfg); err == nil || buf.Len() != 0 {
		t.Fatalf("undersized budget returned %v, output %q", err, buf.String())
	}
}

func TestAgentDisplaySummary(t *testing.T) {
	cfg := agentDisplay{mode: "syntax", scope: "new", compared: true, existing: 4, failLevel: analyzer.SeverityWarning, limit: -1, maxBytes: -1, summary: true}
	empty := renderAgentForTest(t, nil, analyzer.ExecutionStats{}, cfg)
	if !strings.Contains(empty, "new=0 existing=4") || strings.Contains(empty, "resolved=") || !strings.Contains(empty, "omitted=0") {
		t.Fatalf("empty comparison %q", empty)
	}
	issues := []analyzer.Issue{{Severity: analyzer.SeverityNote, Check: analyzer.CheckSRPLargeType, Message: "hidden"}}
	got := renderAgentForTest(t, issues, analyzer.ExecutionStats{}, cfg)
	if strings.Contains(got, "hidden") || !strings.Contains(got, "at-or-above=0") || !strings.Contains(got, "omitted=1") {
		t.Fatalf("note-only summary %q", got)
	}
	cfg.summary = false
	got = renderAgentForTest(t, issues, analyzer.ExecutionStats{}, cfg)
	if !strings.Contains(got, issues[0].Fingerprint()) || !strings.Contains(got, "-agent-out=") {
		t.Fatalf("live lookup %q", got)
	}
}

func TestShortenAgentRefs(t *testing.T) {
	rows := []agentRow{{fingerprint: "abcdef0125a"}, {fingerprint: "abcdef011aa"}, {fingerprint: "abcdef011ab"}}
	if err := shortenAgentRefs(rows); err != nil {
		t.Fatal(err)
	}
	for k, want := range []string{"abcdef011aa", "abcdef011ab", "abcdef012"} {
		if rows[k].ref != want {
			t.Errorf("row %d: %s want %s", k, rows[k].ref, want)
		}
	}
	if err := shortenAgentRefs([]agentRow{rows[0], rows[0]}); err == nil {
		t.Fatal("accepted duplicate fingerprint")
	}
}

func TestAgentDisplayLocationOrder(t *testing.T) {
	makeIssue := func(path string, line, col int, check analyzer.CheckID, subject string) analyzer.Issue {
		return analyzer.Issue{Severity: analyzer.SeverityWarning, Check: check, Subject: subject, Message: subject,
			Pos: token.Position{Filename: path, Line: line, Column: col}}
	}
	issues := []analyzer.Issue{
		makeIssue("b.go", 1, 1, analyzer.CheckSRPLargeType, "B"),
		makeIssue("a.go", 11, 1, analyzer.CheckSRPLargeType, "A"),
		makeIssue("a.go", 2, 3, analyzer.CheckSRPLargeType, "C"),
		makeIssue("a.go", 2, 2, analyzer.CheckSRPLargeType, "D"),
		makeIssue("a.go", 2, 2, analyzer.CheckSRPDataClump, "E"),
		makeIssue("a.go", 2, 2, analyzer.CheckSRPDataClump, "F"),
	}
	rows, err := agentRows(issues, true, analyzer.ReviewWorkspace{})
	if err != nil {
		t.Fatal(err)
	}
	if rows[0].fingerprint >= rows[1].fingerprint || rows[0].id != string(analyzer.CheckSRPDataClump) || rows[1].id != string(analyzer.CheckSRPDataClump) {
		t.Fatal("check or fingerprint ordering changed")
	}
	for k, want := range []string{"D", "C", "A", "B"} {
		if got := rows[k+2].message; got != want {
			t.Errorf("got %s want %s", got, want)
		}
	}
}
