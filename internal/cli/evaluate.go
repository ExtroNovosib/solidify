package cli

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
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
}

type findingChanges struct {
	Added     []string `json:"added"`
	Removed   []string `json:"removed"`
	Unchanged int      `json:"unchanged"`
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
	delta := m.Value - m.Threshold
	switch m.Comparator {
	case ">":
		return delta > 0 && delta <= 1
	case ">=":
		return delta >= 0 && delta <= 1
	case "<":
		return delta < 0 && delta >= -1
	case "<=":
		return delta <= 0 && delta >= -1
	default:
		return false
	}
}

func evaluatePolicy(policy checkPolicy, build BuildInfo) (evaluation, error) {
	policy.options.evaluate = true
	result, err := executeAnalysis(policy)
	if err != nil {
		return evaluation{}, err
	}
	e := evaluation{Version: build.Version, Findings: len(result.issues), ByCheck: map[string]int{}, ByPackage: map[string]int{}, Suppressions: map[string]map[string]int{}, Coverage: result.stats.CheckCoverage, Warnings: result.warnings}
	e.Boundary = map[string]int{}
	for _, issue := range result.issues {
		for _, metric := range issue.Metrics {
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
	if changes := policy.options.compare; len(changes) > 0 {
		if err := configpkg.ApplyThresholds(&policy.config, changes); err != nil {
			return evaluation{}, err
		}
		if err := analyzer.ValidateConfig(policy.config); err != nil {
			return evaluation{}, err
		}
		policy.options.evaluate = false
		other, analysisErr := executeAnalysis(policy)
		if analysisErr != nil {
			return evaluation{}, analysisErr
		}
		e.Alternative = changes
		e.Thresholds = compareFindings(current, fingerprints(other.issues))
	}
	return e, nil
}

func runEvaluate(args []string, build BuildInfo) int {
	options, err := commandOptions("evaluate", args)
	if err != nil {
		return optionExit(err)
	}
	policy, err := resolveCheckPolicy(options, build)
	if err != nil {
		return configUsageError(err.Error())
	}
	e, err := evaluatePolicy(policy, build)
	if err != nil {
		return configUsageError(err.Error())
	}
	if options.format == "json" {
		return encodeCommandJSON(e)
	}
	fmt.Printf("solidlint %s · %d findings before baseline filtering\n", e.Version, e.Findings)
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
	for _, id := range c.Added {
		fmt.Println("+", id)
	}
	for _, id := range c.Removed {
		fmt.Println("-", id)
	}
}
