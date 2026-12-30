package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ExtroNovosib/solidify/internal/analyzer"
	"github.com/ExtroNovosib/solidify/internal/review"
)

var queryCommands = map[string]string{
	"plan_change": "plan-change", "get_edit_context": "edit-context",
	"find_similar_implementations": "similar", "get_architecture_rules": "rules",
	"get_blast_radius": "blast-radius", "get_affected_tests": "affected-tests",
}

func queryCommand(command string) bool {
	for _, v := range queryCommands {
		if v == command {
			return true
		}
	}
	return false
}

func (o checkOptions) validateQuery(command string) error {
	for _, f := range []string{"before", "focus", "out", "interface", "constructor", "summary", "write-baseline", "print-config", "version", "new-from", "changed-from", "agent-out", "json-out", "stats-out", "sarif-out", "from-report", "ranked", "extended", "change-scope", "enforce-change", "candidate", "agent-detail", "group-by", "timings", "details", "interval", "previous", "compare-threshold", "baseline"} {
		if o.set[f] {
			return fmt.Errorf("%s does not accept -%s", command, f)
		}
	}
	if !slices.Contains([]string{"agent", "text", "json"}, o.format) {
		return errors.New("expected text, agent or json")
	}
	if o.set["max-bytes"] && o.maxBytes < 1 || o.set["max-tokens"] && o.maxTokens < 1 || o.set["limit"] && o.limit < 1 {
		return errors.New("query display limits must be positive")
	}
	return validateSelector(command, o)
}

func validateSelector(command string, o checkOptions) error {
	selectors := 0
	for _, s := range []string{o.symbol, o.file, o.pkg, o.from} {
		if s != "" {
			selectors++
		}
	}
	switch {
	case selectors != 1 && (selectors != 0 || command != "rules"):
		return errors.New("choose one symbol, file, package or Git revision")
	case o.from != "" && command != "affected-tests", o.pkg != "" && command != "rules":
		return errors.New("from requires affected-tests, package requires rules")
	case o.line < 0 || o.file == "" && o.line != 0, o.file != "" && (!filepath.IsLocal(o.file) || !strings.HasSuffix(o.file, ".go")):
		return errors.New("expected a relative Go source path and positive line")
	case o.file != "" && o.line == 0 && command != "affected-tests":
		return errors.New("file selection requires a line")
	case (command == "plan-change") != (o.operation != ""):
		return errors.New("operation required only for plan-change")
	case command != "similar" && (o.includeGenerated || o.includeVendor):
		return errors.New("vendor and generated examples require similar")
	}
	return nil
}

// Query the change list directly. Removed files and build constraints must
// remain visible even when changedSources would require a full lint scan.
func queryChanges(rev revision, workspace analyzer.ReviewWorkspace) ([]string, error) {
	tracked, err := git(rev.root, nil, "diff", "--no-ext-diff", "--no-renames", "--name-only", "-z", rev.commit, "--")
	if err != nil {
		return nil, err
	}
	others, err := git(rev.root, nil, "ls-files", "--others", "--exclude-standard", "-z")
	if err != nil {
		return nil, err
	}
	files := []string{}
	for _, f := range strings.Split(tracked+others, "\x00") {
		if strings.HasSuffix(f, ".go") {
			files = append(files, workspace.SourceKey(filepath.Join(rev.root, f)))
		}
	}
	slices.Sort(files)
	return slices.Compact(files), nil
}

func queryOptions(cmd string, o checkOptions) review.QueryOptions {
	return review.QueryOptions{Kind: cmd, Name: o.symbol, Package: o.pkg, File: filepath.ToSlash(o.file), Line: o.line, Operation: o.operation, IncludeTests: o.includeTests, IncludeGenerated: o.includeGenerated, IncludeVendor: o.includeVendor}
}

func semanticRecords(a architectureContext, q review.QueryOptions) ([]review.Record, error) {
	rows, err := review.Query(a.Index, a.Policy, q)
	if err != nil {
		return nil, err
	}
	return append(rows, coverageRecords(a)...), nil
}

func coverageRecords(a architectureContext) []review.Record {
	var rows []review.Record
	for i, w := range a.Coverage.Warnings {
		rows = append(rows, review.Record{Section: "warnings", Ref: fmt.Sprintf("warning/%d", i), Value: w})
	}
	for _, l := range a.Index.Limitations {
		rows = append(rows, review.Record{Section: "limitations", Ref: queryDigest(l), Value: l})
	}
	// Cache counters describe this invocation, not the semantic generation.
	a.Coverage.Groups = nil
	rows = append(rows, review.Record{Section: "coverage", Ref: "execution", Value: a.Coverage})
	return rows
}

