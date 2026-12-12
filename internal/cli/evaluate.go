package cli

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/ExtroNovosib/solidify/internal/analyzer"
	baselinepkg "github.com/ExtroNovosib/solidify/internal/baseline"
	configpkg "github.com/ExtroNovosib/solidify/internal/config"
)

// Evaluate uses the same identities as enforcement, but never changes the
// policy, source directives or accepted debt.
type evaluation struct {
	Version      string                        `json:"version"`
	Findings     int                           `json:"findings"`
	ByCheck      map[string]int                `json:"byCheck"`
	ByPackage    map[string]int                `json:"byPackage"`
	Suppressions map[string]map[string]int     `json:"suppressions"`
	Recurring    []baselinepkg.Entry           `json:"recurring"`
	Expired      []baselinepkg.Entry           `json:"expired"`
	Incomplete   []string                      `json:"incomplete"`
	Coverage     []analyzer.CheckCoverageStats `json:"coverage"`
	Warnings     []string                      `json:"warnings"`
	Previous     *findingChanges               `json:"previous,omitempty"`
	Thresholds   *findingChanges               `json:"thresholdComparison,omitempty"`
	Boundary     map[string]int                `json:"nearThreshold"`
	Alternative  map[string]int                `json:"alternative,omitempty"`
	Tuning       *tuningSummary                `json:"tuning,omitempty"`
}

type findingChanges struct {
	Added     []string           `json:"added"`
	Removed   []string           `json:"removed"`
	Unchanged int                `json:"unchanged"`
	Details   []thresholdFinding `json:"details,omitempty"`
}

type thresholdFinding struct {
	Change      string            `json:"change"`
	Fingerprint string            `json:"fingerprint"`
	ID          string            `json:"id"`
	Rule        analyzer.Rule     `json:"rule"`
	Subject     string            `json:"subject"`
	File        string            `json:"file"`
	Line        int               `json:"line"`
	Column      int               `json:"column"`
	Metrics     []thresholdChange `json:"metrics"`
}

type thresholdChange struct {
	Key        string  `json:"key"`
	Value      float64 `json:"value"`
	Comparator string  `json:"comparator"`
	Old        int     `json:"oldThreshold"`
	New        int     `json:"newThreshold"`
}

func fingerprints(issues []analyzer.Issue) map[string]bool {
	set := map[string]bool{}
	for _, issue := range issues {
		set[issue.Fingerprint()] = true
	}
	return set
}

func compareFindings(before, after map[string]bool) *findingChanges {
	result := &findingChanges{Added: []string{}, Removed: []string{}}
	for key := range before {
		if after[key] {
			result.Unchanged++
		} else {
			result.Removed = append(result.Removed, key)
		}
	}
	for key := range after {
		if !before[key] {
			result.Added = append(result.Added, key)
		}
	}
	sort.Strings(result.Added)
	sort.Strings(result.Removed)
	return result
}

func previousFingerprints(path string) (map[string]bool, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var rows []struct {
		Schema      int    `json:"schemaVersion"`
		Version     int    `json:"fingerprintVersion"`
		Fingerprint string `json:"fingerprint"`
	}
	if err := json.Unmarshal(data, &rows); err != nil || rows == nil {
		return nil, fmt.Errorf("expected a solidlint JSON findings array in %q", path)
	}
	set := map[string]bool{}
	for _, row := range rows {
		b, decodeErr := hex.DecodeString(row.Fingerprint)
		if decodeErr != nil || len(b) != 32 || set[row.Fingerprint] || row.Schema != 3 || row.Version != 4 {
			return nil, fmt.Errorf("invalid, duplicate or incompatible fingerprint in %q", path)
		}
		set[row.Fingerprint] = true
	}
	return set, nil
}

// Count a finding at most once if a triggering metric is within one
// unit of its boundary. This is a review signal, not a verdict.
func nearThreshold(m analyzer.Metric) bool {
	return triggers(m) && math.Abs(m.Value-m.Threshold) <= 1
}

