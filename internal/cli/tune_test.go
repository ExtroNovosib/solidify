package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ExtroNovosib/solidify/internal/analyzer"
)

func TestEvaluateGenericInterface(t *testing.T) {
	dir := filepath.Join("testdata", "evaluation", "edges", "generics")
	const id = "SOLID-I/fat-interface"
	check := invokeCode(t, 0, "check", "-fail=false", "-format=json", dir)
	var findings []struct {
		Fingerprint, File, Subject string
		Metrics                    []analyzer.Metric
	}
	if err := json.Unmarshal([]byte(check.stdout), &findings); err != nil || len(findings) != 1 || len(findings[0].Metrics) != 0 {
		t.Fatalf("canonical report: %v %.400s", err, check.stdout)
	}
	for _, tt := range []struct {
		mode, old, next, change      string
		wantNear, oldValue, newValue int
	}{
		{"syntax", "8", "10", "removed", 1, 8, 10},
		{"types", "10", "8", "added", 0, 10, 8},
	} {
		t.Run(tt.change, func(t *testing.T) {
			out := invokeCode(t, 0, "evaluate", "-format=json", "-analysis="+tt.mode, "-max-interface-methods="+tt.old,
				"-compare-threshold=max_interface_methods="+tt.next, "-compare-threshold=max_params=12", dir)
			var e evaluation
			if err := json.Unmarshal([]byte(out.stdout), &e); err != nil || e.Boundary[id] != tt.wantNear || e.Thresholds == nil || len(e.Thresholds.Details) != 1 {
				t.Fatalf("comparison: %v %.600s", err, out.stdout)
			}
			d := e.Thresholds.Details[0]
			hashes := e.Thresholds.Removed
			if tt.change == "added" {
				hashes = e.Thresholds.Added
			}
			if d.ID != id || d.Rule != analyzer.RuleISP || d.Change != tt.change || d.Fingerprint != findings[0].Fingerprint || !slices.Equal(hashes, []string{d.Fingerprint}) ||
				d.Subject != findings[0].Subject || !strings.Contains(d.Subject, "Repository") || d.File != findings[0].File || filepath.IsAbs(d.File) || d.Line != 5 || d.Column == 0 {
				t.Fatalf("incorrect finding detail %+v, canonical %+v", d, findings[0])
			}
			want := thresholdChange{Key: "max_interface_methods", Value: 9, Comparator: ">", Old: tt.oldValue, New: tt.newValue}
			if !slices.Equal(d.Metrics, []thresholdChange{want}) {
				t.Fatalf("metrics %+v, want %+v", d.Metrics, want)
			}
		})
	}
	out := invokeCode(t, 0, "evaluate", "-compare-threshold=max_interface_methods=10", dir)
	for _, token := range []string{id, "Repository", "generics.go:5:", "max_interface_methods", "value 9", "> 8 to > 10", findings[0].Fingerprint} {
		if !strings.Contains(out.stdout, token) {
			t.Errorf("missing %q in %.600s", token, out.stdout)
		}
	}
}

