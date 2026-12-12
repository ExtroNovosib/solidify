package analyzer

import (
	"slices"
	"testing"
)

func TestEvaluationMetrics(t *testing.T) {
	thresholds := EffectiveThresholds(DefaultConfig())
	for _, tt := range []struct {
		check    CheckID
		evidence string
		metric   Metric
		key, op  string
		value    float64
	}{
		{CheckISPFatInterface, "fat-interface:interface=Repository;methods=9;max=8", Metric{}, "max_interface_methods", ">", 9},
		{CheckISPUsageRatio, "usage-ratio:function=Read;used=1;total=3;methods=Get", Metric{}, thresholdISPUsage, "<", 33},
		{CheckSRPDataClump, "data-clump:function=Serve;peer=Store;parameters=host,port,addr", Metric{}, "max_params", ">", 3},
		{CheckSRPLargeType, "large-type:type=Thing;signals=4", Metric{}, "min_large_type_signals", ">=", 4},
		{CheckOCPTypeDispatch, "", Metric{Name: "max_cases", Value: 5}, "max_switch_cases", ">", 5},
		{CheckOCPDiscriminatorDispatch, "", Metric{Name: "shared_values", Value: 4}, "ocp_min_shared_variants", ">=", 4},
		{CheckSRPComplexFunction, "", Metric{Name: "loc", Value: 45, Comparator: ">"}, "max_func_lines", ">", 45},
		{CheckSRPLargeType, "", Metric{Name: "loc", Value: 400, Comparator: ">"}, "max_type_lines", ">", 400},
	} {
		t.Run(string(tt.check)+"/"+tt.key, func(t *testing.T) {
			issue := Issue{Check: tt.check, Evidence: tt.evidence}
			if tt.metric.Name != "" {
				tt.metric.Threshold = float64(thresholds[tt.key])
				issue.Metrics = []Metric{tt.metric}
			}
			before := slices.Clone(issue.Metrics)
			got := EvaluationMetrics(issue, thresholds)
			want := Metric{Name: tt.key, Comparator: tt.op, Value: tt.value, Threshold: float64(thresholds[tt.key])}
			if !slices.Contains(got, want) || !slices.Equal(issue.Metrics, before) {
				t.Fatalf("got %+v, want %+v without modifying canonical metrics", got, want)
			}
		})
	}
	for _, issue := range []Issue{
		{Check: CheckISPFatInterface, Evidence: "fat-interface:interface=Foo;methods=unknown"},
		{Check: CheckISPUsageRatio, Evidence: "usage-ratio:function=Serve;used=2;total=0"},
		{Check: CheckLSPNonExactEOF, Evidence: "non-exact-eof:method=Read"},
	} {
		if got := EvaluationMetrics(issue, thresholds); len(got) != 0 {
			t.Errorf("unexpected measurements for %s: %+v", issue.Check, got)
		}
	}
}

func TestEvaluationUsesSecondLargestComponent(t *testing.T) {
	issue := Issue{
		Check:   CheckSRPLowCohesionType,
		Metrics: []Metric{{Name: "tcc_percent", Value: 1, Threshold: 2, Comparator: "<"}},
		Groups:  []SymbolGroup{{Symbols: []string{"A", "B", "C"}}, {Symbols: []string{"D"}}, {Symbols: []string{"E", "F"}}},
	}
	got := EvaluationMetrics(issue, EffectiveThresholds(DefaultConfig()))
	if len(got) != 1 || got[0].Name != "min_component_methods" || got[0].Value != 2 {
		t.Fatalf("want two qualifying components of size >= 2, got %+v", got)
	}
}
