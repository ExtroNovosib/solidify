package review

import (
	"testing"

	"github.com/ExtroNovosib/solidify/internal/analyzer"
)

func TestRedistributionNeedsDirectedCall(t *testing.T) {
	left := []analyzer.RoutineEvidence{{Symbol: "p.Use", Complexity: 4, Body: "a"}}
	right := []analyzer.RoutineEvidence{{Symbol: "p.Use", Complexity: 1, Body: "b"}, {Symbol: "p.Helper", Complexity: 4, Body: "c"}}
	// Deliberately misleading display text must have no influence on the result.
	caller := analyzer.SymbolContext{Qualified: "p.Use", Evidence: []analyzer.RelationshipSite{{Kind: "call", Symbol: "p.Use calls p.Helper"}}}
	for _, tc := range []struct {
		name string
		edge analyzer.QueryEdge
		want int
	}{
		{"direct", analyzer.QueryEdge{Kind: "call", From: "p.Use", To: "p.Helper", Site: analyzer.RelationshipSite{Symbol: "localized label"}}, 1},
		{"reversed", analyzer.QueryEdge{Kind: "call", From: "p.Helper", To: "p.Use"}, 0},
		{"unresolved", analyzer.QueryEdge{Kind: "call", From: "p.Use", To: "p.Helper", Potential: true}, 0},
		{"value", analyzer.QueryEdge{Kind: "function_value", From: "p.Use", To: "p.Helper"}, 0},
	} {
		s := changeScan{before: map[string]analyzer.SymbolContext{"p.Use": caller}, after: map[string]analyzer.SymbolContext{"p.Use": caller}}
		s.routines(left, right, []analyzer.QueryEdge{tc.edge})
		if len(s.out) != tc.want || tc.want == 1 && s.out[0].ID != complexity {
			t.Fatalf("%s: %+v", tc.name, s.out)
		}
	}
}

func TestRelocationRequiresDistinctRetainedOwner(t *testing.T) {
	origin := analyzer.SymbolContext{Name: "Work", Qualified: "p.Service.Work", Package: "p", Kind: "method"}
	dest := origin
	dest.Qualified = "p.Adapter.Work"
	s := changeScan{after: map[string]analyzer.SymbolContext{}}
	if s.changedOwner(origin, dest) {
		t.Fatal("wholesale rename flagged")
	}
	s.after["p.Service"] = analyzer.SymbolContext{Qualified: "p.Service"}
	if !s.changedOwner(origin, dest) {
		t.Fatal("missing ownership transfer")
	}
	dest.Name, dest.Qualified = "Process", "p.Service.Process"
	if s.changedOwner(origin, dest) {
		t.Fatal("simple method rename flagged")
	}
}