func TestTuneReadOnlyPreview(t *testing.T) {
	dir := t.TempDir()
	config := "enabled_rules: [I]\nthresholds:\n  max_interface_methods: 3\n"
	writeCLIModule(t, dir, config)
	const source = `package clifixture
type First interface{ A(); B(); C(); D() }
type Second interface{ A(); B(); C(); D(); E() }
type Third interface{ A(); B(); C(); D(); E(); F() }
//solidlint:ignore SOLID-I/fat-interface vendor port
type Hidden interface{ A(); B(); C(); D() }
//solidify:ignore SOLID-I legacy contract
type Another interface{ A(); B(); C(); D(); E() }
`
	path := filepath.Join(dir, "ports.go")
	workflowFile(t, path, source)
	cache := filepath.Join(dir, "analysis-cache")
	base := filepath.Join(dir, "debt.json")
	invokeCode(t, 0, "baseline", "init", "-baseline", base, "-baseline-reason", "existing ports", dir)
	before := workflowRead(t, base)
	args := []string{"tune", "-cache-dir", cache, "-format=json", "-baseline", base, dir}
	out := invokeCode(t, 0, args...)
	if again := invokeCode(t, 0, args...); out.stdout != again.stdout {
		t.Fatal("tuning output is not deterministic")
	}
	var e evaluation
	if err := json.Unmarshal([]byte(out.stdout), &e); err != nil || e.Tuning == nil || len(e.Tuning.Distributions) != 1 || len(e.Recurring) != 3 {
		t.Fatalf("tuning report: %v %.600s", err, out.stdout)
	}
	d := e.Tuning.Distributions[0]
	if d.Key != "max_interface_methods" || d.Current != 3 || d.Samples != 3 || d.Min != 4 || d.Median != 5 || d.Max != 6 || d.Proposed == nil || *d.Proposed != 4 || e.Alternative[d.Key] != 4 {
		t.Fatalf("distribution %+v, alternative %v", d, e.Alternative)
	}
	if c := e.Thresholds; c == nil || c.Unchanged != 2 || len(c.Added) != 0 || len(c.Removed) != 1 || len(c.Details) != 1 || !strings.Contains(c.Details[0].Subject, "First") {
		t.Fatalf("unexpected preview %+v", c)
	}
	if !slices.Equal(e.Tuning.FrequentSuppressions, []suppressionCount{{ID: "SOLID-I/fat-interface", Count: 2}}) {
		t.Fatal(e.Tuning.FrequentSuppressions)
	}
	text := invokeCode(t, 0, "tune", dir)
	for _, token := range []string{"samples 3", "-compare-threshold=max_interface_methods=4", "Frequently suppressed checks", "3 findings before, 2 after", "First"} {
		if !strings.Contains(text.stdout, token) {
			t.Errorf("missing %q in %.600s", token, text.stdout)
		}
	}
	for _, flag := range []string{"-write-baseline=" + base, "-prune", "-json-out=" + base, "-compare-threshold=max_interface_methods=3", "-format=sarif"} {
		invokeCode(t, 2, "tune", flag, dir)
	}
	if _, err := os.Stat(cache); !os.IsNotExist(err) || !bytes.Equal(before, workflowRead(t, base)) || string(workflowRead(t, path)) != source || string(workflowRead(t, filepath.Join(dir, ".solidify.yml"))) != config {
		t.Fatal("tune modified project files or analysis cache")
	}
}

func TestTuneSparseSamples(t *testing.T) {
	dir := filepath.Join("testdata", "evaluation", "edges", "generics")
	out := invokeCode(t, 0, "tune", "-format=json", dir)
	var e evaluation
	if err := json.Unmarshal([]byte(out.stdout), &e); err != nil || e.Tuning == nil || len(e.Tuning.Distributions) != 1 || e.Tuning.Distributions[0].Proposed != nil || e.Thresholds != nil || len(e.Alternative) != 0 {
		t.Fatalf("sparse evidence: %v %.600s", err, out.stdout)
	}
}

func TestTuneThresholdDirectionsAndBounds(t *testing.T) {
	for _, tc := range []struct {
		op   string
		want int
	}{{">", 3}, {">=", 4}, {"<", 7}, {"<=", 6}} {
		if got := quartileThreshold(tc.op, []float64{1, 3, 5, 7, 9}); got != tc.want {
			t.Errorf("%s got %d, want %d", tc.op, got, tc.want)
		}
	}
	limits := analyzer.EffectiveThresholds(analyzer.DefaultConfig())
	saturated := analyzer.Metric{Name: "ocp_parallel_similarity_percent", Comparator: ">=", Value: 100, Threshold: 90}
	inactive := analyzer.Metric{Name: "max_methods", Comparator: ">", Value: 3, Threshold: 12}
	report, changes := suggestThresholds([]analyzer.Metric{saturated, saturated, saturated, inactive}, limits, nil)
	if len(changes) != 0 || len(report.Distributions) != 1 || report.Distributions[0].Proposed != nil {
		t.Fatalf("unexpected recommendations %+v %+v", report, changes)
	}
}