func contextRecords(a architectureContext, summary bool) []review.Record {
	rows := make([]review.Record, 0, len(a.Index.Symbols))
	for _, s := range a.Index.Symbols {
		var value any = s
		if summary {
			value = struct {
				Kind string `json:"kind"`
				File string `json:"file"`
				Line int    `json:"line"`
			}{s.Kind, s.Location.Path, s.Location.Line}
		}
		rows = append(rows, review.Record{Section: "symbols", Ref: s.Qualified, Value: value})
	}
	for _, g := range a.Index.Groups {
		rows = append(rows, review.Record{Section: "groups", Ref: g.Key, Value: g})
	}
	for _, r := range analyzer.DependencyFlows(a.Index) {
		rows = append(rows, review.Record{Section: "risks", Ref: r.Key, Value: r})
	}
	rows = append(rows, review.Record{Section: "policy", Ref: a.PolicySource, Value: a.Policy})
	return append(rows, coverageRecords(a)...)
}

func runQuery(command string, args []string, build BuildInfo) int {
	o, err := commandOptions(command, args)
	if err != nil {
		return optionExit(err)
	}
	if command == "affected-tests" {
		o.includeTests = true
	}
	if o.view == "" && o.format != "agent" {
		o.view = "full"
	}
	opts, err := pageSettings(o.view, o.sections, o.cursor, o.limit, o.maxTokens, o.maxBytes)
	if err != nil {
		return configUsageError(err.Error())
	}
	o.session = new(analyzer.WorkspaceSession)
	p, err := resolveCheckPolicy(o, build)
	if err != nil {
		return configUsageError(err.Error())
	}
	a, err := loadContext(p)
	if err != nil {
		return configUsageError(err.Error())
	}
	opts.budget-- // Include stdout's final newline.
	full, err := cliQueryPage(command, o, a, opts)
	if err != nil {
		return configUsageError(err.Error())
	}
	page, err := full.page(opts)
	if err != nil {
		return configUsageError(err.Error())
	}
	return printQuery(page, o.format)
}

func printQuery(p evidencePage, format string) int {
	var out strings.Builder
	if format == "json" {
		b, err := json.Marshal(p)
		if err != nil {
			return configUsageError(err.Error())
		}
		out.Write(b)
		out.WriteByte('\n')
	} else {
		fmt.Fprintf(&out, "%s %d/%d omitted=%d incomplete=%d skipped=%d warnings=%d limitations=%d\n", p.ResultID, p.Returned, p.Total, p.Omitted, p.Coverage.Incomplete, p.Coverage.Skipped, p.Coverage.Warnings, p.Coverage.Limitations)
		fmt.Fprintf(&out, "sections=%s\n", strings.Join(p.Sections, ","))
		for _, r := range p.Records {
			data, _ := json.Marshal(r.Value)
			fmt.Fprintf(&out, "%s %q %s\n", r.Section, r.Ref, data)
		}
		if p.Cursor != "" {
			fmt.Fprintf(&out, "cursor=%s\n", p.Cursor)
		}
	}
	if _, err := fmt.Fprint(os.Stdout, out.String()); err != nil {
		return configUsageError(err.Error())
	}
	return 0
}

func cliQueryPage(command string, o checkOptions, a architectureContext, opts pageOptions) (evidencePage, error) {
	q := queryOptions(command, o)
	revisionID := ""
	if o.from != "" {
		rev, e := resolveRevision(o.paths, o.from)
		if e != nil {
			return evidencePage{}, e
		}
		revisionID = rev.commit
		q.ChangedFiles, e = queryChanges(rev, a.workspace)
		if e != nil {
			return evidencePage{}, e
		}
	}
	rows, err := semanticRecords(a, q)
	if err != nil {
		return evidencePage{}, err
	}
	stamp, e := watchSnapshot(o)
	if e != nil {
		return evidencePage{}, e
	}
	id := queryDigest([]any{rows, q, o.view, o.sections, opts.budget, opts.limit, o.paths, stamp, o.from, revisionID})
	meta := evidencePage{ResultID: id, Coverage: coverageSummary(a.Coverage, a.Index.Limitations)}
	return preparePage(meta, rows, opts)
}