func evaluatePolicy(policy checkPolicy, build BuildInfo, tune bool) (evaluation, error) {
	policy.options.evaluate = true
	result, err := executeAnalysis(policy)
	if err != nil {
		return evaluation{}, err
	}
	thresholds := analyzer.EffectiveThresholds(policy.config)
	e, samples := summarizeEvaluation(result, thresholds, tune)
	e.Version = build.Version
	current := fingerprints(result.issues)
	if path := policy.options.baselinePath; path != "" {
		base, readErr := baselinepkg.ReadAt(path, time.Now().UTC())
		if readErr != nil {
			return evaluation{}, readErr
		}
		e.Expired = base.Expired
		for _, entry := range base.Document.Entries {
			if current[entry.Fingerprint] && base.Accepted[entry.Fingerprint] {
				e.Recurring = append(e.Recurring, entry)
			}
		}
	}
	if path := policy.options.previous; path != "" {
		prev, readErr := previousFingerprints(path)
		if readErr != nil {
			return evaluation{}, readErr
		}
		e.Previous = compareFindings(prev, current)
	}
	changes := policy.options.compare
	if tune {
		e.Tuning, changes = suggestThresholds(samples, thresholds, e.Suppressions)
	}
	if len(changes) > 0 {
		e.Alternative = changes
		if err := e.previewThresholds(policy, result.issues, current, thresholds); err != nil {
			return evaluation{}, err
		}
	}
	return e, nil
}

func (e *evaluation) previewThresholds(policy checkPolicy, issues []analyzer.Issue, current map[string]bool, thresholds map[string]int) error {
	if err := configpkg.ApplyThresholds(&policy.config, e.Alternative); err != nil {
		return err
	}
	policy.options.evaluate = false
	other, err := executeAnalysis(policy)
	if err != nil {
		return err
	}
	e.Warnings = append(e.Warnings, alternativeWarnings(e.Warnings, other.warnings)...)
	after := fingerprints(other.issues)
	e.Thresholds = compareFindings(current, after)
	e.Thresholds.describe("added", other.issues, current, thresholds, e.Alternative)
	e.Thresholds.describe("removed", issues, after, thresholds, e.Alternative)
	return nil
}

func summarizeEvaluation(result analysisResult, thresholds map[string]int, tune bool) (evaluation, []analyzer.Metric) {
	e := evaluation{
		Findings: len(result.issues), Coverage: result.stats.CheckCoverage, Warnings: result.warnings,
		ByCheck: map[string]int{}, ByPackage: map[string]int{}, Boundary: map[string]int{},
		Suppressions: map[string]map[string]int{},
	}
	var samples []analyzer.Metric
	for _, issue := range result.issues {
		metrics := analyzer.EvaluationMetrics(issue, thresholds)
		if tune {
			samples = append(samples, metrics...)
		}
		for _, metric := range metrics {
			if nearThreshold(metric) {
				e.Boundary[issue.ID()]++
				break
			}
		}
		e.ByCheck[issue.ID()]++
		e.ByPackage[issuePackage(issue)]++
	}
	for _, s := range result.suppressed {
		if e.Suppressions[s.Check] == nil {
			e.Suppressions[s.Check] = map[string]int{}
		}
		e.Suppressions[s.Check][s.Reason]++
	}
	for _, pkg := range result.stats.Packages {
		if !pkg.TypeComplete {
			e.Incomplete = append(e.Incomplete, pkg.Package)
		}
	}
	return e, samples
}

func alternativeWarnings(before, after []string) []string {
	seen := map[string]bool{}
	for _, w := range before {
		seen[w] = true
	}
	var warnings []string
	for _, w := range after {
		if !seen[w] {
			warnings = append(warnings, "alternative thresholds: "+w)
		}
	}
	return warnings
}

