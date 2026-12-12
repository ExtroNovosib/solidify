package cli

import (
	"fmt"
	"math"
	"sort"

	"github.com/ExtroNovosib/solidify/internal/analyzer"
)

const minimumTuningSamples = 3

type tuningSummary struct {
	Population           string                  `json:"population"`
	MinimumSamples       int                     `json:"minimumSamples"`
	Distributions        []thresholdDistribution `json:"distributions"`
	FrequentSuppressions []suppressionCount      `json:"frequentSuppressions"`
}

type thresholdDistribution struct {
	Key        string  `json:"key"`
	Comparator string  `json:"comparator"`
	Current    int     `json:"current"`
	Samples    int     `json:"samples"`
	Min        float64 `json:"min"`
	Median     float64 `json:"median"`
	Max        float64 `json:"max"`
	Proposed   *int    `json:"proposed,omitempty"`
}

type suppressionCount struct {
	ID    string `json:"id"`
	Count int    `json:"count"`
}

func runTune(args []string, build BuildInfo) int {
	return runPolicyReview("tune", args, build)
}

// Propose the nearest quartile of triggering values. The trial run measures
// the combined effect, including checks whose conditions interact.
func suggestThresholds(samples []analyzer.Metric, current map[string]int, suppressions map[string]map[string]int) (*tuningSummary, map[string]int) {
	summary := &tuningSummary{
		Population:     "triggering metrics of unsuppressed findings before baseline filtering",
		MinimumSamples: minimumTuningSamples, Distributions: []thresholdDistribution{},
		FrequentSuppressions: frequentSuppressions(suppressions),
	}
	values := map[string][]float64{}
	operators := map[string]string{}
	for _, metric := range samples {
		if _, ok := current[metric.Name]; ok && triggers(metric) {
			values[metric.Name] = append(values[metric.Name], metric.Value)
			operators[metric.Name] = metric.Comparator
		}
	}
	changes := map[string]int{}
	for _, spec := range analyzer.ThresholdSpecs() {
		v := values[spec.Name]
		n := len(v)
		if n == 0 {
			continue
		}
		sort.Float64s(v)
		d := thresholdDistribution{
			Key: spec.Name, Comparator: operators[spec.Name], Current: current[spec.Name],
			Samples: n, Min: v[0], Median: (v[(n-1)/2] + v[n/2]) / 2, Max: v[n-1],
		}
		if n >= minimumTuningSamples {
			next := quartileThreshold(d.Comparator, v)
			if next >= spec.Minimum && (spec.Maximum == nil || next <= *spec.Maximum) && next != d.Current {
				d.Proposed = &next
				changes[d.Key] = next
			}
		}
		summary.Distributions = append(summary.Distributions, d)
	}
	return summary, changes
}

func triggers(m analyzer.Metric) bool {
	switch m.Comparator {
	case ">":
		return m.Value > m.Threshold
	case ">=":
		return m.Value >= m.Threshold
	case "<":
		return m.Value < m.Threshold
	case "<=":
		return m.Value <= m.Threshold
	default:
		return false
	}
}

func quartileThreshold(op string, sorted []float64) int {
	i := (len(sorted) - 1) / 4
	switch op {
	case ">":
		return int(math.Ceil(sorted[i]))
	case ">=":
		return int(math.Floor(sorted[i])) + 1
	case "<":
		return int(math.Floor(sorted[len(sorted)-1-i]))
	default: // <=
		return int(math.Ceil(sorted[len(sorted)-1-i])) - 1
	}
}

func frequentSuppressions(suppressions map[string]map[string]int) []suppressionCount {
	result := []suppressionCount{}
	for check, reasons := range suppressions {
		total := 0
		for _, count := range reasons {
			total += count
		}
		if total >= 2 {
			result = append(result, suppressionCount{ID: check, Count: total})
		}
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].Count != result[j].Count {
			return result[i].Count > result[j].Count
		}
		return result[i].ID < result[j].ID
	})
	return result
}

func printTuning(e evaluation) {
	fmt.Println("Sampled", e.Tuning.Population)
	fmt.Printf("Review suggestions based on the nearest quartile, minimum %d samples per setting\n", e.Tuning.MinimumSamples)
	for _, d := range e.Tuning.Distributions {
		fmt.Printf("  %s %s %d  samples %d  min %g  median %g  max %g", d.Key, d.Comparator, d.Current, d.Samples, d.Min, d.Median, d.Max)
		if d.Proposed != nil {
			fmt.Printf("  try -compare-threshold=%s=%d", d.Key, *d.Proposed)
		}
		fmt.Println()
	}
	if len(e.Tuning.FrequentSuppressions) != 0 {
		fmt.Println("Frequently suppressed checks")
		for _, check := range e.Tuning.FrequentSuppressions {
			fmt.Printf("  %s  %d matches\n", check.ID, check.Count)
		}
	}
	if c := e.Thresholds; c != nil {
		fmt.Printf("Combined preview  %d findings before, %d after. Review every removal before adopting these settings.\n", e.Findings, c.Unchanged+len(c.Added))
	} else {
		fmt.Println("No threshold changes suggested.")
	}
}