func (c *findingChanges) describe(change string, issues []analyzer.Issue, other map[string]bool, before, changes map[string]int) {
	for _, issue := range issues {
		fp := issue.Fingerprint()
		if other[fp] {
			continue
		}
		d := thresholdFinding{
			Change: change, Fingerprint: fp, ID: issue.ID(), Rule: issue.Rule, Subject: issue.Subject,
			File: issue.PortablePath(), Line: issue.Pos.Line, Column: issue.Pos.Column, Metrics: []thresholdChange{},
		}
		for _, m := range analyzer.EvaluationMetrics(issue, before) {
			if next, ok := changes[m.Name]; ok && next != before[m.Name] {
				d.Metrics = append(d.Metrics, thresholdChange{Key: m.Name, Value: m.Value, Comparator: m.Comparator, Old: before[m.Name], New: next})
			}
		}
		c.Details = append(c.Details, d)
	}
}

func runEvaluate(args []string, build BuildInfo) int {
	return runPolicyReview("evaluate", args, build)
}

func runPolicyReview(command string, args []string, build BuildInfo) int {
	options, err := commandOptions(command, args)
	if err != nil {
		return optionExit(err)
	}
	if options.writeBaselinePath != "" || options.baselinePrune {
		return configUsageError(command + " is read-only and cannot write or prune a baseline")
	}
	if command == "tune" {
		options.cache = false
	}
	policy, err := resolveCheckPolicy(options, build)
	if err != nil {
		return configUsageError(err.Error())
	}
	e, err := evaluatePolicy(policy, build, command == "tune")
	if err != nil {
		return configUsageError(err.Error())
	}
	if options.format == "json" {
		return encodeCommandJSON(e)
	}
	fmt.Printf("solidlint %s · %d findings before baseline filtering\n", e.Version, e.Findings)
	if e.Tuning != nil {
		printTuning(e)
	}
	for _, row := range []struct {
		name  string
		value any
	}{{"Checks", e.ByCheck}, {"Packages", e.ByPackage}, {"Review near-threshold findings", e.Boundary}, {"Suppressed findings by check and reason", e.Suppressions}} {
		data, _ := json.MarshalIndent(row.value, "", "  ")
		fmt.Printf("%s\n%s\n", row.name, data)
	}
	fmt.Printf("Recurring baseline entries %d, expired %d\n", len(e.Recurring), len(e.Expired))
	for _, entry := range e.Recurring {
		fmt.Printf("  %s %s %s  %s\n", entry.CheckID, entry.Path, entry.Subject, entry.Reason)
	}
	if len(e.Incomplete) > 0 {
		fmt.Println("Incomplete type information", strings.Join(e.Incomplete, ", "))
	}
	for _, c := range e.Coverage {
		if c.Status != "complete" && c.Status != "not-selected" {
			fmt.Printf("  %s  %s  %s\n", c.Check, c.Status, c.Reason)
		}
	}
	for _, w := range e.Warnings {
		fmt.Println("Warning", w)
	}
	printComparison("Previous report", e.Previous)
	printComparison("Alternative thresholds", e.Thresholds)
	return 0
}

func printComparison(name string, c *findingChanges) {
	if c == nil {
		return
	}
	fmt.Printf("%s  +%d -%d unchanged %d\n", name, len(c.Added), len(c.Removed), c.Unchanged)
	if len(c.Details) != 0 {
		for _, d := range c.Details {
			sign := "+"
			if d.Change == "removed" {
				sign = "-"
			}
			fmt.Printf("%s %s %s %s:%d:%d  %s\n", sign, d.ID, d.Subject, d.File, d.Line, d.Column, d.Fingerprint)
			for _, m := range d.Metrics {
				fmt.Printf("  %s  value %g  threshold %s %d to %s %d\n", m.Key, m.Value, m.Comparator, m.Old, m.Comparator, m.New)
			}
			if len(d.Metrics) == 0 {
				fmt.Println("  No direct measurement for the changed settings")
			}
		}
		return
	}
	for _, id := range c.Added {
		fmt.Println("+", id)
	}
	for _, id := range c.Removed {
		fmt.Println("-", id)
	}
}
